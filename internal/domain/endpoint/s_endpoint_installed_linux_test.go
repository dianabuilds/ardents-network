//go:build linux && document_worker_installed && join_limits && connection_limits

package endpoint_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	endpointpublisher "github.com/dianabuilds/ardents-network/internal/domain/endpoint/publisher"
	endpointreader "github.com/dianabuilds/ardents-network/internal/domain/endpoint/reader"
	"github.com/dianabuilds/ardents-network/internal/domain/execution"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// TestSInstalledEndpointByteStreamTCP carries application bytes in both
// directions through the installed Reader and Publisher applications using the
// isolated S editions of Route, JOIN and Service Connection.
func TestSInstalledEndpointByteStreamTCP(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("invalid environment: original non-root installed Endpoint required")
	}
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP} {
		t.Run(string(carrier), func(t *testing.T) {
			runSInstalledEndpointByteStream(t, carrier, 64<<10, 64<<10)
		})
	}
}

// TestSInstalledEndpointSustainedTCP crosses several 16 MiB low-water
// thresholds on both directions so the original Reader and Publisher JOINS
// complete multiple paid ADMIT/ACCEPT refills while the Connection actors
// advance acknowledged continuous windows through the installed Endpoints.
func TestSInstalledEndpointSustainedTCP(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("invalid environment: original non-root installed Endpoint required")
	}
	proof := &installedRecoverySpends{}
	runSInstalledEndpointByteStreamObserved(t, transport.ClosedCarrierTCP, 26<<20, 26<<20,
		&installedReceiverEvidence{sharedLoopbackMiB: 4096, recovery: proof})
	if admitted := proof.joinAccepted.Load(); admitted != 2 {
		t.Fatalf("original JOIN admissions = %d, want 2", admitted)
	}
	sides := 0
	proof.joinRefillSides.Range(func(_, _ any) bool { sides++; return true })
	if sides != 2 {
		t.Fatalf("refilled %d distinct JOIN sides, want 2", sides)
	}
	if refills := proof.joinRefilled.Load(); refills < 2 {
		t.Fatalf("accepted JOIN refills = %d, want multiple", refills)
	}
	t.Logf("S sustained original JOIN admissions=%d, accepted JOIN refills=%d", proof.joinAccepted.Load(), proof.joinRefilled.Load())
}

// TestSInstalledEndpointRecoveryTCP interrupts the original Rendezvous relay
// after one byte exchange in each direction, restarts a same-duty listener and
// proves the same Endpoint byte streams continue over fresh JOIN admissions on
// the replacement physical path.
func TestSInstalledEndpointRecoveryTCP(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("invalid environment: original non-root installed Endpoint required")
	}
	proof := &installedRecoverySpends{}
	var mu sync.Mutex
	var joinConfig receiver.ReceiverConfig
	var joinServer *receiver.Receiver
	evidence := &installedReceiverEvidence{sharedLoopbackMiB: 4096, recovery: proof}
	evidence.observe = func(id [32]byte, config receiver.ReceiverConfig, server *receiver.Receiver) {
		if id == installedRecoveryRendezvous {
			mu.Lock()
			joinConfig, joinServer = config, server
			mu.Unlock()
		}
	}
	var originalClose error
	evidence.retirement = func(err error) bool {
		mu.Lock()
		defer mu.Unlock()
		return originalClose != nil && errors.Is(err, originalClose)
	}
	forward := sInstalledEndpointPayload(1<<20, 0x5a)
	reply := sInstalledEndpointPayload(1<<20, 0xa5)
	runSInstalledEndpointByteStreamObserved(t, transport.ClosedCarrierTCP, len(forward), len(reply), evidence,
		func(t *testing.T, ctx context.Context, published, read endpointstream.Stream) {
			helloForward := sInstalledEndpointPayload(4<<10, 0x11)
			helloReply := sInstalledEndpointPayload(4<<10, 0x22)
			sInstalledEndpointExchange(t, ctx, published, read, helloForward, helloReply)
			mu.Lock()
			config, server := joinConfig, joinServer
			mu.Unlock()
			if server == nil {
				t.Fatal("original Rendezvous receiver absent")
			}
			mu.Lock()
			originalClose = server.Close()
			mu.Unlock()
			select {
			case <-server.Done():
			default:
				t.Fatal("original Rendezvous receiver did not join")
			}
			replacement, err := receiver.Listen(t.Context(), config)
			if err != nil {
				t.Fatal("same-duty genuine Rendezvous restart", err)
			}
			t.Cleanup(func() {
				if err := replacement.Close(); err != nil {
					t.Error(err)
				}
			})
			deadline := time.Now().Add(20 * time.Second)
			for proof.joinAccepted.Load() < 4 {
				if !time.Now().Before(deadline) {
					t.Fatalf("replacement JOIN admissions absent: %d", proof.joinAccepted.Load())
				}
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(25 * time.Millisecond):
				}
			}
		})
	if admitted := proof.joinAccepted.Load(); admitted < 4 {
		t.Fatalf("JOIN admissions after replacement = %d, want at least 4", admitted)
	}
	t.Logf("S recovery JOIN admissions=%d", proof.joinAccepted.Load())
}

func sInstalledEndpointPayload(size int, seed byte) []byte {
	body := make([]byte, size)
	for index := range body {
		body[index] = byte(index*31) ^ seed
	}
	return body
}

func sInstalledEndpointEvidence(uint64) *installedReceiverEvidence {
	// Isolated S receivers admit whole class limits per paying channel; the
	// provider budget is an accounting bound, not allocated memory.
	return &installedReceiverEvidence{sharedLoopbackMiB: 4096}
}

func runSInstalledEndpointByteStream(t *testing.T, carrier transport.CarrierProfile, forwardBytes, replyBytes int) {
	t.Helper()
	runSInstalledEndpointByteStreamObserved(t, carrier, forwardBytes, replyBytes,
		sInstalledEndpointEvidence(uint64(forwardBytes+replyBytes)))
}

func runSInstalledEndpointByteStreamObserved(t *testing.T, carrier transport.CarrierProfile, forwardBytes, replyBytes int, evidence *installedReceiverEvidence, during ...func(*testing.T, context.Context, endpointstream.Stream, endpointstream.Stream)) {
	t.Helper()
	forward := sInstalledEndpointPayload(forwardBytes, 0x5a)
	reply := sInstalledEndpointPayload(replyBytes, 0xa5)
	// The guest driver verifies lo before the Endpoint service starts.
	// Use its fresh per-receiver budgets without a network inventory query
	// inside the restricted service. Keep sharedLoopbackMiB for refills.
	evidence.cohort = &readerGroup{capacity: evidence.sharedLoopbackMiB}
	f, _ := installedServiceNetwork(t, string(carrier), evidence)
	instance, _ := installedPublisherInstance(t, f.profile.NetworkID)
	timeout := 4 * time.Minute
	if forwardBytes+replyBytes > int(admission.ForwardClass.ByteLimit()) {
		timeout = 12 * time.Minute
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	readerPrincipal, publisherPrincipal := [32]byte{2}, [32]byte{3}
	local, err := executionruntime.New(execution.Config{ID: [32]byte{1}, Grants: []execution.Grant{
		{Principal: readerPrincipal, Surface: execution.Connection}, {Principal: publisherPrincipal, Surface: execution.Administration},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := local.Close(); err != nil {
			t.Error(err)
		}
	}()
	root := t.TempDir()
	plan := funding.Plan{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "reader"), Domain: 1}
	publisherRoute := plan
	publisherRoute.Domain = 4
	publisherRoute.InteriorRoot = filepath.Join(root, "introduction")
	publisherRoute.SourceInteriorRoot = filepath.Join(root, "publisher-source")
	publisherRoute.ResponderInteriorRoot = filepath.Join(root, "responder")
	roles := []selection.RoleConfig{
		{InteriorRoot: plan.InteriorRoot, Domain: 1}, {InteriorRoot: publisherRoute.InteriorRoot, Domain: 4},
		{InteriorRoot: publisherRoute.SourceInteriorRoot, Domain: 1}, {InteriorRoot: publisherRoute.ResponderInteriorRoot, Domain: 3},
	}
	if err := os.Mkdir(plan.EntryRoot, 0700); err != nil {
		t.Fatal(err)
	}
	for _, role := range roles {
		if err := os.Mkdir(role.InteriorRoot, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := selection.InitializeInstallation(selection.InstallationConfig{EntryRoot: plan.EntryRoot, Current: f.current}, roles...); err != nil {
		t.Fatal(err)
	}
	authority := fundingAuthority(f.authority)
	routes, err := funding.OpenParents(plan, authority)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := routes.Close(); err != nil {
			t.Error(err)
		}
	}()
	reader := endpointreader.New(endpointreader.Config{Local: local, Principal: readerPrincipal, NetworkID: f.profile.NetworkID, Plan: plan, Authority: authority,
		Holder: routePermissionStock(t, f, admission.AllocationUser, [3]uint32{32, 256, 0}), Check: ctx.Err, Parents: routes})
	publisher := endpointpublisher.New(endpointpublisher.Config{Context: ctx, Local: local, Principal: publisherPrincipal,
		Plan: instance, Route: publisherRoute, Authority: authority,
		Holder: routePermissionStock(t, f, admission.AllocationPublisher, [3]uint32{32, 256, 16}), Check: ctx.Err, Failed: cancel, Parents: routes})
	defer func() {
		if err := publisher.Close(); err != nil {
			t.Error(err)
		}
	}()
	published, err := publisher.OpenByteStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	link, err := publisher.PublishedLink(ctx)
	if err != nil {
		t.Fatal(errors.Join(err, published.Close()))
	}
	read, err := reader.Open(ctx, endpointstream.Request{Destination: endpointstream.TargetLink, Value: link})
	if err != nil {
		t.Fatal(errors.Join(err, published.Close()))
	}
	defer func() {
		if err := read.Close(); err != nil {
			t.Error(err)
		}
	}()
	defer func() {
		if err := published.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, hook := range during {
		hook(t, ctx, published, read)
	}
	sInstalledEndpointExchange(t, ctx, published, read, forward, reply)
	if err := errors.Join(published.CloseInput(), read.CloseInput()); err != nil {
		t.Fatal(err)
	}
	sInstalledEndpointDrainEOF(t, ctx, published, read)
	for _, stream := range []endpointstream.Stream{published, read} {
		select {
		case outcome, open := <-stream.Done():
			if !open || outcome.Class != endpointstream.CleanClose {
				t.Fatalf("S byte-stream outcome %+v, open=%t", outcome, open)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	for _, stream := range []endpointstream.Stream{published, read} {
		cleanup, ok := stream.(interface{ JoinedCleanup() error })
		if !ok {
			continue
		}
		if err := cleanup.JoinedCleanup(); err != nil {
			t.Fatal(err)
		}
	}
}

// sInstalledEndpointDrainEOF consumes each directional EOF after both peers
// closed their sending directions; the authenticated Terminal exchange then
// permits orderly Route retirement.
func sInstalledEndpointDrainEOF(t *testing.T, ctx context.Context, published, read endpointstream.Stream) {
	t.Helper()
	type result struct {
		side string
		err  error
	}
	results := make(chan result, 2)
	for _, entry := range []struct {
		side   string
		stream endpointstream.Stream
	}{{"publisher", published}, {"reader", read}} {
		go func() {
			var buffer [1]byte
			for {
				n, err := entry.stream.Read(buffer[:])
				if n != 0 {
					results <- result{side: entry.side, err: errors.New("trailing bytes after peer close")}
					return
				}
				if err == io.EOF {
					results <- result{side: entry.side}
					return
				}
				if err != nil {
					results <- result{side: entry.side, err: err}
					return
				}
			}
		}()
	}
	for range 2 {
		select {
		case outcome := <-results:
			if outcome.err != nil {
				t.Fatalf("%s EOF drain: %v", outcome.side, outcome.err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func sInstalledEndpointExchange(t *testing.T, ctx context.Context, published, read endpointstream.Stream, forward, reply []byte) {
	t.Helper()
	type result struct {
		side string
		err  error
	}
	results := make(chan result, 4)
	write := func(side string, stream endpointstream.Stream, body []byte) {
		go func() {
			_, err := stream.Write(body)
			results <- result{side: side + " write", err: err}
		}()
	}
	receive := func(side string, stream endpointstream.Stream, want []byte) {
		go func() {
			got := make([]byte, len(want))
			_, err := io.ReadFull(stream, got)
			if err == nil && !bytes.Equal(got, want) {
				err = errors.New(side + " payload differs")
			}
			results <- result{side: side + " read", err: err}
		}()
	}
	write("publisher", published, forward)
	receive("reader", read, forward)
	write("reader", read, reply)
	receive("publisher", published, reply)
	for range 4 {
		select {
		case result := <-results:
			if result.err != nil {
				t.Fatalf("%s: %v", result.side, result.err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
