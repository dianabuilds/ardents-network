package administration

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type snapshotTestOwner struct {
	testInterface
	snapshot func(context.Context, []byte) error
}

func (owner snapshotTestOwner) stage(ctx context.Context, _ int64, receive func(context.Context, io.Writer) error) error {
	var body bytes.Buffer
	if err := receive(ctx, &body); err != nil {
		return err
	}
	return owner.snapshot(ctx, body.Bytes())
}
func snapshotTestServer(t *testing.T, owner Interface) (string, Server) {
	t.Helper()
	path := filepath.Join(os.TempDir(), fmt.Sprintf("as-%d.sock", time.Now().UnixNano()))
	var stage func(context.Context, int64, func(context.Context, io.Writer) error) error
	if fixture, ok := owner.(snapshotTestOwner); ok {
		stage = fixture.stage
	}
	server, err := Listen(path, owner, stage)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return path, server
}
func TestSnapshotAdministrationTransfersExactContent(t *testing.T) {
	for _, size := range []int{0, 65536, 4<<20 + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			body := bytes.Repeat([]byte{0xff}, size)
			var calls atomic.Int32
			path, _ := snapshotTestServer(t, snapshotTestOwner{
				snapshot: func(_ context.Context, got []byte) error {
					calls.Add(1)
					if !bytes.Equal(got, body) {
						return errors.New("snapshot differs")
					}
					return nil
				},
			})
			outcome, err := requestSnapshotBytes(t.Context(), path, body)
			if err != nil || outcome != Published || calls.Load() != 1 {
				t.Fatalf("publication = %q, %v, calls %d", outcome, err, calls.Load())
			}
		})
	}
}
func TestSnapshotAdministrationNeverFallsBackToBodylessPublish(t *testing.T) {
	var calls atomic.Int32
	path, _ := snapshotTestServer(t, testInterface{publish: func(context.Context) error { calls.Add(1); return nil }})
	if _, err := requestSnapshotBytes(t.Context(), path, []byte("private document")); err == nil || calls.Load() != 0 {
		t.Fatalf("old owner accepted snapshot or bodyless fallback, calls %d", calls.Load())
	}
}
func TestSnapshotAdministrationRefusesMalformedWireBeforeOwner(t *testing.T) {
	var calls atomic.Int32
	path, _ := snapshotTestServer(t, snapshotTestOwner{snapshot: func(context.Context, []byte) error { calls.Add(1); return nil }})
	frame := func(length uint64, body []byte) []byte {
		raw := append([]byte(snapshotRequest), binary.BigEndian.AppendUint64(nil, length)...)
		return append(raw, body...)
	}
	for _, test := range []struct {
		raw      []byte
		response string
	}{
		{frame(1<<63, nil), "unavailable\n"},
		{frame(1<<32, nil), "ready\nunavailable\n"},
		{[]byte("snapshot\n\x00\x00\x00\x00"), "unavailable\n"},
		{[]byte(snapshotRequest + "short"), "unavailable\n"},
		{frame(1, nil), "ready\nunavailable\n"},
		{frame(1, []byte{0xff}), "ready\nunavailable\n"},
		{frame(0, []byte{0}), "ready\nunavailable\n"},
		{frame(0, []byte{1, 0}), "ready\nunavailable\n"},
	} {
		socket, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		_ = socket.SetDeadline(time.Now().Add(time.Second))
		_, _ = socket.Write(test.raw)
		_ = socket.CloseWrite()
		response, err := io.ReadAll(socket)
		_ = socket.Close()
		if err != nil || string(response) != test.response {
			t.Fatalf("refusal = %q, %v", response, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("malformed snapshot reached publication owner")
	}
	if outcome, err := requestSnapshotBytes(t.Context(), path, []byte("next snapshot")); err != nil || outcome != Published || calls.Load() != 1 {
		t.Fatalf("next publication = %q, %v, calls %d", outcome, err, calls.Load())
	}
}

func TestSnapshotTailKeepsCommitDeadline(t *testing.T) {
	for _, earlier := range []bool{false, true} {
		name := "idle bound"
		if earlier {
			name = "original deadline"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started := time.Now()
				first := started.Add(25 * time.Second)
				second := started.Add(50 * time.Second)
				commit := second.Add(time.Second)
				limit := commit.Add(SnapshotTimeout)
				owner := t.Context()
				wantContextErr := context.Canceled
				if earlier {
					limit = commit.Add(4 * time.Second)
					wantContextErr = context.DeadlineExceeded
					var cancel context.CancelFunc
					owner, cancel = context.WithDeadline(owner, limit)
					defer cancel()
				}
				ctx, cancel := context.WithCancel(owner)
				defer cancel()
				watchdog := time.AfterFunc(SnapshotTimeout, cancel)
				defer watchdog.Stop()
				connection := &snapshotTimedInput{
					bytes: []byte{'a', 'b', snapshotCommit, 'c', 'd'},
					ready: []time.Time{first, second, commit, limit.Add(-2 * time.Second), limit.Add(-time.Second), limit.Add(time.Second)},
				}
				input := snapshotProgressReader{requestInput{connection: connection, deadline: started.Add(SnapshotTimeout)}, watchdog}
				var staged bytes.Buffer
				err := receiveSnapshotBody(ctx, &input, &staged, 2)
				synctest.Wait()
				if !errors.Is(err, errSnapshotUnreadTail) || staged.String() != "ab" || len(connection.bytes) != 0 {
					t.Fatalf("staging = %q, %v, unread fixture bytes %d", &staged, err, len(connection.bytes))
				}
				if !time.Now().Equal(limit) || ctx.Err() != wantContextErr {
					t.Fatalf("tail returned after %v with context error %v, want expiry at %v", time.Since(started), ctx.Err(), limit.Sub(started))
				}
			})
		})
	}
}

// snapshotTimedInput models byte readiness and a read deadline on the test clock.
type snapshotTimedInput struct {
	bytes    []byte
	ready    []time.Time // one time per byte, then the time of EOF
	deadline time.Time
}

func (input *snapshotTimedInput) SetReadDeadline(deadline time.Time) error {
	input.deadline = deadline
	return nil
}

func (input *snapshotTimedInput) Read(p []byte) (int, error) {
	if !input.ready[0].Before(input.deadline) {
		time.Sleep(time.Until(input.deadline))
		return 0, os.ErrDeadlineExceeded
	}
	time.Sleep(time.Until(input.ready[0]))
	if len(input.bytes) == 0 {
		return 0, io.EOF
	}
	p[0] = input.bytes[0]
	input.bytes = input.bytes[1:]
	input.ready = input.ready[1:]
	return 1, nil
}

type snapshotCleanupTestError struct{ error }

func (failure snapshotCleanupTestError) Unwrap() error                { return failure.error }
func (failure snapshotCleanupTestError) JoinedSnapshotCleanup() error { return failure.error }

func TestSnapshotRefusalWaitsForStagingCleanup(t *testing.T) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("as-%d.sock", time.Now().UnixNano()))
	rejected := make(chan error, 1)
	release := make(chan struct{})
	physical := errors.New("original stage close failed")
	diagnostic := errors.New("Endpoint report failed")
	server, err := Listen(path, testInterface{}, func(ctx context.Context, _ int64, receive func(context.Context, io.Writer) error) error {
		err := receive(ctx, io.Discard)
		rejected <- err
		select {
		case <-release:
		case <-ctx.Done():
		}
		return errors.Join(errors.Join(err, snapshotCleanupTestError{physical}), diagnostic)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	socket, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if err := socket.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := beginSnapshot(socket, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := socket.Write([]byte{0}); err != nil {
		t.Fatal(err)
	}
	if err := socket.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	var logical error
	select {
	case logical = <-rejected:
		if logical == nil {
			t.Fatal("bad commit marker reached the staging commit")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("staging did not reject the commit marker")
	}
	if err := socket.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	var first [1]byte
	if n, err := socket.Read(first[:]); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("terminal response preceded staging cleanup: bytes %d, error %v", n, err)
	}
	close(release)
	if err := socket.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if response, err := io.ReadAll(socket); err != nil || string(response) != "unavailable\n" {
		t.Fatalf("joined refusal = %q, %v", response, err)
	}
	if err := server.Close(); !errors.Is(err, physical) || errors.Is(err, logical) || errors.Is(err, diagnostic) {
		t.Fatalf("Close = %v, want only the original stage failure", err)
	}
}

func TestSnapshotCloseJoinsOriginalStaging(t *testing.T) {
	for _, tc := range []struct {
		name     string
		physical error
	}{
		{name: "plain cancellation"},
		{name: "close failure", physical: errors.New("original stage close failed")},
		{name: "physical cancellation", physical: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logical := errors.New("publication refused")
			entered, cleaning, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			releaseCleanup := sync.OnceFunc(func() { close(release) })
			defer releaseCleanup()
			path, server := snapshotTestServer(t, snapshotTestOwner{snapshot: func(ctx context.Context, _ []byte) error {
				close(entered)
				<-ctx.Done()
				close(cleaning)
				<-release
				if tc.physical != nil {
					return errors.Join(logical, snapshotCleanupTestError{tc.physical})
				}
				return ctx.Err()
			}})
			request := make(chan error, 1)
			go func() {
				_, err := requestSnapshotBytes(t.Context(), path, []byte("provisional"))
				request <- err
			}()
			select {
			case <-entered:
			case err := <-request:
				t.Fatal("request ended before staging", err)
			case <-time.After(3 * time.Second):
				t.Fatal("request did not enter staging")
			}
			closed := make(chan error, 2)
			go func() { closed <- server.Close() }()
			select {
			case <-cleaning:
			case err := <-closed:
				t.Fatal("Close returned before staging began cleanup", err)
			case <-time.After(3 * time.Second):
				t.Fatal("Close did not interrupt staging")
			}
			parallel := make(chan struct{})
			go func() {
				close(parallel)
				closed <- server.Close()
			}()
			<-parallel
			select {
			case err := <-closed:
				t.Fatal("Close returned with staging cleanup held", err)
			case <-time.After(30 * time.Millisecond):
			}
			releaseCleanup()
			var first error
			select {
			case first = <-closed:
			case <-time.After(3 * time.Second):
				t.Fatal("Close did not return after staging joined")
			}
			if !errors.Is(first, tc.physical) || errors.Is(first, logical) {
				t.Fatalf("Close = %v, want only %v", first, tc.physical)
			}
			if other, repeated := <-closed, server.Close(); other != first || repeated != first {
				t.Fatal("Close did not retain one result", first, other, repeated)
			}
			if err := <-request; err == nil {
				t.Fatal("interrupted request published")
			}
		})
	}
}

func TestSnapshotCloseRetainsFirstPhysicalFailure(t *testing.T) {
	logical := errors.New("publication refused")
	first := errors.New("first physical failure")
	second := errors.New("second physical failure")
	path, listener := snapshotTestServer(t, snapshotTestOwner{snapshot: func(_ context.Context, body []byte) error {
		switch string(body) {
		case "success":
			return nil
		case "first":
			return errors.Join(logical, snapshotCleanupTestError{first})
		case "second":
			return errors.Join(logical, snapshotCleanupTestError{second})
		default:
			return logical
		}
	}})
	for _, body := range []string{"success", "logical", "first", "second"} {
		outcome, err := requestSnapshotBytes(t.Context(), path, []byte(body))
		if body == "success" && (outcome != Published || err != nil) || body != "success" && err == nil {
			t.Fatalf("request %q = %q, %v", body, outcome, err)
		}
		if body == "logical" {
			srv := listener.(*server)
			srv.mu.Lock()
			retained := srv.snapshotCleanup
			srv.mu.Unlock()
			if retained != nil {
				t.Fatal("successful publication or logical refusal occupied cleanup", retained)
			}
		}
	}
	if err := listener.Close(); !errors.Is(err, first) || errors.Is(err, second) || errors.Is(err, logical) {
		t.Fatalf("Close = %v, want only the first physical failure", err)
	}
}

func TestSnapshotAdministrationDiscardsCompleteBodyAfterClientVerificationFails(t *testing.T) {
	var calls atomic.Int32
	path, server := snapshotTestServer(t, snapshotTestOwner{
		snapshot: func(context.Context, []byte) error {
			calls.Add(1)
			return nil
		},
	})
	readFailure := &os.PathError{Op: "read", Path: "/private/selected-document", Err: errors.New("device read failed")}
	body := []byte{0x00, 0x80, 0xff}
	outcome, err := requestSnapshot(t.Context(), path, func(output io.ReadWriter) error {
		if err := beginSnapshot(output, int64(len(body))); err != nil {
			return err
		}
		if _, err := output.Write(body); err != nil {
			return err
		}
		return errors.Join(errPublicationSourceRead, readFailure)
	})
	if outcome != "" || !errors.Is(err, readFailure) {
		t.Fatalf("publication = %q, %v; want verification failure", outcome, err)
	}
	if message := PublishFailure(err); message != "could not read the selected file for publication" {
		t.Fatalf("publication diagnostic = %q", message)
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("unconfirmed bytes reached the publication owner")
	}
}

func TestSnapshotAdministrationSerializesAllocationAndJoinsShutdown(t *testing.T) {
	entered := make(chan struct{})
	joined := make(chan struct{})
	path, server := snapshotTestServer(t, snapshotTestOwner{
		withdraw: func(context.Context) error { return nil },
		snapshot: func(ctx context.Context, body []byte) error {
			close(entered)
			<-ctx.Done()
			close(joined)
			return ctx.Err()
		},
	})
	completed := make(chan error, 1)
	go func() { _, err := requestSnapshotBytes(t.Context(), path, []byte("snapshot")); completed <- err }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("owner did not start")
	}
	if _, err := requestSnapshotBytes(t.Context(), path, []byte("second")); err == nil {
		t.Fatal("overlapping snapshot accepted")
	}
	if outcome, err := Request(t.Context(), path, Withdraw); err != nil || outcome != Withdrawn {
		t.Fatalf("withdrawal was blocked by snapshot: %q, %v", outcome, err)
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-joined:
	default:
		t.Fatal("shutdown did not join snapshot owner")
	}
	select {
	case err := <-completed:
		if err == nil {
			t.Fatal("cancelled publication reported success")
		}
	case <-time.After(time.Second):
		t.Fatal("client did not terminate")
	}
}
func TestSnapshotClientRejectsInvalidInputAndWrongSuccess(t *testing.T) {
	for _, invalid := range []struct {
		name string
		ctx  context.Context
		body []byte
	}{
		{"nil-context", nil, nil},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			if _, err := requestSnapshotBytes(invalid.ctx, "", invalid.body); err == nil {
				t.Fatal("invalid snapshot accepted")
			}
		})
	}
	path, _ := snapshotTestServer(t, snapshotTestOwner{snapshot: func(context.Context, []byte) error { return errors.New("not committed") }})
	if _, err := requestSnapshotBytes(t.Context(), path, nil); !errors.Is(err, errAdministrationResponse) || PublishFailure(err) != "Endpoint did not confirm publication. Check the ardents-endpoint service log for the publication stage." {
		t.Fatalf("owner failure reported incorrectly: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := requestSnapshotBytes(ctx, path, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled request: %v", err)
	}
}

func TestSnapshotClientPreservesEarlierDeadline(t *testing.T) {
	entered := make(chan struct{})
	path, _ := snapshotTestServer(t, snapshotTestOwner{snapshot: func(ctx context.Context, _ []byte) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}})
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := requestSnapshotBytes(ctx, path, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("earlier caller deadline = %v", err)
	}
	select {
	case <-entered:
	default:
		t.Fatal("request did not reach owner before caller deadline")
	}
}

func TestSnapshotReceiveCopiesLargeBodyWithoutConsumingConfirmation(t *testing.T) {
	body := bytes.Repeat([]byte{0x00, 0x80, 0xff}, (4<<20)/3+1)
	input := io.MultiReader(bytes.NewReader(body), bytes.NewReader([]byte{snapshotCommit}))
	staged, err := os.CreateTemp(t.TempDir(), "staged")
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Close()
	if err := copySnapshotBody(t.Context(), input, staged, int64(len(body))); err != nil {
		t.Fatal(err)
	}
	var confirmation [1]byte
	if _, err := io.ReadFull(input, confirmation[:]); err != nil || confirmation[0] != snapshotCommit {
		t.Fatalf("confirmation was not retained: %v, %v", confirmation, err)
	}
	if _, err := staged.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if saved, err := io.ReadAll(staged); err != nil || !bytes.Equal(saved, body) {
		t.Fatalf("staged bytes = %d, error %v; want %d exact bytes", len(saved), err, len(body))
	}
}

func TestSnapshotClientSendsNoBodyWhenStagingRefuses(t *testing.T) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("as-stage-%d.sock", time.Now().UnixNano()))
	var calls atomic.Int32
	server, err := Listen(path, testInterface{},
		func(context.Context, int64, func(context.Context, io.Writer) error) error {
			calls.Add(1)
			return errors.New("storage reservation refused")
		})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	var bodySent bool
	outcome, err := requestSnapshot(t.Context(), path, func(connection io.ReadWriter) error {
		if err := beginSnapshot(connection, 3); err != nil {
			return err
		}
		bodySent = true
		_, err := connection.Write([]byte{1, 2, 3})
		return err
	})
	if err == nil || outcome != "" || bodySent || calls.Load() != 1 {
		t.Fatalf("outcome %q, error %v, sent body %v, staging calls %d", outcome, err, bodySent, calls.Load())
	}
	if !errors.Is(err, errSnapshotRefused) || PublishFailure(err) != "Endpoint did not accept the snapshot for staging. Check the ardents-endpoint service log for the publication stage." {
		t.Fatalf("staging failure reported incorrectly: %v", err)
	}
}

// requestSnapshotBytes publishes one already imported, stable binary snapshot. The
// caller must keep its bytes unchanged until return. There is no retry or
// fallback to the bodyless Publish operation.
func requestSnapshotBytes(ctx context.Context, path string, snapshot []byte) (Outcome, error) {
	if ctx == nil {
		return "", errors.New("local Service snapshot is invalid")
	}
	return requestSnapshot(ctx, path, func(output io.ReadWriter) error {
		if err := beginSnapshot(output, int64(len(snapshot))); err != nil {
			return err
		}
		_, err := output.Write(snapshot)
		return err
	})
}
