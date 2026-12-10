//go:build linux && document_worker_installed

package endpoint_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/administration"
	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	endpointserver "github.com/dianabuilds/ardents-network/internal/application/endpointstream/server"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	endpointpublisher "github.com/dianabuilds/ardents-network/internal/domain/endpoint/publisher"
	endpointreader "github.com/dianabuilds/ardents-network/internal/domain/endpoint/reader"
	"github.com/dianabuilds/ardents-network/internal/domain/execution"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/publication"
	"github.com/dianabuilds/ardents-network/internal/domain/reachability"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	endpointfixture "github.com/dianabuilds/ardents-network/tests/e2e/endpoint"
)

func TestInstalledDocumentCommandsThroughJoinedNetworkTCP(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("invalid environment: original non-root installed Endpoint required")
	}
	t.Run(string(transport.ClosedCarrierTCP), func(t *testing.T) {
		for _, scenario := range []struct {
			name string
			size int
		}{
			{"empty", 0}, {"reference", 64 << 10}, {"maximum", filetransfer.MaximumBytes}, {"refresh", 64 << 10}, {"stream-withdraw", 0},
		} {
			t.Run(scenario.name, func(t *testing.T) {
				binary := scenario.name == "reference"
				snapshot := bytes.Repeat([]byte{'x'}, scenario.size)
				if binary {
					for index := range snapshot {
						snapshot[index] = byte(index)
					}
				}
				runInstalledDocumentCommandsThroughJoinedNetwork(t, snapshot, binary, scenario.name)
			})
		}
	})
}

func runInstalledDocumentCommandsThroughJoinedNetwork(t *testing.T, snapshot []byte, binary bool, scenario string) {
	t.Helper()
	if scenario == "refresh" && time.Until(time.Now().UTC().Truncate(time.Hour).Add(time.Hour)) < 16*time.Minute {
		t.Fatal("invalid environment: installed document command test needs sixteen minutes in the original token hour")
	}
	f, store := installedServiceNetwork(t, string(transport.ClosedCarrierTCP))
	instance, target := installedRecoveryInstance(t, f.profile.NetworkID)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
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
		Holder: routePermissionStock(t, f, admission.AllocationUser, [3]uint32{32, 32, 0}), Check: ctx.Err, Parents: routes})
	var withdrawEntered, resume chan struct{}
	if scenario == "stream-withdraw" {
		withdrawEntered, resume = make(chan struct{}), make(chan struct{})
		var once sync.Once
		current := authority.Current
		authority = funding.Observe(func() (network.RuntimeView, error) {
			if publicationSwitchFrame("github.com/dianabuilds/ardents-network/internal/domain/route/introduction.(*HolderRegistration).Withdraw") {
				once.Do(func() {
					close(withdrawEntered)
					select {
					case <-resume:
					case <-ctx.Done():
					}
				})
			}
			return current()
		}, authority.Witness, authority.Presentation)
	}
	publisher := endpointpublisher.New(endpointpublisher.Config{Context: ctx, Local: local, Principal: publisherPrincipal,
		Plan: instance, Route: publisherRoute, Authority: authority,
		Holder: routePermissionStock(t, f, admission.AllocationPublisher, [3]uint32{32, 32, 8}), Check: ctx.Err, Failed: cancel, Parents: routes})
	defer func() {
		if err := publisher.Close(); err != nil {
			t.Error(err)
		}
	}()
	if scenario == "stream-withdraw" {
		verifyInstalledStreamWithdrawal(t, ctx, publisher, reader, withdrawEntered, resume)
		return
	}
	sockets := t.TempDir()
	readSocket, publishSocket := filepath.Join(sockets, "read"), filepath.Join(sockets, "publish")
	readerListener, err := endpointserver.Listen(readSocket, reader)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := readerListener.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := os.Mkdir(instance.Root, 0700); err != nil {
		t.Fatal(err)
	}
	storage, err := endpointpublisher.OpenSnapshotStorage(ctx, instance.Root, math.MaxInt64)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := storage.Close(); err != nil {
			t.Error(err)
		}
	}()
	publisherListener, err := administration.Listen(publishSocket, publisher, func(caller context.Context, size int64, receive func(context.Context, io.Writer) error) error {
		return publisher.StageSnapshot(caller, storage, size, receive)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := publisherListener.Close(); err != nil {
			t.Error(err)
		}
	}()
	var awaitRefresh func()
	if scenario == "refresh" {
		awaitRefresh = func() {
			endpointfixture.VerifyInstalledDocumentRefresh(t, ctx, store, f.profile.NetworkID, f.profile.Digest, target, func(first reachability.Descriptor) {
				installedPublisherSubmitNonce(t, f, first, false)
			})
		}
	}
	var activations uint64
	if binary {
		link, err := publication.TargetLink(f.profile.NetworkID, target)
		if err != nil {
			t.Fatal(err)
		}
		activations = verifyInstalledBusyReader(t, ctx, reader, routes, roles[0], link)
	}
	endpointfixture.VerifyInstalledDocumentCommands(t, ctx, readSocket, publishSocket, snapshot, f.profile.NetworkID, target, binary, awaitRefresh)
	if binary {
		next := installedReaderActivations(t, ctx)
		if next != activations+1 {
			t.Fatalf("released Interior and exact CLI transfer: reader activations %d -> %d, want one", activations, next)
		}
		t.Logf("released Interior and exact CLI transfer: reader activations %d -> %d", activations, next)
	}
}

func verifyInstalledBusyReader(t *testing.T, ctx context.Context, reader *endpointreader.Reader, routes *funding.Parents, role selection.RoleConfig, link string) uint64 {
	t.Helper()
	held, err := routes.Entry().BorrowContext(ctx, role)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := held.Close(); err != nil {
			t.Error(err)
		}
	}()

	before := installedReaderActivations(t, ctx)
	stream, err := reader.Open(ctx, endpointstream.Request{Destination: endpointstream.TargetLink, Value: link})
	if stream != nil {
		t.Fatalf("occupied Interior admitted a Reader: %v", stream.Close())
	}
	if err == nil {
		t.Fatal("occupied Interior did not refuse")
	}
	after := installedReaderActivations(t, ctx)
	t.Logf("occupied Interior: reader activations %d -> %d, refusal %v", before, after, err)
	if before != after {
		t.Fatal("occupied Interior activated a worker")
	}
	return after
}

func installedReaderActivations(t *testing.T, ctx context.Context) uint64 {
	t.Helper()
	output, err := exec.CommandContext(ctx, "systemctl", "show", "ardents-text-reader.socket", "--property=NAccepted", "--value").Output()
	if err != nil {
		t.Fatalf("read socket activation count: %v", err)
	}
	accepted, err := strconv.ParseUint(strings.TrimSpace(string(output)), 10, 64)
	if err != nil {
		t.Fatalf("invalid socket activation count: %q", output)
	}
	return accepted
}

// Hold the actual automatic owning request after authenticated terminal. The
// fresh Administration request must take the committed Endpoint Publication
// while the same runtime is still sending that original WITHDRAW.
func verifyInstalledStreamWithdrawal(t *testing.T, ctx context.Context, publisher *endpointpublisher.Publisher, reader *endpointreader.Reader, entered <-chan struct{}, resume chan struct{}) {
	t.Helper()
	var once sync.Once
	release := func() { once.Do(func() { close(resume) }) }
	published, err := publisher.OpenByteStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer published.Close()
	defer release()
	link, err := publisher.PublishedLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	read, err := reader.Open(ctx, endpointstream.Request{Destination: endpointstream.TargetLink, Value: link})
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	defer release()
	for i, direction := range [][2]endpointstream.Stream{{published, read}, {read, published}} {
		want := []byte{byte(i), 0xff}
		if n, err := direction[0].Write(want); n != len(want) || err != nil {
			t.Fatal("write", n, err)
		}
		var got [2]byte
		if _, err := io.ReadFull(direction[1], got[:]); err != nil || !bytes.Equal(got[:], want) {
			t.Fatal("read", got, err)
		}
	}
	if err := errors.Join(read.CloseInput(), published.CloseInput()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case outcome := <-published.Done():
		t.Fatal("stream ended before automatic withdrawal reached Route", outcome)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	done := make(chan error, 1)
	go func() { done <- publisher.Withdraw(ctx) }()
	// Before explicit withdrawal, Link reaches the sealed runtime. Once the
	// Endpoint hands its active owner to the request, Link refuses locally.
	for {
		_, err := publisher.PublishedLink(ctx)
		if err != nil && err.Error() == "installed Publication is unavailable" {
			break
		}
		select {
		case err := <-done:
			t.Fatal("explicit withdrawal preceded registration join", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	release()
	if err := <-done; err != nil {
		t.Fatal("explicit withdrawal", err)
	}
	for _, stream := range []endpointstream.Stream{published, read} {
		if outcome, ok := <-stream.Done(); !ok || outcome.Class != endpointstream.CleanClose {
			t.Fatal("original byte-stream result", outcome, ok)
		}
	}
}
