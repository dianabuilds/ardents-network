//go:build linux && document_worker_installed

package endpoint_test

import (
	"context"
	"errors"
	publicationruntime "github.com/dianabuilds/ardents-network/internal/domain/publication/runtime"
	endpointfixture "github.com/dianabuilds/ardents-network/tests/e2e/endpoint"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/connection"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	endpointpublisher "github.com/dianabuilds/ardents-network/internal/domain/endpoint/publisher"
	"github.com/dianabuilds/ardents-network/internal/domain/execution"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/reachability"
	descriptorstore "github.com/dianabuilds/ardents-network/internal/domain/reachability/store"
	"github.com/dianabuilds/ardents-network/internal/domain/route"
	"github.com/dianabuilds/ardents-network/internal/domain/route/introduction"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
)

// nonceResultInterruptionOnly checks every retained error leaf. A deliberate
// Reader interruption cannot excuse unrelated physical cleanup failures.
func nonceResultInterruptionOnly(err error) bool {
	return nonceResultInterruptionCauseOnly(err, false)
}

func nonceResultInterruptionCauseOnly(err error, afterResult bool) bool {
	if err == nil {
		return false
	}
	if result, ok := err.(*introduction.DeliveryResultFailure); ok {
		// Only the genuine Reply can construct this private cause after its
		// successful RESULT. It still proves neither CLOSE nor clean cleanup.
		return errors.Is(result, context.Canceled) && nonceResultInterruptionCauseOnly(result.Unwrap(), true)
	}
	if err == introduction.ErrDeliveryInterrupted {
		return afterResult
	}
	if many, ok := err.(interface{ Unwrap() []error }); ok {
		children := many.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !nonceResultInterruptionCauseOnly(child, afterResult) {
				return false
			}
		}
		return true
	}
	if err == io.EOF || err == context.Canceled || err == net.ErrClosed {
		return true
	}
	if failure, ok := err.(*net.OpError); ok {
		return failure.Op == "write" && nonceInterruptedWriteOnly(failure.Err)
	}
	if one, ok := err.(interface{ Unwrap() error }); ok {
		return nonceResultInterruptionCauseOnly(one.Unwrap(), afterResult)
	}
	return false
}

func nonceInterruptedWriteOnly(err error) bool {
	if many, ok := err.(interface{ Unwrap() []error }); ok {
		children := many.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !nonceInterruptedWriteOnly(child) {
				return false
			}
		}
		return true
	}
	if _, nestedOperation := err.(*net.OpError); nestedOperation {
		return false
	}
	if one, ok := err.(interface{ Unwrap() error }); ok {
		return nonceInterruptedWriteOnly(one.Unwrap())
	}
	return err == syscall.ECONNRESET || err == syscall.EPIPE
}

// Linux can report a reset on the first write and EPIPE on a subsequent write
// after the same deliberate peer interruption. Neither is a clean retirement.
func runNonceResultInterruptionClosedPeerWrite(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	peer, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := client.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal("original peer closure not observed", err)
	}
	var broken error
	for range 8 {
		_, err := client.Write([]byte{1})
		if errors.Is(err, syscall.EPIPE) {
			broken = err
			break
		}
		if err != nil && !errors.Is(err, syscall.ECONNRESET) {
			t.Fatal("unrelated physical write failure", err)
		}
	}
	if broken == nil || !nonceResultInterruptionOnly(broken) {
		t.Fatal("deliberate closed-peer write not classified as retained interruption", broken)
	}
	unrelated := errors.New("independent physical cleanup failure")
	if nonceResultInterruptionOnly(errors.Join(broken, unrelated)) ||
		nonceResultInterruptionOnly(&net.OpError{Op: "write", Err: errors.Join(syscall.EPIPE, unrelated)}) ||
		nonceResultInterruptionOnly(&net.OpError{Op: "read", Err: syscall.EPIPE}) ||
		nonceResultInterruptionOnly(errors.Join(introduction.ErrDeliveryInterrupted, context.Canceled)) ||
		nonceResultInterruptionOnly(&introduction.DeliveryResultFailure{}) ||
		nonceResultInterruptionOnly(context.DeadlineExceeded) {
		t.Fatal("interruption classification excused unrelated physical failure")
	}
}

// Both original workers are genuinely qualified by the selected installed
// environment. Signed fixture authority, independent local roots and actual
// Carriers establish an initial authentication component, not two separately
// installed Endpoints, recovery, Application-byte acceptance or Terminal success.
func runInstalledConnectionAuthentication(t *testing.T, carrier transport.CarrierProfile) {
	runInstalledConnectionAuthenticationFailure(t, carrier, "")
}

func runInstalledConnectionAuthenticationFailure(t *testing.T, carrier transport.CarrierProfile, boundary string) {
	failedSetup := boundary != ""
	if boundary != "" && boundary != "join" && boundary != "tls" && boundary != "result" {
		t.Fatal("unknown authentication failure boundary")
	}
	f, reservations, certificates := installedPublisherNetwork(t, carrier)
	deliveryGate := &publicationDeliveryCloseGate{}
	defer deliveryGate.release()
	if failedSetup {
		originalCurrent := f.current
		f.current = func() (network.RuntimeView, error) {
			if boundary == "tls" {
				return deliveryGate.observeTLSClientRead(originalCurrent)
			}
			if boundary == "join" {
				return deliveryGate.observePublisherJoin(originalCurrent)
			}
			return deliveryGate.observe(originalCurrent)
		}
		f.authority = networkAdmissionAuthority(f.current, func() error { return nil }, f.authority.Witness)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
	defer cancel()
	plan, target := installedPublisherInstance(t, f.profile.NetworkID)
	store, err := descriptorstore.Open(descriptorstore.Config{Root: t.TempDir(), Network: f.profile.NetworkID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	var rendezvous *receiver.Receiver
	servers := installedPublisherReceiversObserved(t, f, reservations, certificates, store, nil, func(err error) bool { return boundary == "result" && nonceResultInterruptionOnly(err) }, func(id [32]byte, _ receiver.ReceiverConfig, server *receiver.Receiver) {
		if id == [32]byte{41} {
			rendezvous = server
		}
	})
	local, err := executionruntime.New(execution.Config{ID: [32]byte{81}, Grants: []execution.Grant{
		{Principal: [32]byte{82}, Surface: execution.Administration},
		{Principal: [32]byte{83}, Surface: execution.Connection},
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := local.Close(); err != nil {
			t.Error(err)
		}
	})
	publisherWorker, err := local.LaunchPublisher(ctx, [32]byte{82}, []byte("initial Service authentication snapshot\n"))
	if err != nil {
		t.Fatal(err)
	}
	publisherOperation, err := publisherWorker.BeginOperation(ctx)
	if err != nil {
		t.Fatal(errors.Join(err, publisherWorker.Close()))
	}
	t.Cleanup(func() {
		publisherOperation.Close()
		if err := publisherWorker.Close(); err != nil && !(boundary == "result" && nonceResultInterruptionOnly(err)) {
			t.Error(err)
		}
	})
	holder := installedConnectionPublisherStock(t, f)
	root := t.TempDir()
	end := time.Now().Add(55 * time.Second).UTC().Truncate(time.Second)
	routePlan := funding.Declaration{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "introduction"),
		SourceInteriorRoot: filepath.Join(root, "source"), ResponderInteriorRoot: filepath.Join(root, "responder"),
		HostingRoot: processfixture.ProcessBudget(t), Domain: 4, Deadline: end,
		Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
	published, err := endpointpublisher.Open(publisherOperation.Context(), plan, routePlan.Plan(), fundingAuthority(f.authority), holder, publisherOperation)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := published.Close(); err != nil && !(boundary == "result" && nonceResultInterruptionOnly(err)) {
			t.Error(err)
		}
	})
	request, finishRequest := context.WithCancel(ctx)
	link, err := published.Owner().Publish(request)
	finishRequest() // The accepted Publication outlives this individual request.
	if err != nil {
		t.Fatal(err)
	}
	publisher, ok := published.Owner().(*publicationruntime.Publisher)
	if !ok {
		t.Fatal("production composition did not retain its genuine Publisher")
	}
	readerCaller, cancelReader := context.WithCancel(ctx)
	defer cancelReader()
	readerWorker, err := local.LaunchReader(readerCaller, [32]byte{83})
	if err != nil {
		t.Fatal(err)
	}
	readerOperation, err := readerWorker.BeginOperation(readerCaller)
	if err != nil {
		t.Fatal(errors.Join(err, readerWorker.Close()))
	}
	t.Cleanup(func() {
		cancelReader()
		readerOperation.Close()
		if err := readerWorker.Close(); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
	var expectedSourceClose error
	source := installedConnectionInitiatorObserved(t, f, readerOperation, link, end.Add(-5*time.Second), nil, installedReaderRecoveryStock{expectedClose: &expectedSourceClose})
	type authenticated struct {
		owner *connection.AuthenticatedAttachment
		err   error
	}
	incoming := make(chan authenticated, 1)
	authCaller, cancelAuthCaller := context.WithCancel(ctx)
	defer cancelAuthCaller()
	go func() {
		owner, err := publisher.NextAuthentication(authCaller)
		incoming <- authenticated{owner, err}
	}()
	waited := false
	t.Cleanup(func() {
		cancel()
		if !waited {
			result := <-incoming
			if result.owner != nil {
				_ = result.owner.Close()
			}
		}
	})
	if failedSetup {
		deliveryGate.arm()
		type attempt struct {
			owner *connection.AuthenticatedAttachment
			err   error
		}
		attempted := make(chan attempt, 1)
		go func() { owner, err := source.AuthenticateInitial(); attempted <- attempt{owner, err} }()
		select {
		case <-deliveryGate.entered:
		case <-ctx.Done():
			t.Fatal("original authentication failure boundary not observed", boundary, ctx.Err())
		}
		if boundary == "result" {
			cancelReader()
			<-readerOperation.Context().Done()
		} else {
			if rendezvous == nil {
				t.Fatal("original Rendezvous absent")
			}
			if err := rendezvous.Close(); err != nil {
				t.Fatal("original Rendezvous join", err)
			}

		}
		deliveryGate.release()
		got := <-attempted
		if got.owner != nil || got.err == nil {
			if got.owner != nil {
				_ = got.owner.Close()
			}
			t.Fatal("interrupted original setup accepted authentication", boundary, got.err)
		}
		if boundary == "result" {
			cancelAuthCaller()
		}
		result := <-incoming
		waited = true
		if result.owner != nil || result.err == nil {
			if result.owner != nil {
				_ = result.owner.Close()
			}
			t.Fatal("Publisher accepted failed authentication", boundary, result.err)
		}
		if (readerOperation.CheckReader() == nil) != (boundary != "result") || publisherOperation.CheckPublisher() != nil {
			t.Fatal("failed authentication replaced original Jobs", boundary)
		}
		closeErr := source.Close()
		expectedSourceClose = closeErr
		if closeErr == nil || source.Close() != closeErr {
			t.Fatal("failed setup lost original retained Source result", boundary, closeErr)
		}
		if err := published.Close(); err != nil && !(boundary == "result" && nonceResultInterruptionOnly(err)) {
			t.Fatal("Publisher physical retirement", err)
		}
		if boundary == "result" {
			physical, joined := publisher.CleanupResult()
			if !joined || physical != nil && !nonceResultInterruptionOnly(physical) {
				t.Fatal("RESULT interrupted Publisher not joined with exact failure", physical, joined)
			}
			if physical != nil && !errors.Is(published.Close(), physical) {
				t.Fatal("Publisher Close lost its original physical failure")
			}
			t.Log("original RESULT Publisher physical failure retained", physical != nil)
		}
		reflected := reflect.ValueOf(publisher).Elem().FieldByName("history").Elem().FieldByName("entries")
		keys := reflected.MapKeys()
		if len(keys) != 1 {
			t.Fatal("accepted nonce lost after failed authentication", boundary, len(keys))
		}
		entry := reflected.MapIndex(keys[0])
		if !entry.Elem().FieldByName("accepted").Bool() {
			t.Fatal("actual failed setup nonce was not retained accepted", boundary)
		}
		t.Log("genuine accepted nonce retained after original authentication failure and Publisher join", boundary)

	} else {
		initiator, err := source.AuthenticateInitial()
		if err != nil {
			select {
			case peer := <-incoming:
				waited = true
				if peer.owner != nil {
					t.Cleanup(func() {
						if err := peer.owner.Close(); err != nil {
							t.Error(err)
						}
					})
				}
				t.Log("original Publisher authentication result before Reader failure", peer.err)
			default:
				t.Log("original Publisher authentication still pending at Reader failure")
			}
			t.Fatal("original Reader initial Service authentication", err)
		}
		t.Cleanup(func() {
			if err := initiator.Close(); err != nil {
				t.Error(err)
			}
		})
		result := <-incoming
		waited = true
		if result.owner != nil {
			t.Cleanup(func() {
				if err := result.owner.Close(); err != nil {
					t.Error(err)
				}
			})
		}
		if result.err != nil || result.owner == nil {
			t.Fatal("original Publisher initial Service authentication", result.err)
		}
		// No Application stream is opened before genuine recovery composition.
		// Both roles must still retain the same original qualified operations.
		if err := errors.Join(readerOperation.CheckReader(), publisherOperation.CheckPublisher()); err != nil {
			t.Fatal("original operation lost at authentication handoff", err)
		}
		raw, _, err := store.Lookup(target, f.profile.Digest, time.Now())
		if err != nil {
			t.Fatal("independent signed Store observation after authentication", err)
		}
		if _, err := reachability.Verify(raw, target, f.profile.NetworkID, f.profile.Digest, time.Now()); err != nil {
			t.Fatal("independent signed Store proof after authentication", err)
		}
		if err := errors.Join(initiator.Close(), result.owner.Close(), source.Close()); err != nil {
			t.Fatal("original authenticated physical joins", err)
		}
		if err := published.Close(); err != nil && !(boundary == "result" && nonceResultInterruptionOnly(err)) {
			t.Fatal("original Publisher withdrawal and physical join", err)
		}

	}
	// This component deliberately stops before Application transfer. Retain
	// genuine Reader cancellation, never classify an unused Text worker as a
	// successful document exchange. Publication's caller is independent.
	cancelReader()
	<-readerOperation.Context().Done()
	if readerOperation.CheckReader() == nil {
		t.Fatal("canceled original Reader still admitted effects")
	}
	readerOperation.Close()
	if err := readerWorker.Close(); !errors.Is(err, context.Canceled) || readerWorker.CompletedCurrent() {
		t.Fatal("pre-Application Reader supplied successful completion", err)
	}
	if physical, joined := readerWorker.CleanupResult(); !joined || physical != nil {
		t.Fatal("original canceled Reader descendants did not join", physical)
	}
	publisherOperation.Close()
	if boundary == "result" {
		closed := publisherWorker.Close()
		physical, joined := publisherWorker.CleanupResult()
		if !joined || physical != nil && (!nonceResultInterruptionOnly(physical) || !errors.Is(closed, physical)) {
			t.Fatal("original RESULT worker lost physical failure or join", closed, physical, joined)
		}
		if physical != nil && publisherWorker.CompletedCurrent() {
			t.Fatal("failed RESULT cleanup became successful Job")
		}
	}
	if err := errors.Join(publisherWorker.Close(), local.Close()); err != nil && !(boundary == "result" && nonceResultInterruptionOnly(err)) {
		t.Fatal("original worker and operation joins", err)
	}
	for _, server := range servers {
		if failedSetup && boundary != "result" && server == rendezvous {
			continue
		}
		receivedErr := server.Close()
		if boundary == "result" && receivedErr != nil && nonceResultInterruptionOnly(receivedErr) {
			if repeated := server.Close(); repeated != receivedErr {
				t.Fatal("receiving Close lost original retained interruption", repeated, receivedErr)
			}
			t.Log("original receiving RESULT interruption retained")
		}
		if err := receivedErr; err != nil && !(boundary == "result" && nonceResultInterruptionOnly(err)) {
			t.Fatal("original receiving physical join", err)
		}
	}
}

// The real sole Reader and snapshot worker perform one bounded request after
// both original recovery sources are installed. A restarted genuine receiving
// Rendezvous keeps its same Admission/Hosting/Network owners and durable spends.
// This is a native component, still not two installed system managers.
func runInstalledConnectionText(t *testing.T, carrier transport.CarrierProfile, loss bool) {
	timing := ""
	if loss {
		timing = "before-request"
	}
	runInstalledConnectionTextLoss(t, carrier, timing)
}

func runInstalledConnectionTextLoss(t *testing.T, carrier transport.CarrierProfile, timing string) {
	runInstalledExchange(t, carrier, timing, nil)
}

func runInstalledExchange(t *testing.T, carrier transport.CarrierProfile, timing string, group *readerGroup) {
	var releaseSetup func()
	if group != nil {
		group.setup.Lock()
		releaseSetup = sync.OnceFunc(group.setup.Unlock)
		defer releaseSetup()
	}
	setupHandoff := timing == "setup-handoff"
	if setupHandoff {
		timing = ""
	}
	independentProgress := timing == "independent-progress"
	if independentProgress {
		timing = "control-initiator-terminal-before-write"
	}
	reopen := timing == "durable-reopen"
	if reopen {
		timing = ""
	}
	var controlGate *installedControlWriteGate
	var authorityRole, authorityFault string
	if strings.HasPrefix(timing, "authority-") {
		parts := strings.Split(strings.TrimPrefix(timing, "authority-"), "-")
		if len(parts) != 2 || parts[0] != "initiator" && parts[0] != "publisher" || parts[1] != "worker" && parts[1] != "network" && parts[1] != "deadline" {
			t.Fatal("unknown authority fault")
		}
		authorityRole, authorityFault = parts[0], parts[1]
	}
	if strings.HasPrefix(timing, "control-") {
		parts := strings.SplitN(strings.TrimPrefix(timing, "control-"), "-", 3)
		if len(parts) != 3 || parts[0] != "publisher" && parts[0] != "initiator" || parts[1] != "terminal" && parts[1] != "receipt" && parts[1] != "confirmation" || parts[2] != "before-write" && parts[2] != "after-write" && parts[2] != "after-receive" && parts[2] != "before-receive" && parts[2] != "after-finish" {
			t.Fatal("unknown control write boundary")
		}
		controlGate = &installedControlWriteGate{role: parts[0], kind: parts[1], after: parts[2] != "before-write", entered: make(chan struct{}), resume: make(chan struct{})}
		if parts[2] == "after-receive" || parts[2] == "before-receive" || parts[2] == "after-finish" {
			controlGate.received = make(chan struct{})
		}
		controlGate.beforeReceive = parts[2] == "before-receive"
		controlGate.afterFinish = parts[2] == "after-finish"
		if controlGate.beforeReceive {
			controlGate.writing = make(chan struct{})
		}
		if independentProgress {
			controlGate.progressReady = make(chan struct{})
		}
		t.Cleanup(controlGate.unblock)
	}
	if authorityFault == "" && controlGate == nil && timing != "terminal-body" && timing != "" && timing != "before-request" && timing != "responder-parent" && timing != "source-parent" && timing != "source-stock-exhaustion" && timing != "publisher-source-parent" && timing != "response" && timing != "refresh-response" && timing != "refresh-pending" && timing != "publication-withdrawal" && timing != "request-terminal" && timing != acceptedRequestRecovery && timing != "caller-observation" && timing != "close-observation" && timing != "publisher-observation" && timing != "publisher-close-observation" {
		t.Fatal("unknown Connection loss boundary")
	}
	pendingACK := timing == "refresh-pending"
	refresh := timing == "refresh-response" || pendingACK
	loss := controlGate != nil || timing == "terminal-body" || timing == "before-request" || timing == "response" || refresh || timing == "request-terminal" || timing == acceptedRequestRecovery
	parentLoss := timing == "responder-parent"
	stockLoss := timing == "source-stock-exhaustion"
	sourceLoss := timing == "source-parent" || stockLoss
	publisherSourceLoss := timing == "publisher-source-parent"
	publisherObservation := timing == "publisher-observation" || timing == "publisher-close-observation" || authorityRole == "publisher"
	authorityLoss := timing == "caller-observation" || timing == "close-observation" || publisherObservation || authorityFault != ""
	withdrawal := timing == "publication-withdrawal"
	expectedCancellation := authorityLoss || stockLoss || withdrawal
	recoveryStock := !stockLoss && (loss || parentLoss || sourceLoss || publisherSourceLoss)
	var expectedReaderClose error
	var expectedPublisherClose error
	var expectedSourceClose, expectedPublicationClose error
	f, reservations, certificates := installedPublisherNetwork(t, carrier, sourceLoss || publisherSourceLoss)
	receiverEvidence := &installedReceiverEvidence{verifyReopen: reopen, cohort: group}
	var smoke *installedRecoverySpends
	if timing == acceptedRequestRecovery {
		smoke = &installedRecoverySpends{}
		receiverEvidence.recovery = smoke
	}
	readerNetwork, publisherNetwork := f, f
	var faultNetwork *networkAdmissionFixture
	if authorityFault == "network" {
		faultNetwork = installedConnectionLocalNetwork(t, f)
		if authorityRole == "initiator" {
			readerNetwork = faultNetwork
		} else {
			publisherNetwork = faultNetwork
		}
	}
	var bodyEntered <-chan struct{}
	var releaseBody func()
	var observeBody func()
	if timing == "terminal-body" {
		observe, release, entered := installedPublisherTerminalBodyDelay()
		releaseBody, bodyEntered = release, entered
		observeBody = observe
		t.Cleanup(release)
	}
	var plan endpointpublisher.Plan
	var target [32]byte
	if smoke != nil {
		plan, target = installedRecoveryInstance(t, f.profile.NetworkID)
	} else {
		plan, target = installedPublisherInstance(t, f.profile.NetworkID)
	}
	limit := 75 * time.Second
	if group != nil {
		limit = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	var observationDelay func()
	var armObservation, releaseObservation func()
	var observationEntered <-chan struct{}
	if authorityLoss {
		observationDelay, armObservation, releaseObservation, observationEntered = installedConnectionObservationDelay()
		t.Cleanup(releaseObservation)
	}
	storeRoot := t.TempDir()
	descriptorGate := &publicationACKGate{root: storeRoot}
	defer descriptorGate.release()
	descriptorCurrent := f.current
	if pendingACK {
		descriptorCurrent = func() (network.RuntimeView, error) { return descriptorGate.observe(f.current) }
	}
	store, err := descriptorstore.Open(descriptorstore.Config{Root: storeRoot, Network: f.profile.NetworkID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	var originalJoin *receiver.Receiver
	var originalJoinConfig receiver.ReceiverConfig
	var injectedJoinFailure error
	var injectedJoinMu sync.Mutex
	originalInterrupted := false
	responderParents := make(map[*receiver.Receiver]receiver.ReceiverConfig)
	parentFailures := make(map[*receiver.Receiver]error)
	sourceParents := make(map[*receiver.Receiver]receiver.ReceiverConfig)
	servers := installedPublisherReceiversObserved(t, f, reservations, certificates, store, receiverEvidence, func(err error) bool {
		// Only the exact original listener's retained injected failure is
		// expected. A different receiver or later cleanup failure still fails.
		injectedJoinMu.Lock()
		defer injectedJoinMu.Unlock()
		if loss && injectedJoinFailure != nil && err == injectedJoinFailure {
			return true
		}
		for _, failure := range parentFailures {
			if (parentLoss || sourceLoss || publisherSourceLoss || timing == "terminal-body" || originalInterrupted) && failure != nil && err == failure {
				return true
			}
		}
		return false
	}, func(id [32]byte, config receiver.ReceiverConfig, server *receiver.Receiver) {
		if id == installedRecoveryRendezvous {
			originalJoin, originalJoinConfig = server, config
		}
		if parentLoss && (id == [32]byte{33} || id == [32]byte{34}) {
			responderParents[server] = config
		}
		if sourceLoss && (id == [32]byte{18} || id == [32]byte{19}) {
			sourceParents[server] = config
		}
		if publisherSourceLoss && (id == [32]byte{14} || id == [32]byte{15}) {
			sourceParents[server] = config
		}
	}, descriptorCurrent)
	local, err := executionruntime.New(execution.Config{ID: [32]byte{101}, Grants: []execution.Grant{
		{Principal: [32]byte{102}, Surface: execution.Administration}, {Principal: [32]byte{103}, Surface: execution.Connection}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := local.Close(); err != nil && !retainInstalledConnectionCancellation(t, err, expectedCancellation) {
			t.Error(err)
		}
	})
	snapshot := strings.Repeat("bounded recovered Text response\n", 16000)
	if smoke != nil {
		snapshot = strings.Repeat("r", installedRecoveryDocumentBytes)
	}
	publisherCaller := ctx
	cancelPublisher := func() {}
	if publisherObservation || withdrawal {
		publisherCaller, cancelPublisher = context.WithCancel(ctx)
		defer cancelPublisher()
	}
	publisherWorker, err := local.LaunchPublisher(publisherCaller, [32]byte{102}, []byte(snapshot))
	if err != nil {
		t.Fatal(err)
	}
	publisherOperation, err := publisherWorker.BeginOperation(publisherCaller)
	if err != nil {
		t.Fatal(errors.Join(err, publisherWorker.Close()))
	}
	t.Cleanup(func() {
		publisherOperation.Close()
		if err := publisherWorker.Close(); err != nil {
			if authorityRole == "publisher" && authorityFault == "worker" {
				if onlyInstalledConnectionStoppedWorker(err, "publisher") {
					t.Log("retained original stopped Publisher outcome", err)
				} else {
					t.Error(err)
				}
			} else if publisherObservation && errors.Is(err, context.Canceled) {
				// Its unused protocol use retains the original Job's local
				// refusal. Actual physical cleanup is required separately below.
				t.Log("retained original unused Publisher cancellation", err)
			} else if !retainInstalledConnectionCancellation(t, err, expectedCancellation) {
				t.Error(err)
			}
		}
		if expectedCancellation {
			if physical, joined := publisherWorker.CleanupResult(); !joined || physical != nil || publisherWorker.CompletedCurrent() {
				t.Error("retired original Publisher did not physically join without Application completion", physical, joined)
			}
		}
	})
	root := t.TempDir()
	var prepared, publisherStock *stock.Owner
	var releaseSlot func()
	budget := processfixture.ProcessBudget
	lifetime := 65 * time.Second
	if group != nil {
		budget = group.guestBudget
		lifetime = admission.RegistrationClass.Lifetime()
		publisherStock = installedConnectionPublisherStock(t, publisherNetwork)
		prepared = installedReaderStock(t, readerNetwork, 6, false, false)
		releaseSetup()
		group.await(t, ctx, &group.prepared, group.ready)
		group.slots <- struct{}{}
		releaseSlot = sync.OnceFunc(func() { <-group.slots })
		defer releaseSlot()
	}
	end := time.Now().Add(lifetime).UTC().Truncate(time.Second)
	routePlan := funding.Declaration{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "introduction"),
		SourceInteriorRoot: filepath.Join(root, "source"), ResponderInteriorRoot: filepath.Join(root, "responder"), HostingRoot: budget(t),
		Domain: 4, Deadline: end, Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
	publisherAuthority := publisherNetwork.authority
	if controlGate != nil && controlGate.role == "publisher" {
		original := publisherAuthority.Current
		publisherAuthority.Current = func() (network.RuntimeView, error) { controlGate.observe(); return original() }
	}
	if controlGate != nil && controlGate.role == "initiator" && controlGate.received != nil {
		original := publisherAuthority.Current
		publisherAuthority.Current = func() (network.RuntimeView, error) { controlGate.observeReceived(); return original() }
	}
	if timing == "terminal-body" {
		original := publisherAuthority.Current
		publisherAuthority.Current = func() (network.RuntimeView, error) { observeBody(); return original() }
	}
	if sourceLoss || publisherSourceLoss {
		// Original independently selected Source legs are disjoint so this
		// actual receiver failure affects only the Reader's physical parent.
		routePlan.Exclusions = []route.Member{{NodeID: [32]byte{18}}, {NodeID: [32]byte{19}}}
	}
	if publisherObservation {
		current := publisherAuthority.Current
		publisherAuthority.Current = func() (network.RuntimeView, error) {
			view, err := current()
			if err == nil {
				observationDelay()
			}
			return view, err
		}
	}
	if publisherStock == nil {
		publisherStock = installedConnectionPublisherStock(t, publisherNetwork, parentLoss, publisherSourceLoss, recoveryStock)
	}
	published, err := endpointpublisher.Open(publisherOperation.Context(), plan, routePlan.Plan(), fundingAuthority(publisherAuthority), publisherStock, publisherOperation)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := published.Close(); err != nil && !onlyInstalledConnectionExpectedFailure(err, expectedPublicationClose) && !onlyInstalledConnectionExpectedFailure(err, expectedPublisherClose) && !retainInstalledConnectionCancellation(t, err, expectedCancellation) {
			t.Error(err)
		}
	})
	request, finishRequest := context.WithCancel(ctx)
	link, err := published.Owner().Publish(request)
	finishRequest() // The accepted Publication outlives this individual request.
	if err != nil {
		t.Fatal(err)
	}
	publisher, ok := published.Owner().(*publicationruntime.Publisher)
	if !ok {
		t.Fatal("genuine Publisher is absent")
	}
	readerCaller := ctx
	cancelReader := func() {}
	if expectedCancellation {
		readerCaller, cancelReader = context.WithCancel(ctx)
		defer cancelReader()
	}
	readerWorker, err := local.LaunchReader(readerCaller, [32]byte{103})
	if err != nil {
		t.Fatal(err)
	}
	readerOperation, err := readerWorker.BeginOperation(readerCaller)
	if err != nil {
		t.Fatal(errors.Join(err, readerWorker.Close()))
	}
	t.Cleanup(func() {
		readerOperation.Close()
		if err := readerWorker.Close(); err != nil {
			if authorityRole == "initiator" && authorityFault == "worker" {
				if onlyInstalledConnectionStoppedWorker(err, "initiator") {
					t.Log("retained original stopped Reader outcome", err)
				} else {
					t.Error(err)
				}
			} else if expectedCancellation && errors.Is(err, context.Canceled) {
				// An unused qualified Reader retains its canceled protocol use,
				// including the retired Job's local refusal. Actual physical
				// failure is checked separately below, never ignored here.
				t.Log("retained original unused Reader cancellation", err)
			} else {
				t.Error(err)
			}
		}
		if expectedCancellation {
			if physical, joined := readerWorker.CleanupResult(); !joined || physical != nil || readerWorker.CompletedCurrent() {
				t.Error("canceled original Reader did not join without successful Application completion", physical, joined)
			}
		}
	})
	readerObservation := observationDelay
	if controlGate != nil && controlGate.role == "initiator" {
		readerObservation = controlGate.observe
	}
	if controlGate != nil && controlGate.role == "publisher" && controlGate.received != nil {
		readerObservation = controlGate.observeReceived
	}
	if publisherObservation {
		readerObservation = nil
	}
	var expiry *time.Timer
	if group != nil {
		releaseSlot()
		group.await(t, ctx, &group.published, group.start)
		expiry = time.AfterFunc(60*time.Second, cancel)
		defer expiry.Stop()
	}
	readerEnd := end.Add(-5 * time.Second)
	// Each worker starts before the cohort barrier. Its original authority
	// can therefore end before the later Publication window.
	if group != nil {
		if bound, ok := readerOperation.Context().Deadline(); ok && readerEnd.After(bound) {
			group.bounded.Add(1)
			readerEnd = bound.UTC().Truncate(time.Second)
		}
	}
	if authorityFault == "deadline" {
		readerEnd = time.Now().Add(15 * time.Second).UTC().Truncate(time.Second)
	}
	sourceExpectedClose := &expectedReaderClose
	if authorityLoss {
		sourceExpectedClose = &expectedSourceClose
	}
	source := installedConnectionInitiatorObserved(t, readerNetwork, readerOperation, link, readerEnd, readerObservation, installedReaderRecoveryStock{
		expectCancellation: expectedCancellation, loseSource: sourceLoss, separateSource: sourceLoss || publisherSourceLoss,
		reserveSource: recoveryStock, exhausted: stockLoss, expectedClose: sourceExpectedClose, prepared: prepared, cohort: group})
	// This Text-worker qualification uses the same bounded record profile on
	// both sides. The ordinary CLI byte stream has its own installed profile.
	const textDirectionalLimit = 4 << 20
	publisherContract, err := publisherOperation.BindStreamContract(textDirectionalLimit, textDirectionalLimit)
	if err != nil {
		t.Fatal(err)
	}
	readerContract, err := readerOperation.BindStreamContract(textDirectionalLimit, textDirectionalLimit)
	if err != nil {
		t.Fatal(err)
	}
	type accepted struct {
		stream *connection.Stream
		err    error
	}
	incoming := make(chan accepted, 1)
	setupCaller, cancelSetupCaller := ctx, func() {}
	if setupHandoff {
		setupCaller, cancelSetupCaller = context.WithCancel(ctx)
	}
	defer cancelSetupCaller()
	go func() {
		stream, err := publisher.NextStream(setupCaller, publisherContract)
		if group != nil && err != nil && setupCaller.Err() == nil {
			t.Log("Publisher acquisition failed", err)
		}
		incoming <- accepted{stream, err}
	}()
	waited := false
	t.Cleanup(func() {
		cancel()
		if !waited {
			peer := <-incoming
			if peer.stream != nil {
				_ = peer.stream.Close()
			}
		}
	})
	stream, err := source.OpenStream(readerContract)
	if err != nil {
		t.Fatal("Reader genuine composed stream", err)
	}
	t.Cleanup(func() {
		if err := stream.Close(); err != nil && !onlyInstalledConnectionExpectedFailure(err, expectedReaderClose) && !retainInstalledConnectionCancellation(t, err, expectedCancellation) {
			t.Error(err)
		}
	})
	if expiry != nil && !expiry.Stop() {
		t.Fatal("Reader setup expired")
	}
	peer := <-incoming
	waited = true
	if peer.err != nil || peer.stream == nil {
		t.Fatal("Publisher genuine composed stream", peer.err)
	}
	if controlGate != nil {
		selected := peer.stream
		if controlGate.role == "initiator" {
			selected = stream
		}
		controlGate.arm(selected)
		if controlGate.received != nil {
			controlGate.mu.Lock()
			controlGate.receiver = stream
			if controlGate.role == "initiator" {
				controlGate.receiver = peer.stream
			}
			controlGate.mu.Unlock()
		}
	}
	t.Cleanup(func() {
		if err := peer.stream.Close(); err != nil {
			if onlyInstalledConnectionExpectedFailure(err, expectedPublisherClose) && peer.stream.JoinedCleanup() == nil {
				t.Log("retained original withdrawn Publisher outcome", err)
			} else if expectedCancellation && errors.Is(err, context.Canceled) && peer.stream.JoinedCleanup() == nil {
				// Original Publisher revocation can retain the retired Job's
				// local refusal in its full work outcome. Its actual joined
				// physical receipt and both worker receipts still must be clean.
				t.Log("retained original Publisher Stream cancellation", err)
			} else if !retainInstalledConnectionCancellation(t, err, expectedCancellation) {
				t.Error(err)
			}
		}
	})
	if group != nil {
		wait, stop := context.WithTimeout(ctx, 25*time.Second)
		defer stop()
		group.await(t, wait, &group.authenticated, group.connected)
	}
	if setupHandoff {
		// Both authentications have transferred their original JOINs. Reader's
		// setup caller is already canceled by AuthenticateInitial's return;
		// cancel Publisher's individual acquisition caller as well. Waiting
		// thirty seconds from this later point crosses either original capsule
		// setup cutoff without changing the admitted logical or physical bounds.
		originalEnd, bounded := stream.Context().Deadline()
		if !bounded || !originalEnd.Equal(readerEnd) {
			t.Fatal("Reader handoff changed its original Work Safety bound")
		}
		cancelSetupCaller()
		timer := time.NewTimer(30 * time.Second)
		select {
		case <-timer.C:
		case <-stream.Context().Done():
			timer.Stop()
			t.Fatal("setup-only cancellation retired the transferred Reader", stream.Context().Err())
		case <-peer.stream.Context().Done():
			timer.Stop()
			t.Fatal("setup-only cancellation retired the transferred Publisher", peer.stream.Context().Err())
		case <-ctx.Done():
			timer.Stop()
			t.Fatal("original caller expired before setup handoff control", ctx.Err())
		}
		if actual, ok := stream.Context().Deadline(); !ok || !actual.Equal(originalEnd) {
			t.Fatal("setup cancellation renewed the original Reader bound")
		}
		if err := errors.Join(stream.Context().Err(), peer.stream.Context().Err(), readerOperation.CheckReader(), publisherOperation.CheckPublisher()); err != nil {
			t.Fatal("setup-only cancellation retired a transferred original stream", err)
		}
	}
	if authorityFault != "" {
		selected, opposite, invocation, check := stream, peer.stream, readerWorker, readerOperation.CheckReader
		if authorityRole == "publisher" {
			selected, opposite, invocation, check = peer.stream, stream, publisherWorker, publisherOperation.CheckPublisher
		}
		fault := func() {
			switch authorityFault {
			case "worker":
				endpointfixture.StopInstalledConnectionWorker(t, ctx, invocation, check)
			case "network":
				if err := faultNetwork.close(); err != nil {
					t.Fatal(err)
				}
				if _, err := faultNetwork.current(); err == nil {
					t.Fatal("closed Network retained authority")
				}
			case "deadline":
				// readerEnd is a wire-compatible wall-clock boundary. A timer
				// wake is not proof that this original boundary has elapsed.
				for time.Now().Before(readerEnd) {
					timer := time.NewTimer(time.Until(readerEnd))
					select {
					case <-timer.C:
					case <-ctx.Done():
						timer.Stop()
						t.Fatal("deadline scenario lost original caller", ctx.Err())
					}
				}
			}
		}
		endpointfixture.AssertInstalledConnectionAuthorityLoss(t, ctx, selected, opposite, armObservation, releaseObservation, observationEntered, fault, check, authorityFault == "worker")
		expectedReaderClose, expectedPublisherClose = stream.Close(), peer.stream.Close()
		if err := errors.Join(stream.JoinedCleanup(), peer.stream.JoinedCleanup()); err != nil {
			t.Fatal("authority loss retained physical cleanup failure", err)
		}
		expectedSourceClose = source.Close()
		expectedPublicationClose = published.Close()
		if physical, joined := publisher.CleanupResult(); !joined || physical != nil {
			t.Fatal("original Publication physical join", physical, joined)
		}
		cancelPublisher()
		cancelReader()
		t.Log("original delayed Read refused after actual authority loss", authorityRole, authorityFault)
		return
	}
	if authorityLoss {
		if publisherObservation {
			expectedPublisherClose = assertInstalledConnectionDelayedObservationRetirement(t, ctx, cancelPublisher, publisherOperation.CheckPublisher, peer.stream, stream, armObservation, releaseObservation, observationEntered, timing == "publisher-close-observation")
		} else {
			expectedReaderClose = assertInstalledConnectionDelayedObservationRetirement(t, ctx, cancelReader, readerOperation.CheckReader, stream, peer.stream, armObservation, releaseObservation, observationEntered, timing == "close-observation")
		}
		readerClose, publisherClose := stream.Close(), peer.stream.Close()
		if expectedReaderClose != nil && readerClose != expectedReaderClose || expectedPublisherClose != nil && publisherClose != expectedPublisherClose {
			t.Fatal("delayed observation changed its original joined Close result", readerClose, publisherClose)
		}
		expectedReaderClose, expectedPublisherClose = readerClose, publisherClose
		if err := errors.Join(stream.JoinedCleanup(), peer.stream.JoinedCleanup()); err != nil {
			t.Fatal("delayed observation retained physical Stream cleanup failure", err)
		}
		expectedSourceClose = source.Close()
		expectedPublicationClose = published.Close()
		if physical, joined := publisher.CleanupResult(); !joined || physical != nil {
			t.Fatal("delayed observation original Publication physical join", physical, joined)
		}
		cancelPublisher()
		cancelReader()
		return
	}
	if withdrawal {
		assertInstalledConnectionPublicationWithdrawal(t, ctx, publisher, publisherOperation, readerOperation, publisherContract, peer.stream, stream)
		expectedPublisherClose = peer.stream.Close()
		expectedReaderClose = stream.Close()
		cancelPublisher()
		cancelReader()
		return
	}
	if refresh {
		firstRaw, firstStatus, refreshErr := store.Lookup(target, f.profile.Digest, time.Now())
		if refreshErr != nil || firstStatus != reachability.Accepted {
			t.Fatal("original Descriptor unavailable before refresh", refreshErr)
		}
		firstProof, refreshErr := reachability.Verify(firstRaw, target, f.profile.NetworkID, f.profile.Digest, time.Now())
		if refreshErr != nil {
			t.Fatal(refreshErr)
		}
		if pendingACK {
			descriptorGate.arm(t)
			refreshed := make(chan error, 1)
			go func() {
				got, err := publisher.Refresh(ctx)
				if err == nil && got != link {
					err = errors.New("pending refresh changed Link")
				}
				refreshed <- err
			}()
			joined := false
			defer func() {
				descriptorGate.release()
				if !joined {
					<-refreshed
				}
			}()
			select {
			case <-descriptorGate.entered:
			case err := <-refreshed:
				joined = true
				t.Fatal("refresh finished before actual pending ACK", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			raw, err := descriptorGate.record()
			if err != nil || len(raw) < 2 {
				t.Fatal("actual pending signed Descriptor absent", err)
			}
			candidate, err := reachability.Verify(raw[2:], target, f.profile.NetworkID, f.profile.Digest, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if candidate.Introduction.Revision != firstProof.Introduction.Revision+1 || candidate.Introduction.RecipientKey == firstProof.Introduction.RecipientKey {
				t.Fatal("pending recipient did not advance")
			}
			installedPublisherSubmitNonce(t, f, candidate, false)
			if n, err := stream.Write(nil); n != 0 || err != nil {
				t.Fatal("pending ACK retired original Reader stream", n, err)
			}
			if n, err := peer.stream.Write(nil); n != 0 || err != nil {
				t.Fatal("pending ACK retired original Publisher stream", n, err)
			}
			select {
			case err := <-refreshed:
				joined = true
				t.Fatal("new recipient refusal released held ACK", err)
			default:
			}
			descriptorGate.release()
			select {
			case err := <-refreshed:
				joined = true
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			t.Log("pending actual Descriptor ACK refused new recipient and preserved original Connection")
		} else if refreshed, refreshErr := publisher.Refresh(ctx); refreshErr != nil || refreshed != link {
			t.Fatal("same Publication refresh failed", refreshErr)
		}
		secondRaw, secondStatus, refreshErr := store.Lookup(target, f.profile.Digest, time.Now())
		if refreshErr != nil || secondStatus != reachability.Accepted {
			t.Fatal("refreshed Descriptor lacks genuine Store ACK", refreshErr)
		}
		secondProof, refreshErr := reachability.Verify(secondRaw, target, f.profile.NetworkID, f.profile.Digest, time.Now())
		if refreshErr != nil || secondProof.PublicationDigest != firstProof.PublicationDigest || secondProof.ProfileDigest != firstProof.ProfileDigest || secondProof.Target != firstProof.Target || secondProof.Introduction.Revision != firstProof.Introduction.Revision+1 || secondProof.Introduction.Slot == firstProof.Introduction.Slot || secondProof.Introduction.RecipientKey == firstProof.Introduction.RecipientKey {
			t.Fatal("refresh changed immutable Publication or failed to advance recipient", refreshErr)
		}
		t.Log("actual accepting Publication refreshed before original Connection response loss")
	}
	var restartedJoin *receiver.Receiver
	loseOriginal := func() {
		// Stop only the exact actual Rendezvous receiving transport. Original
		// operation, worker, Source and receiving spends/root remain unchanged.
		if originalJoin == nil {
			t.Fatal("original Rendezvous receiver is absent")
		}
		if err := originalJoin.Close(); err != nil {
			injectedJoinMu.Lock()
			injectedJoinFailure = err
			injectedJoinMu.Unlock()
			t.Log("retained original Rendezvous loss", err)
		}
		select {
		case <-originalJoin.Done():
		default:
			t.Fatal("original Rendezvous did not join before replacement")
		}
		if smoke != nil {
			smoke.requireJoinBudgetReleased(t, ctx)
		}
		injectedJoinMu.Lock()
		originalInterrupted = true
		injectedJoinMu.Unlock()
		replacement, err := receiver.Listen(t.Context(), originalJoinConfig)
		if err != nil {
			t.Fatal("same-duty genuine Rendezvous restart", err)
		}
		t.Cleanup(func() {
			if err := replacement.Close(); err != nil {
				t.Error(err)
			}
		})
		restartedJoin = replacement
		// The original retained pointer remains a historical failed actor.
		// The replacement listener does not replace either Connection owner.
	}
	if timing == "before-request" {
		loseOriginal()
	}
	if parentLoss {
		if len(responderParents) != 2 {
			t.Fatal("original Responder Interior candidates are absent")
		}
		// Stop both genuine role-3 Interior candidates after initial Service
		// authentication. Exactly one carries the original selected parent;
		// no private Prefix handle or synthetic retirement is supplied here.
		for original, config := range responderParents {
			failure := original.Close()
			injectedJoinMu.Lock()
			parentFailures[original] = failure
			injectedJoinMu.Unlock()
			if failure != nil {
				t.Log("retained original Responder receiver loss", failure)
			}
			replacement, err := receiver.Listen(t.Context(), config)
			if err != nil {
				t.Fatal("same-duty genuine Responder restart", err)
			}
			t.Cleanup(func() {
				if err := replacement.Close(); err != nil {
					t.Error(err)
				}
			})
		}
	}
	if sourceLoss || publisherSourceLoss {
		if len(sourceParents) != 2 {
			t.Fatal("original Reader Source receivers absent")
		}
		for originalSource, originalSourceConfig := range sourceParents {
			failure := originalSource.Close()
			injectedJoinMu.Lock()
			parentFailures[originalSource] = failure
			injectedJoinMu.Unlock()
			if failure != nil {
				t.Log("retained original Reader Source receiver loss", failure)
			}
			replacement, err := receiver.Listen(t.Context(), originalSourceConfig)
			if err != nil {
				t.Fatal("same-duty genuine Reader Source restart", err)
			}
			t.Cleanup(func() {
				if err := replacement.Close(); err != nil {
					t.Error(err)
				}
			})
		}
	}
	if stockLoss {
		select {
		case <-stream.Context().Done():
		case <-ctx.Done():
			t.Fatal("underfunded original Source never refused recovery", ctx.Err())
		}
		body := []byte{0x5a}
		n, refusal := stream.Read(body)
		if n != 0 || body[0] != 0x5a || stock.TransferFailureStage(refusal) != "stock" {
			t.Fatal("Source exhaustion did not refuse before Application delivery", n, refusal)
		}
		if n, err := stream.Write([]byte("refused request")); n != 0 || stock.TransferFailureStage(err) != "stock" {
			t.Fatal("exhausted Connection accepted another Application effect", n, err)
		}
		expectedReaderClose = stream.Close()
		if stock.TransferFailureStage(expectedReaderClose) != "stock" || stream.Close() != expectedReaderClose || stream.JoinedCleanup() != nil {
			t.Fatal("underfunded Connection lost its original refusal or physical join", expectedReaderClose, stream.JoinedCleanup())
		}
		if err := errors.Join(readerOperation.CheckReader(), publisherOperation.CheckPublisher()); err != nil {
			t.Fatal("Stock failure replaced or retired an original Job", err)
		}
		cancel()
		return
	}
	publisherOutcome := observeConnectionOutcome(peer.stream)
	deliverPublisher := func() (bool, error) {
		return publisherOperation.DeliverPublisherStream(ctx, publisherContract, publisherOutcome)
	}
	var acceptedObserved *installedAcceptedRequestStream
	var originalWorkers [2]installedRecoveryWorker
	if smoke != nil {
		originalWorkers[0] = pinInstalledRecoveryWorker(t, ctx, readerWorker, "reader")
		originalWorkers[1] = pinInstalledRecoveryWorker(t, ctx, publisherWorker, "publisher")
		if originalWorkers[0].instance.CleanupScopeEvidenceID() == originalWorkers[1].instance.CleanupScopeEvidenceID() {
			t.Fatal("original Reader and Publisher share a cgroup")
		}
		acceptedObserved = &installedAcceptedRequestStream{observedConnectionOutcome: publisherOutcome, ctx: ctx, writing: make(chan struct{}), resume: make(chan struct{})}
		t.Cleanup(acceptedObserved.release)
		deliverPublisher = func() (bool, error) {
			return publisherOperation.DeliverPublisherStream(ctx, publisherContract, acceptedObserved)
		}
	}
	var terminalObserved *observedConnectionEOF
	if timing == "request-terminal" {
		observed := &observedConnectionEOF{Stream: peer.stream, outcome: publisherOutcome, ctx: ctx, arrived: make(chan struct{}), resume: make(chan struct{})}
		t.Cleanup(observed.release)
		terminalObserved = observed
		deliverPublisher = func() (bool, error) {
			return publisherOperation.DeliverPublisherStream(ctx, publisherContract, observed)
		}
	}
	if transferred, err := deliverPublisher(); err != nil || !transferred {
		t.Fatal("original Publisher Text transfer", err)
	}
	var transferred bool
	var result *executionruntime.ReaderResult
	var recoveryStarted time.Time
	if smoke != nil {
		transferred, result, recoveryStarted, err = deliverReaderAfterAcceptedRequestLoss(t, ctx, cancel, readerOperation, readerContract, stream, acceptedObserved, smoke, loseOriginal)
	} else if timing == "response" || refresh {
		transferred, result, err = deliverReaderAfterResponseLoss(t, ctx, cancel, readerOperation, readerContract, stream, len(snapshot), loseOriginal)
	} else if timing == "terminal-body" || controlGate != nil {
		type readerReturn struct {
			transferred bool
			result      *executionruntime.ReaderResult
			err         error
		}
		done := make(chan readerReturn, 1)
		go func() {
			transferred, result, err := readerOperation.DeliverReaderStream(readerContract, stream)
			done <- readerReturn{transferred, result, err}
		}()
		joined := false
		releaseHeld := releaseBody
		entered := bodyEntered
		if controlGate != nil {
			releaseHeld, entered = controlGate.unblock, controlGate.entered
		}
		defer func() {
			releaseHeld()
			if !joined {
				cancel()
				<-done
			}
		}()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("original complete Terminal body observation absent", ctx.Err())
		}
		if controlGate != nil && controlGate.received != nil {
			select {
			case <-controlGate.received:
			case <-ctx.Done():
				t.Fatal("opposite original reader did not reach selected control boundary", timing, ctx.Err())
			}
		}
		if independentProgress {
			select {
			case <-controlGate.progressReady:
				t.Log("original ACK accepted after independently delayed Reader observation; Publisher progress was not renewed")
			case <-ctx.Done():
				t.Fatal("original delayed ACK did not commit before actual loss", ctx.Err())
			}
		}
		loseOriginal()
		releaseHeld()
		select {
		case got := <-done:
			joined = true
			transferred, result, err = got.transferred, got.result, got.err
		case <-ctx.Done():
			t.Fatal("original Terminal-body recovery incomplete", ctx.Err())
		}
		if controlGate != nil {
			t.Log("actual original control delayed at selected boundary; same Rendezvous joined and restarted", timing)
		} else {
			t.Log("actual Publisher received second request-side record body before final observation; same Rendezvous joined and restarted")
		}
	} else if timing == "request-terminal" {
		transferred, result, err = deliverReaderAfterRequestTerminalLoss(t, ctx, cancel, readerOperation, readerContract, stream, terminalObserved, loseOriginal)
	} else {
		transferred, result, err = readerOperation.DeliverReaderStream(readerContract, stream)
	}
	if err != nil || !transferred || result == nil {
		t.Fatal("one original Text request", err)
	}
	defer result.Close()
	if group != nil {
		group.delivered.Add(1)
	}
	if err := readerOperation.CheckReader(); err != nil {
		t.Fatal("original Reader retired before Source join", err)
	}
	if body, err := result.TakeBytes(); err == nil || body != nil {
		clear(body)
		t.Fatal("Reader exposed result before original worker join")
	}
	// The final confirmation can still be in flight after Reader settlement.
	// Keep its original tail until the genuine Publisher has independently
	// published its own result; local Reader success is not that peer proof.
	if err := publisherOutcome.waitClean(ctx); err != nil {
		t.Fatal("original Publisher did not independently complete Terminal controls", err)
	}
	if err := source.Close(); err != nil {
		t.Fatal("original Reader Source join", err)
	}
	readerOperation.Close()
	if err := readerWorker.Close(); err != nil {
		t.Fatal("original Reader worker join", err)
	}
	body, err := result.TakeBytes()
	if err != nil || string(body) != snapshot {
		t.Fatal("original joined Text result differs", err)
	}
	clear(body)
	if err := published.Close(); err != nil {
		t.Fatal("original Publisher Connection/private retirement", err)
	}
	publisherOperation.Close()
	if err := publisherWorker.Close(); err != nil {
		t.Fatal("original Publisher worker join", err)
	}
	if smoke != nil {
		elapsed := time.Since(recoveryStarted)
		for _, participant := range []struct {
			role       string
			invocation *executionruntime.Invocation
			check      func() error
		}{
			{"Reader", readerWorker, readerOperation.CheckReader},
			{"Publisher", publisherWorker, publisherOperation.CheckPublisher},
		} {
			if physical, joined := participant.invocation.CleanupResult(); !joined || physical != nil || participant.check() == nil {
				t.Fatalf("%s original invocation did not join and revoke: joined=%t cleanup=%v", participant.role, joined, physical)
			}
		}
		if recoveryStarted.IsZero() || elapsed > 5*time.Second {
			t.Fatalf("accepted request recovery took %v from interruption through joined workers, want at most 5s", elapsed)
		}
		if restartedJoin == nil {
			t.Fatal("original recovery did not create an independently joined replacement listener")
		}
		if err := restartedJoin.Close(); err != nil {
			t.Fatal("replacement Rendezvous cleanup", err)
		}
		smoke.requireJoinBudgetReleased(t, ctx)
		if err := smoke.presentations.Check(4); err != nil {
			t.Fatal(err)
		}
		acceptedObserved.requireRequest(t)
		for _, original := range originalWorkers {
			original.requireJoined(t, ctx)
		}
		t.Logf("exact %d-byte recovered document after one new JOIN pair; workers joined in %v", len(snapshot), elapsed)
	}
	for _, server := range servers {
		if _, stopped := sourceParents[server]; stopped {
			continue
		}
		if server == originalJoin && loss {
			continue
		}
		if _, stopped := responderParents[server]; stopped {
			continue // Exact original Close result was already retained above.
		}
		if err := server.Close(); err != nil {
			injectedJoinMu.Lock()
			interrupted := originalInterrupted
			injectedJoinMu.Unlock()
			if (timing == "terminal-body" || interrupted) && transport.IsPeerRetirementCause(err) {
				if server.Close() != err {
					t.Fatal("original receiving physical interruption lost on repeat", err)
				}
				injectedJoinMu.Lock()
				parentFailures[server] = err
				injectedJoinMu.Unlock()
				t.Log("retained actual original receiving peer retirement after attachment interruption", err)
			} else {
				t.Fatalf("original receiving join acceptedPeerOnly=%t peerOnly=%t closed=%t timeout=%t canceled=%t: %v",
					server.PeerRetirementOnly(), transport.IsPeerRetirementCause(err),
					errors.Is(err, net.ErrClosed), errors.Is(err, os.ErrDeadlineExceeded), errors.Is(err, context.Canceled), err)
			}
		}
	}
	if reopen {
		endpointfixture.VerifyInstalledConnectionReopen(t, f.current, f.reopen, receiverEvidence.afterJoin, store, storeRoot, plan.Root, plan.InstanceRoot, f.profile.NetworkID, f.profile.Digest, target)
	}
}

func installedConnectionPublisherStock(t *testing.T, f *networkAdmissionFixture, parentLoss ...bool) *stock.Owner {
	prepareSource := len(parentLoss) >= 2 && parentLoss[1] || len(parentLoss) >= 3 && parentLoss[2]
	prepareParent := len(parentLoss) >= 1 && parentLoss[0] || prepareSource
	// A failed started TLS write can retire a physical parent even when the
	// injected loss names only JOIN. Provision its finite replacement before
	// signing; no rights are added after an actual failure or presentation.
	forwards := uint32(14)
	if prepareParent {
		forwards += 4
	}
	if prepareSource {
		forwards += 4
	}
	// Declare the finite scenario allocation BEFORE independent signing.
	// Production Publisher quotas and recovery proposals remain unchanged.
	holder := routePermissionStock(t, f, admission.AllocationPublisher, [3]uint32{2, forwards, 2})
	var attempt stock.Attempt
	installedPublisherBatches(t, f, func(command any) localAdmissionReply {
		request := command.(holderCommand)
		var result localAdmissionReply
		var err error
		if request.Operation == "begin" {
			if prepareSource && len(request.Intent.Challenges) >= 4 && request.Intent.Challenges[0].ReceiverNodeID == [32]byte{12} {
				request.Intent.Challenges = append(request.Intent.Challenges, request.Intent.Challenges[:4]...)
			}
			// Initial Service JOIN adds one real Forward presentation to the
			// existing Responder-prefix batch. Declare it before issuance;
			// no retry, refund or permission enlargement follows a failure.
			if len(request.Intent.Challenges) != 0 && request.Intent.Challenges[0].ReceiverNodeID == [32]byte{31} {
				if prepareParent {
					request.Intent.Challenges = append(request.Intent.Challenges, request.Intent.Challenges...)
				}
				extra := request.Intent.Challenges[0]
				extra.ReceiverNodeID = [32]byte{41}
				request.Intent.Challenges = append(append([]token.ClosedTokenContext(nil), request.Intent.Challenges...), extra)
				request.Intent.Challenges = append(request.Intent.Challenges, extra)
			}
			attempt, err = holder.Begin(request.Intent)
			if err == nil {
				result.Request, _, err = attempt.Request()
			}
		} else {
			err = attempt.Complete(request.Payload, nil)
		}
		if err == nil {
			result.Outcome = "completed"
		}
		return result
	})
	return holder
}

type installedReaderRecoveryStock struct {
	cohort             *readerGroup
	prepared           *stock.Owner
	expectCancellation bool
	loseSource         bool
	separateSource     bool
	reserveSource      bool
	exhausted          bool
	expectedClose      *error
}

func installedConnectionInitiatorObserved(t *testing.T, f *networkAdmissionFixture, operation *executionruntime.Operation, link string, end time.Time, afterObservation func(), recovery installedReaderRecoveryStock) *connection.InitiatorSource {
	sourceLoss, separateSource := recovery.loseSource, recovery.separateSource
	reserveSource := !recovery.exhausted && (sourceLoss || recovery.reserveSource)
	var physicalPreparations atomic.Int32
	forwardLimit := uint32(6)
	var exclusions []route.Member
	if reserveSource {
		forwardLimit += 4
	}
	if separateSource {
		exclusions = []route.Member{{NodeID: [32]byte{14}}, {NodeID: [32]byte{15}}}
	}
	holder := recovery.prepared
	if holder == nil {
		holder = installedReaderStock(t, f, forwardLimit, separateSource, reserveSource)
	}
	root := t.TempDir()
	installation, err := selection.OpenInstallation(selection.InstallationConfig{EntryRoot: filepath.Join(root, "entry"), Current: f.current, Exclusions: exclusions})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := installation.Close(); err != nil {
			t.Error(err)
		}
	})
	selected, err := installation.Borrow(selection.RoleConfig{InteriorRoot: filepath.Join(root, "source"), Domain: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := selected.Close(); err != nil {
			t.Error(err)
		}
	})
	budgetFor := processfixture.ProcessBudget
	if recovery.prepared != nil {
		budgetFor = recovery.cohort.guestBudget
	}
	hostingRoot := budgetFor(t)
	budget, err := hosting.Open(hostingRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := budget.Close(); err != nil {
			t.Error(err)
		}
	})
	routePlan := funding.Declaration{HostingRoot: hostingRoot, Deadline: end, Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}, Exclusions: exclusions}
	authority := f.authority
	if afterObservation != nil {
		current := authority.Current
		authority.Current = func() (network.RuntimeView, error) {
			view, err := current()
			if err == nil {
				afterObservation()
			}
			return view, err
		}
	}
	physical, leg, err := openInstalledPublicationPrefix(operation.Context(), routePlan, selected, budget, authority, holder)
	if err != nil {
		t.Fatal(err)
	}
	choice, err := selection.NewRendezvous(leg, f.current, exclusions)
	if err != nil {
		t.Fatal(errors.Join(err, physical.Close()))
	}
	history := &reachability.History{}
	t.Cleanup(func() {
		if err := history.Close(); err != nil {
			t.Error(err)
		}
	})
	var memory connection.MemoryOwner
	source, err := connection.NewInitiatorSource(connection.InitiatorSourceConfig{Operation: operation, Source: physical, Memory: &memory,
		PrepareSource: func(caller context.Context) (prefix.Config, error) {
			config, err := funding.PrepareSelectedPrefix(caller, routePlan.Plan(), leg, budget, fundingAuthority(authority), holder)
			if err == nil {
				physicalPreparations.Add(1)
			}
			return config, err
		},
		History: history, Rendezvous: choice, TargetLink: link, Network: f.profile.NetworkID, Profile: f.profile.Digest,
		WorkSafetyNotAfter: end, WorkSafetyMaximum: end, NoNewRecoveryAfter: end.Add(-5 * time.Second), Exclusions: exclusions})
	if err != nil {
		t.Fatal(errors.Join(err, physical.Close()))
	}
	t.Cleanup(func() {
		expected := afterObservation != nil || recovery.expectCancellation
		var known error
		if recovery.expectedClose != nil {
			known = *recovery.expectedClose
		}
		if err := source.Close(); err != nil && !onlyInstalledConnectionExpectedFailure(err, known) && !retainInstalledConnectionCancellation(t, err, expected && operation.Context().Err() != nil) {
			t.Error(err)
		}
		if sourceLoss && physicalPreparations.Load() == 0 {
			t.Error("Source loss never prepared a fresh physical generation")
		}
	})
	return source
}

func openInstalledPublicationPrefix(ctx context.Context, plan funding.Declaration, selected *selection.Owner, budget *hosting.Budget, authority admissionAuthority, holder *stock.Owner) (*prefix.Prefix, selection.Leg, error) {
	config, err := funding.PreparePrefix(ctx, plan.Plan(), selected, budget, fundingAuthority(authority), holder)
	if err != nil {
		return nil, selection.Leg{}, err
	}
	physical, err := prefix.Open(ctx, config)
	if err != nil {
		return nil, selection.Leg{}, errors.Join(err, config.Release())
	}
	return physical, config.Leg, nil
}

func installedRecoveryInstance(t *testing.T, network [32]byte) (endpointpublisher.Plan, [32]byte) {
	t.Helper()
	instance, publication, target := endpointfixture.InstallRecoveryInstance(t, network)
	return endpointpublisher.Plan{InstanceRoot: instance, Root: publication}, target
}

func TestInstalledConnectionDurableReopenTCP(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("invalid environment: original non-root installed Endpoint required")
	}
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP} {
		t.Run(string(carrier), func(t *testing.T) { runInstalledConnectionTextLoss(t, carrier, "durable-reopen") })
	}
}

func installedReaderStock(t *testing.T, f *networkAdmissionFixture, forwardLimit uint32, separateSource, reserveSource bool) *stock.Owner {
	holder := routePermissionStock(t, f, admission.AllocationUser, [3]uint32{4, forwardLimit, 0})
	var forwards, controls []token.ClosedTokenContext
	challenge := func(id byte, class uint8) token.ClosedTokenContext {
		return token.ClosedTokenContext{NetworkID: f.profile.NetworkID, ProfileDigest: f.profile.Digest,
			IssuerNodeID: f.profile.IssuerNodeID, ReceiverNodeID: [32]byte{id}, ReceiverDutyGeneration: 9,
			Class: class, WindowStart: time.Now().UTC().Truncate(time.Hour)}
	}
	forwardNodes := []byte{12, 13, 14, 15, 41, 41}
	if separateSource {
		forwardNodes = []byte{12, 13, 18, 19, 41, 41}
	}
	for _, id := range forwardNodes {
		forwards = append(forwards, challenge(id, 2))
	}
	if reserveSource {
		for _, id := range forwardNodes[:4] {
			forwards = append(forwards, challenge(id, 2))
		}
	}
	for range 2 {
		controls = append(controls, challenge(17, 1), challenge(25, 1))
	}
	for i, challenges := range [][]token.ClosedTokenContext{forwards, controls} {
		attempt, err := holder.Begin(stock.IssuanceIntent{Challenges: challenges, Bootstrap: true, Deadline: f.profile.NotAfter,
			Selection: stock.ExchangeBinding{ID: [32]byte{byte(91 + i)}, ProfileDigest: f.profile.Digest}})
		if err != nil {
			t.Fatal(err)
		}
		raw, _, err := attempt.Request()
		if err != nil {
			t.Fatal(err)
		}
		issued := issuer.IssueCurrent(t.Context(), f.plan, raw, quota.Bootstrap, func() (admission.AuthorityFacts, time.Time, error) {
			return f.authority.Issuer(f.plan.KeyBinding.Signer)
		})
		if issued.Outcome != "issued-offline" {
			t.Fatal("finite Reader fixture issuance refused", issued.Outcome)
		}
		if err := attempt.Complete(issued.Response, nil); err != nil {
			t.Fatal(err)
		}
	}

	return holder
}

// The guest driver validates lo before systemd restricts address families.
func (g *readerGroup) guestBudget(t testing.TB) string {
	if g.root != "" {
		return g.root
	}
	root := filepath.Join(t.TempDir(), "budget")
	start := time.Now().UTC().Truncate(time.Hour)
	if err := hosting.Initialize(root, hosting.Policy{Provider: "Route process test", Start: start, End: start.Add(2 * time.Hour), Unit: "MiB", Quantity: g.capacity, Directions: "tx+rx", Interfaces: []string{"lo"}, LowWatermarkBytes: 1000}); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestInstalledServiceReaders(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			for _, profile := range []struct {
				name     string
				capacity uint64
			}{
				{"provider", 100 * readerCount},
				{"base", 100},
				{"shared", 100 + (20*readerCount*512000+(1<<20)-1)/(1<<20)},
			} {
				t.Run(profile.name, func(t *testing.T) {
					runReaderGroup(t, profile.capacity, profile.name == "provider", func(t *testing.T, g *readerGroup) { runInstalledExchange(t, carrier, "", g) })
				})
			}
		})
	}
}

// Run after every subtest and its cleanup, with a fresh handle on the
// original journal. Each process handle closes before this inspection.
func (g *readerGroup) inspectProvider(t *testing.T) {
	budget, err := hosting.Open(g.root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	observed, err := budget.Observe(ctx)
	if err := errors.Join(err, budget.Close()); err != nil {
		t.Fatal(err)
	}
	g.used, g.held = observed.UsedBytes, observed.ReservedBytes
	if g.used == 0 || g.held != 0 || observed.Protect || observed.Drain || g.used+observed.RemainingBytes != g.capacity<<20 {
		t.Error("incomplete provider settlement")
	}
}
