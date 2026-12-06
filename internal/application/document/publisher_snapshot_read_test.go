package document_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/document"
	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

type snapshotReaderFunc func([]byte, int64) (int, error)

func (read snapshotReaderFunc) ReadAt(p []byte, off int64) (int, error) { return read(p, off) }

// Only the first physical read waits. Cleanup releases it even if an assertion fails.
func holdFirstSnapshotRead(read io.ReaderAt) (io.ReaderAt, <-chan struct{}, func()) {
	var started atomic.Bool
	reading, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	return snapshotReaderFunc(func(p []byte, off int64) (int, error) {
		if started.CompareAndSwap(false, true) {
			close(reading)
			<-resume
		}
		return read.ReadAt(p, off)
	}), reading, release
}

// The scripted peer starts at the same post-initialization frame boundary.
func startSnapshotExchange(t *testing.T, source io.ReaderAt, size int64, runWorker bool) (*publisherHarness, net.Conn) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	host, peer := net.Pipe()
	t.Cleanup(func() { cancel(); _ = host.Close(); _ = peer.Close() })
	if runWorker {
		exited := make(chan struct{})
		go func() {
			defer close(exited)
			_ = document.RunWorker(ctx, peer, document.PublisherWorker)
		}()
		t.Cleanup(func() { cancel(); <-exited })
		if err := document.InitializeSnapshotWorker(ctx, host, [32]byte{17}); err != nil {
			t.Fatal(err)
		}
	}
	h := &publisherHarness{incoming: make(chan endpointstream.Stream), finished: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(h.finished)
		h.err = document.ServeWorkerSnapshot(ctx, host, h.incoming, source, size)
	}()
	t.Cleanup(func() { cancel(); <-h.finished })
	return h, peer
}

func TestPublisherSnapshotBlockedReadAllowsIndependentTransfer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		body := []byte{0, 0xff, 'A', 'B'}
		source, reading, resume := holdFirstSnapshotRead(bytes.NewReader(body))
		h, _ := startSnapshotExchange(t, source, int64(len(body)), true)
		defer resume()
		a, b := newPublisherFixture(nil, nil), newPublisherFixture(nil, nil)
		h.admit(t, a)
		<-reading
		attempt, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		select {
		case h.incoming <- b:
		case <-attempt.Done():
			t.Fatal("second handoff timed out while the first read was held")
		}
		select {
		case <-b.closed:
			b.assertResponse(t, body)
		case <-attempt.Done():
			t.Fatal("second response timed out while the first read was held")
		}
		resume()
		h.drain(t)
		a.assertResponse(t, body)
	})
}

func expectSnapshotFrame(t *testing.T, peer net.Conn, kind byte, id uint32, body []byte) {
	t.Helper()
	got := readWorkerWire(t, peer)
	if got.kind != kind || got.id != id || !bytes.Equal(got.body, body) {
		t.Fatalf("frame = (%d, %d, %x), want (%d, %d, %x)", got.kind, got.id, got.body, kind, id, body)
	}
}

func requestSnapshot(t *testing.T, h *publisherHarness, peer net.Conn, id uint32) *publisherFixture {
	t.Helper()
	stream := newPublisherFixture(nil, nil)
	h.admit(t, stream)
	expectSnapshotFrame(t, peer, 1, id, nil)
	expectSnapshotFrame(t, peer, 4, id, nil)
	writeWorkerWire(t, peer, 7, id, nil)
	return stream
}

func TestPublisherSnapshotCancelledServiceEndsPendingRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source, reading, resume := holdFirstSnapshotRead(bytes.NewReader([]byte("A")))
		h, peer := startSnapshotExchange(t, source, 1, false)
		defer resume()
		stream := requestSnapshot(t, h, peer, 1)
		<-reading
		stream.finish(endpointstream.IndeterminateFailure)
		<-stream.closed
		resume()
		expectSnapshotFrame(t, peer, 8, 1, nil)
		writeWorkerWire(t, peer, 4, 1, nil)
		expectSnapshotFrame(t, peer, 5, 1, []byte{1})
		h.drain(t)
		stream.assertResponse(t, nil)
	})
}

func TestPublisherSnapshotEarlyWorkerCloseRetainsReadSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan chan struct{}, 65)
		releaseAll := make(chan struct{})
		source := snapshotReaderFunc(func(p []byte, _ int64) (int, error) {
			resume := make(chan struct{})
			entered <- resume
			select {
			case <-resume:
			case <-releaseAll:
			}
			return copy(p, "A"), nil
		})
		h, peer := startSnapshotExchange(t, source, 1, false)
		releaseRemaining := sync.OnceFunc(func() { close(releaseAll) })
		defer releaseRemaining()
		var first *publisherFixture
		var releaseFirst chan struct{}
		for i := range 64 {
			stream := requestSnapshot(t, h, peer, uint32(2*i+1))
			resume := <-entered
			if i == 0 {
				first, releaseFirst = stream, resume
			}
		}
		writeWorkerWire(t, peer, 5, 1, []byte{1})
		expectSnapshotFrame(t, peer, 5, 1, []byte{1})
		<-first.closed
		next := newPublisherFixture(nil, nil)
		h.admit(t, next)
		if err := peer.SetReadDeadline(time.Now().Add(time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		var b [1]byte
		if n, err := peer.Read(b[:]); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("worker received output before original read returned: %d, %v", n, err)
		}
		if err := peer.SetReadDeadline(time.Time{}); err != nil {
			t.Fatal(err)
		}
		close(releaseFirst)
		expectSnapshotFrame(t, peer, 1, 129, nil)
		expectSnapshotFrame(t, peer, 4, 129, nil)
		h.cancel()
		releaseRemaining()
		<-h.finished
		if !errors.Is(h.err, context.Canceled) {
			t.Fatal(h.err)
		}
		first.assertResponse(t, nil)
	})
}

func TestPublisherSnapshotCancellationInterruptsAndJoinsRead(t *testing.T) {
	for _, failRead := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "physical failure"}[failRead], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				read := snapshotReaderFunc(func(p []byte, _ int64) (int, error) {
					if failRead {
						return 0, io.ErrClosedPipe
					}
					return copy(p, "A"), nil
				})
				source, reading, resume := holdFirstSnapshotRead(read)
				h, peer := startSnapshotExchange(t, source, 1, false)
				defer resume()
				stream := requestSnapshot(t, h, peer, 1)
				<-reading
				h.cancel()
				<-stream.closed
				var b [1]byte
				if n, err := peer.Read(b[:]); n != 0 || err != io.EOF {
					t.Fatalf("worker attachment after cancellation = %d, %v", n, err)
				}
				synctest.Wait()
				select {
				case <-h.finished:
					t.Fatal("Publisher returned before physical read finished")
				default:
				}
				resume()
				<-h.finished
				if !errors.Is(h.err, context.Canceled) || strings.Contains(h.err.Error(), "retained Publisher snapshot read failed") != failRead {
					t.Fatalf("Publisher result = %v", h.err)
				}
				stream.assertResponse(t, nil)
			})
		})
	}
}

func TestPublisherSnapshotReadOutcomes(t *testing.T) {
	for _, test := range []struct {
		name    string
		n       int
		err     error
		success bool
	}{
		{"full", 2, nil, true},
		{"full with EOF", 2, io.EOF, true},
		{"short", 1, nil, false},
		{"short with EOF", 1, io.EOF, false},
		{"full with failure", 2, io.ErrClosedPipe, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source := snapshotReaderFunc(func(p []byte, _ int64) (int, error) {
					copy(p, "AB")
					return test.n, test.err
				})
				h, _ := startSnapshotExchange(t, source, 2, true)
				stream := newPublisherFixture(nil, nil)
				h.admit(t, stream)
				close(h.incoming)
				<-h.finished
				if test.success {
					if h.err != nil {
						t.Fatal(h.err)
					}
					stream.assertResponse(t, []byte("AB"))
				} else {
					if h.err == nil || h.err.Error() != "retained Publisher snapshot read failed" {
						t.Fatalf("Publisher result = %v", h.err)
					}
					stream.assertResponse(t, nil)
				}
			})
		})
	}
}

func TestPublisherSnapshotClosedWorkerRetainsPhysicalFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source, reading, resume := holdFirstSnapshotRead(snapshotReaderFunc(func([]byte, int64) (int, error) {
			return 0, io.ErrClosedPipe
		}))
		h, peer := startSnapshotExchange(t, source, 1, false)
		defer resume()
		stream := requestSnapshot(t, h, peer, 1)
		<-reading
		writeWorkerWire(t, peer, 5, 1, []byte{1})
		expectSnapshotFrame(t, peer, 5, 1, []byte{1})
		<-stream.closed
		close(h.incoming)
		resume()
		<-h.finished
		if h.err == nil || h.err.Error() != "retained Publisher snapshot read failed" {
			t.Fatalf("Publisher lost its late source failure: %v", h.err)
		}
		stream.assertResponse(t, nil)
	})
}
