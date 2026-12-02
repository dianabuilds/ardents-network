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
	"sync/atomic"
	"testing"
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
}
func TestSnapshotRefusalWaitsForStagingCleanup(t *testing.T) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("as-%d.sock", time.Now().UnixNano()))
	rejected := make(chan error, 1)
	release := make(chan struct{})
	server, err := Listen(path, testInterface{}, func(ctx context.Context, _ int64, receive func(context.Context, io.Writer) error) error {
		err := receive(ctx, io.Discard)
		rejected <- err
		select {
		case <-release:
		case <-ctx.Done():
		}
		return err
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
	select {
	case err := <-rejected:
		if err == nil {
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
}

func TestSnapshotAdministrationDiscardsCompleteBodyAfterClientVerificationFails(t *testing.T) {
	var calls atomic.Int32
	path, server := snapshotTestServer(t, snapshotTestOwner{
		snapshot: func(context.Context, []byte) error {
			calls.Add(1)
			return nil
		},
	})
	unstable := errors.New("source changed during verification")
	body := []byte{0x00, 0x80, 0xff}
	outcome, err := requestSnapshot(t.Context(), path, func(output io.ReadWriter) error {
		if err := beginSnapshot(output, int64(len(body))); err != nil {
			return err
		}
		if _, err := output.Write(body); err != nil {
			return err
		}
		return unstable
	})
	if outcome != "" || !errors.Is(err, unstable) {
		t.Fatalf("publication = %q, %v; want verification failure", outcome, err)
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
