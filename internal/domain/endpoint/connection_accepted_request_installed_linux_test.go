//go:build linux && document_worker_installed

package endpoint_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	endpointfixture "github.com/dianabuilds/ardents-network/tests/e2e/endpoint"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/connection"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	"github.com/dianabuilds/ardents-network/internal/host/worker"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
)

const acceptedRequestRecovery = "accepted-request-smoke"
const installedRecoveryDocumentBytes = 64 << 10

var installedRecoveryRendezvous = [32]byte{41}

func TestInstalledConnectionAcceptedRequestRecoveryTCP(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("invalid environment: original non-root installed Endpoint required")
	}
	t.Run(string(transport.ClosedCarrierTCP), func(t *testing.T) {
		runInstalledConnectionTextLoss(t, transport.ClosedCarrierTCP, acceptedRequestRecovery)
	})
}

type installedRecoverySpends struct {
	presentations           processfixture.AdmissionPresentations
	joinAccepted            atomic.Int64
	joinRefilled            atomic.Int64
	originalJoinedAt        atomic.Int64
	successorAfter          time.Duration
	paidSuccessors          atomic.Int64 // Successful ordinary Forward issuance after both original JOIN roles opened.
	joinRefillSides         sync.Map     // Local authenticated channel bindings.
	joinBudget              *hosting.Budget
	rolloverBoundary        time.Time
	joinDeadlines           sync.Map // Original local JOIN ends, only for timing controls.
	observeService          bool
	serviceProbed           atomic.Bool
	postProbeRefill         atomic.Bool
	continuedSides          sync.Map // Each original binding contributes at most one first extension.
	rolloverBootstrap       sync.Map // [Permission ID, Request ID] to the committed fresh-window batch.
	rolloverEntryBootstraps atomic.Int32
	firstJoinRefill         chan struct{}
	notifyFirstJoinRefill   sync.Once
	invalidWindow           atomic.Bool
}

type rolloverBootstrapBatch struct {
	class uint8
	count int
}

func (proof *installedRecoverySpends) observeRefill(refill receiver.Refill, id [32]byte) receiver.Refill {
	return func(ctx context.Context, channel receiver.Channel, original receiving.Grant, remaining uint64, token []byte, request receiving.ForwardRenewal) (receiving.Grant, error) {
		afterProbe := proof.serviceProbed.Load()
		grant, err := refill(ctx, channel, original, remaining, token, request)
		if err == nil && id == installedRecoveryRendezvous && channel.Hello.Purpose == ardp.PurposeDataJoin {
			if !proof.rolloverBoundary.IsZero() {
				deadline, admitted := proof.joinDeadlines.Load(channel.Binding)
				if !admitted || grant.Allowance().Deadline() != deadline || original.Allowance().Deadline() != deadline ||
					time.Now().Before(proof.rolloverBoundary) || !time.Now().Before(proof.rolloverBoundary.Add(time.Hour)) {
					proof.invalidWindow.Store(true)
				}
			}
			if proof.observeService && !request.RefillBytes && request.Until.After(original.Allowance().Deadline()) {
				first, ok := proof.joinDeadlines.Load(channel.Binding)
				if !ok || !grant.Allowance().Deadline().Equal(request.Until) || grant.Allowance().Bytes() != remaining {
					proof.invalidWindow.Store(true)
				} else if first == original.Allowance().Deadline() {
					proof.continuedSides.LoadOrStore(channel.Binding, request.Until)
				}
			}
			if afterProbe && request.RefillBytes {
				if _, ok := proof.continuedSides.Load(channel.Binding); ok && grant.Allowance().Bytes() > remaining && grant.Allowance().Deadline().After(time.Now()) {
					proof.postProbeRefill.Store(true)
				}
			}
			proof.joinRefillSides.Store(channel.Binding, struct{}{})
			proof.joinRefilled.Add(1)
			if proof.firstJoinRefill != nil {
				proof.notifyFirstJoinRefill.Do(func() { close(proof.firstJoinRefill) })
			}
		}
		return grant, err
	}
}

// Stop at the first actual Publisher response write. The Text worker can
// produce it only after accepting the complete request and its EOF. Keep the
// original authenticated stream and terminal outcome behind this observation.
type installedAcceptedRequestStream struct {
	*observedConnectionOutcome
	ctx       context.Context
	mu        sync.Mutex
	request   [512]byte
	read      int
	eof       bool
	oversized bool
	writing   chan struct{}
	resume    chan struct{}
	first     sync.Once
	unblock   sync.Once
}

func (observed *installedAcceptedRequestStream) Read(body []byte) (int, error) {
	n, err := observed.observedConnectionOutcome.Read(body)
	observed.mu.Lock()
	copied := copy(observed.request[observed.read:], body[:n])
	observed.read += copied
	observed.oversized = observed.oversized || n != copied
	observed.eof = observed.eof || err == io.EOF
	observed.mu.Unlock()
	return n, err
}

func (observed *installedAcceptedRequestStream) Write(body []byte) (int, error) {
	if len(body) > 0 {
		observed.first.Do(func() {
			close(observed.writing)
			select {
			case <-observed.resume:
			case <-observed.ctx.Done():
			}
		})
	}
	if err := observed.ctx.Err(); err != nil {
		return 0, err
	}
	return observed.observedConnectionOutcome.Write(body)
}

func (observed *installedAcceptedRequestStream) requireRequest(t *testing.T) {
	t.Helper()
	var request [0]byte
	observed.mu.Lock()
	defer observed.mu.Unlock()
	if observed.read != len(request) || observed.oversized || !observed.eof || !bytes.Equal(observed.request[:observed.read], request[:]) {
		t.Fatal("Publisher did not receive exactly one original fixed request and EOF")
	}
}

func (observed *installedAcceptedRequestStream) release() {
	observed.unblock.Do(func() { close(observed.resume) })
}

func (observed *installedAcceptedRequestStream) Close() error {
	observed.release()
	return observed.observedConnectionOutcome.Close()
}

func deliverReaderAfterAcceptedRequestLoss(t *testing.T, ctx context.Context, cancel context.CancelFunc, operation *executionruntime.Operation, contract executionruntime.StreamContract, stream *connection.Stream, publisher *installedAcceptedRequestStream, spends *installedRecoverySpends, loseOriginal func()) (bool, *executionruntime.ReaderResult, time.Time, error) {
	t.Helper()
	type delivery struct {
		transferred bool
		result      *executionruntime.ReaderResult
		err         error
	}
	completed := make(chan delivery, 1)
	go func() {
		transferred, result, err := operation.DeliverReaderStream(contract, stream)
		completed <- delivery{transferred, result, err}
	}()
	joined := false
	defer func() {
		publisher.release()
		if !joined {
			cancel()
			if outcome := <-completed; outcome.result != nil {
				outcome.result.Close()
			}
		}
	}()
	select {
	case <-publisher.writing:
	case outcome := <-completed:
		joined = true
		if outcome.result != nil {
			outcome.result.Close()
		}
		t.Fatal("Reader completed before the first original Publisher response", outcome.err)
	case <-ctx.Done():
		t.Fatal("original Publisher did not accept the request", ctx.Err())
	}
	publisher.requireRequest(t)
	if err := spends.presentations.Check(2); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	loseOriginal()
	publisher.release()
	outcome := <-completed
	joined = true
	return outcome.transferred, outcome.result, started, outcome.err
}

func (proof *installedRecoverySpends) observeAdmission(admit receiver.Admit, id [32]byte, budget *hosting.Budget) receiver.Admit {
	if id == installedRecoveryRendezvous {
		proof.joinBudget = budget
	}
	return func(ctx context.Context, channel receiver.Channel, token []byte) (receiving.Grant, error) {
		digest := sha256.Sum256(token)
		grant, err := admit(ctx, channel, token)
		selected := id == installedRecoveryRendezvous && channel.Hello.Purpose == ardp.PurposeDataJoin
		proof.presentations.Observe(selected, channel.Binding, digest, err)
		if selected && err == nil {
			if proof.observeService || !proof.rolloverBoundary.IsZero() {
				proof.joinDeadlines.Store(channel.Binding, grant.Allowance().Deadline())
			}
			if proof.joinAccepted.Add(1) == 2 {
				proof.originalJoinedAt.Store(time.Now().Unix())
			}
		}
		return grant, err
	}
}

func (proof *installedRecoverySpends) requireJoinBudgetReleased(t *testing.T, ctx context.Context) {
	t.Helper()
	if proof.joinBudget == nil {
		t.Fatal("original Rendezvous has no genuine Hosting budget")
	}
	observation, err := proof.joinBudget.Observe(ctx)
	if err != nil || observation.ReservedBytes != 0 {
		t.Fatalf("joined Rendezvous retained Hosting capacity: bytes=%d, error=%v", observation.ReservedBytes, err)
	}
}

// Retain the exact kernel object before any fault. A newly opened path could
// describe a different invocation after systemd has collected this one.
type installedRecoveryWorker struct {
	instance worker.Instance
	events   *os.File
}

func pinInstalledRecoveryWorker(t *testing.T, ctx context.Context, invocation *executionruntime.Invocation, wantRole string) installedRecoveryWorker {
	t.Helper()
	name, role, pid, uid := endpointfixture.InstalledConnectionWorkerIdentity(t, invocation)
	instance, err := worker.ObserveInstance(ctx, name, role)
	if err != nil || role != wantRole || uint64(instance.PID) != pid || uint64(instance.UID) != uid {
		t.Fatal("original worker manager identity differs", err)
	}
	root, err := instance.OpenCleanupScopeEvidence()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	events, err := root.Events()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := events.Close(); err != nil {
			t.Error(err)
		}
	})
	var filesystem syscall.Statfs_t
	if err := syscall.Fstatfs(int(events.Fd()), &filesystem); err != nil || filesystem.Type != 0x63677270 {
		t.Fatal("original cgroup events descriptor is unavailable", err)
	}
	pinned := installedRecoveryWorker{instance: instance, events: events}
	if state, err := pinned.population(); err != nil || state != "populated 1" {
		t.Fatal("original worker cgroup has no running process", err)
	}
	return pinned
}

func (pinned installedRecoveryWorker) population() (string, error) {
	if _, err := pinned.events.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	body, err := io.ReadAll(io.LimitReader(pinned.events, 4096))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(body), "\n") {
		if line == "populated 0" || line == "populated 1" {
			return line, nil
		}
	}
	return "", errors.New("original cgroup population is unavailable")
}

func (pinned installedRecoveryWorker) requireJoined(t *testing.T, parent context.Context) {
	t.Helper()
	state, err := pinned.population()
	if !errors.Is(err, syscall.ENODEV) && (err != nil || state != "populated 0") {
		t.Fatal("original worker cgroup still populated after join", err)
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		output, err := exec.CommandContext(ctx, "systemctl", "list-units", "--no-legend", "--no-pager", "--plain", "--all", "--", pinned.instance.Name).Output()
		if err != nil {
			t.Fatal("original worker unit collection could not be observed", err)
		}
		if strings.TrimSpace(string(output)) == "" {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("original worker unit remained loaded after join")
		case <-ticker.C:
		}
	}
}

// Retain the original Rendezvous separately from the installed Endpoints.
// A new listener uses the same duty, spend journal and Hosting budget.
type installedFileAttachmentLoss struct {
	original      *receiver.Receiver
	config        receiver.ReceiverConfig
	originalClose error
}

func (loss *installedFileAttachmentLoss) observe(id [32]byte, config receiver.ReceiverConfig, original *receiver.Receiver) {
	if id == installedRecoveryRendezvous {
		loss.config, loss.original = config, original
	}
}

// Cleanup rereads the original actor's joined result after the fault worker
// has been joined. Every other receiver or replacement failure remains fatal.
func (loss *installedFileAttachmentLoss) expectedClose(err error) bool {
	return err != nil && err == loss.originalClose
}

// Losing the real Rendezvous after a paid refill puts the cut inside the
// installed read. Neither Endpoint nor its CLI receives a fault-control call.
func readThroughAttachmentLoss(t *testing.T, loss *installedFileAttachmentLoss, proof *installedRecoverySpends, read func()) {
	t.Helper()
	if loss.original == nil {
		t.Fatal("missing original file Rendezvous")
	}
	finished := make(chan struct{})
	joined := make(chan error, 1)
	go func() {
		select {
		case <-proof.firstJoinRefill:
		case <-finished:
			joined <- errors.New("file read returned before a paid JOIN refill")
			return
		case <-t.Context().Done():
			joined <- t.Context().Err()
			return
		}
		if proof.joinAccepted.Load() != 2 {
			joined <- errors.New("file lost its original two JOIN admissions before injection")
			return
		}
		at := time.Now()
		loss.originalClose = loss.original.Close()
		next, err := receiver.Listen(t.Context(), loss.config)
		if err == nil {
			t.Cleanup(func() {
				if err := next.Close(); err != nil {
					t.Error("replacement Rendezvous cleanup", err)
				}
			})
			t.Logf("reopened original Rendezvous duty after %s; retained original close result: %v", time.Since(at), loss.originalClose)
		}
		joined <- err
	}()
	defer func() {
		close(finished)
		if err := <-joined; err != nil {
			t.Error("installed file Attachment interruption", err)
		}
	}()
	read()
}
