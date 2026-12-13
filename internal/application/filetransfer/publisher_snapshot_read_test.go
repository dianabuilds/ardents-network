package filetransfer_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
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
			_ = filetransfer.RunWorker(ctx, peer, filetransfer.PublisherWorker)
		}()
		t.Cleanup(func() { cancel(); <-exited })
		if err := filetransfer.InitializeSnapshotWorker(ctx, host, [32]byte{17}); err != nil {
			t.Fatal(err)
		}
	}
	h := &publisherHarness{incoming: make(chan endpointstream.Stream), finished: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(h.finished)
		result := filetransfer.ServeWorkerSnapshot(ctx, host, h.incoming, source, size)
		h.err = errors.Join(result.Exchange, result.ServiceCleanup)
	}()
	t.Cleanup(func() { cancel(); <-h.finished })
	return h, peer
}

func TestPublisherSnapshotBlockedReadAllowsIndependentTransfer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const frameSize = 16 << 10
		body := bytes.Repeat([]byte{0x80, 0xff, 0x4d, 0x01}, frameSize/4)
		body = append(body, 0x00, 0x81, 0xfe)
		type readCall struct {
			storage  *byte
			length   int
			capacity int
			offset   int64
			cleared  bool
		}
		calls := make(chan readCall, 8)
		held, reading, resume := holdFirstSnapshotRead(bytes.NewReader(body))
		source := snapshotReaderFunc(func(p []byte, offset int64) (int, error) {
			calls <- readCall{&p[0], len(p), cap(p), offset, bytes.Count(p, []byte{0}) == len(p)}
			return held.ReadAt(p, offset)
		})
		h, _ := startSnapshotExchange(t, source, int64(len(body)), true)
		defer resume()
		a, b := newPublisherFixture(nil, nil), newPublisherFixture(nil, nil)
		h.admit(t, a)
		<-reading
		firstA := <-calls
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
		if got := len(calls); got != 2 {
			t.Fatalf("neighbor performed %d reads, want 2", got)
		}
		firstB, tailB := <-calls, <-calls
		resume()
		h.drain(t)
		a.assertResponse(t, body)
		if got := len(calls); got != 1 {
			t.Fatalf("original stream performed %d reads after its first, want 1", got)
		}
		tailA := <-calls
		if firstA.storage == firstB.storage {
			t.Fatal("neighboring snapshot streams share storage")
		}
		for _, pair := range [][2]readCall{{firstA, tailA}, {firstB, tailB}} {
			first, tail := pair[0], pair[1]
			if first.storage != tail.storage {
				t.Fatal("snapshot stream allocated new storage for its tail")
			}
			if first.offset != 0 || first.length != frameSize || first.capacity != frameSize ||
				tail.offset != frameSize || tail.length != 3 || tail.capacity != 3 || !tail.cleared {
				t.Fatalf("snapshot reads = %+v, %+v", first, tail)
			}
		}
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

func TestPublisherSnapshotMismatchedEchoClosesExchange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		body := []byte{0xff, 0x00}
		h, peer := startSnapshotExchange(t, bytes.NewReader(body), int64(len(body)), false)
		stream := requestSnapshot(t, h, peer, 1)
		expectSnapshotFrame(t, peer, 8, 1, body)
		writeWorkerWire(t, peer, 2, 1, []byte{0xff, 0x01})
		<-h.finished
		if h.err == nil || h.err.Error() != "publisher worker output differs from the selected source block" {
			t.Fatalf("Publisher result = %v", h.err)
		}
		stream.assertResponse(t, nil)
	})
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
				held := make(chan []byte, 1)
				release := make(chan struct{})
				resume := sync.OnceFunc(func() { close(release) })
				source := snapshotReaderFunc(func(p []byte, _ int64) (int, error) {
					p[0] = 'A'
					held <- p
					<-release
					if failRead {
						return 0, io.ErrClosedPipe
					}
					return 1, nil
				})
				h, peer := startSnapshotExchange(t, source, 1, false)
				defer resume()
				stream := requestSnapshot(t, h, peer, 1)
				borrowed := <-held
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
				if borrowed[0] != 'A' {
					t.Fatal("cancellation cleared the buffer while ReadAt still held it")
				}
				resume()
				<-h.finished
				if !errors.Is(h.err, context.Canceled) || errors.Is(h.err, io.ErrClosedPipe) != failRead {
					t.Fatalf("Publisher result = %v", h.err)
				}
				if borrowed[0] != 0 {
					t.Fatal("Publisher returned without clearing the joined read buffer")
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
		wantErr error
	}{
		{"full", 2, nil, nil},
		{"full with EOF", 2, io.EOF, nil},
		{"short without error", 1, nil, io.ErrUnexpectedEOF},
		{"short with EOF", 1, io.EOF, io.EOF},
		{"full with failure", 2, io.ErrClosedPipe, io.ErrClosedPipe},
		{"disk failure", 0, syscall.EIO, syscall.EIO},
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
				if test.wantErr == nil {
					if h.err != nil {
						t.Fatal(h.err)
					}
					stream.assertResponse(t, []byte("AB"))
				} else {
					if !errors.Is(h.err, test.wantErr) {
						t.Errorf("Publisher result = %v, want cause %v", h.err, test.wantErr)
					}
					stream.assertResponse(t, nil)
				}
			})
		})
	}
}

func TestPublisherSnapshotFileReadCauses(t *testing.T) {
	for _, test := range []struct {
		name       string
		contents   []byte
		closeEarly bool
		wantErr    error
	}{
		{name: "complete", contents: []byte{0x80, 0x00}},
		{name: "truncated", contents: []byte{0x80}, wantErr: io.EOF},
		{name: "closed", contents: []byte{0x80, 0x00}, closeEarly: true, wantErr: os.ErrClosed},
	} {
		t.Run(test.name, func(t *testing.T) {
			file, err := os.CreateTemp(t.TempDir(), "snapshot")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close() })
			if _, err := file.Write(test.contents); err != nil {
				t.Fatal(err)
			}
			if test.closeEarly {
				if err := file.Close(); err != nil {
					t.Fatal(err)
				}
			}
			const snapshotSize = 2
			source := io.NewSectionReader(file, 0, snapshotSize)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			h, _ := startSnapshotExchange(t, source, snapshotSize, true)
			stream := newPublisherFixture(nil, nil)
			h.admit(t, stream)
			close(h.incoming)
			select {
			case <-h.finished:
			case <-ctx.Done():
				t.Fatal("Publisher did not join the Service")
			}
			if !errors.Is(h.err, test.wantErr) {
				t.Errorf("Publisher result = %v, want cause %v", h.err, test.wantErr)
			}
			if test.wantErr == nil {
				stream.assertResponse(t, test.contents)
			} else {
				stream.assertResponse(t, nil)
			}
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
		if !errors.Is(h.err, io.ErrClosedPipe) {
			t.Fatalf("Publisher lost its late source failure: %v", h.err)
		}
		stream.assertResponse(t, nil)
	})
}

func TestPublisherSnapshotProgressAcrossCreditWindows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Distinct blocks and a short tail expose reordering and lost final writes.
		var body []byte
		for block := range 17 {
			body = append(body, bytes.Repeat([]byte{byte(block)}, 16<<10)...)
		}
		body = append(body, 0xff)
		h, _ := startSnapshotExchange(t, bytes.NewReader(body), int64(len(body)), true)
		gate := make(chan struct{})
		slow := newPublisherFixture(nil, gate)
		h.admit(t, slow)
		<-slow.started
		first, second := newPublisherFixture(nil, nil), newPublisherFixture(nil, nil)
		h.admit(t, first)
		h.admit(t, second)
		synctest.Wait()
		// Both neighbors require repeated credit returns while the first
		// Service still borrows its queue prefix.
		first.assertResponse(t, body)
		second.assertResponse(t, body)
		close(gate)
		h.drain(t)
		slow.assertResponse(t, body)
	})
}

func TestSnapshotWorkerFullOutputQueue(t *testing.T) {
	for _, stop := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			host, peer := net.Pipe()
			defer host.Close()
			done := make(chan error, 1)
			go func() { done <- filetransfer.RunWorker(ctx, peer, filetransfer.PublisherWorker) }()
			if err := filetransfer.InitializeSnapshotWorker(ctx, host, [32]byte{1}); err != nil {
				t.Fatal(err)
			}
			// Obtain requests first. With no reads below, even DATA alone exceeds
			// the writer and 64 queued frames. Further replies stay on their streams.
			const streams = 67
			for i := range streams {
				id := uint32(2*i + 1)
				writeWorkerWire(t, host, 1, id, nil)
				writeWorkerWire(t, host, 4, id, nil)
				expectSnapshotFrame(t, host, 7, id, nil)
			}
			block := func(i int) []byte { return bytes.Repeat([]byte{byte(i + 1)}, (16<<10)-i) }
			for i := range streams {
				writeWorkerWire(t, host, 8, uint32(2*i+1), block(i))
			}
			synctest.Wait()
			if !stop {
				seen := make(map[uint32]bool)
				for len(seen) < streams {
					frame := readWorkerWire(t, host)
					if frame.kind == 7 {
						continue
					}
					if frame.kind != 2 || frame.id%2 != 1 || frame.id > 2*streams-1 || seen[frame.id] || !bytes.Equal(frame.body, block(int(frame.id/2))) {
						t.Fatalf("invalid queued echo for %d", frame.id)
					}
					seen[frame.id] = true
				}
			}
			cancel()
			if err := <-done; err == nil {
				t.Fatal("cancelled worker reported success")
			}
		})
	}
}

func TestSnapshotShortTailBehindBlockedWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		body := append(bytes.Repeat([]byte{0x23}, 48<<10), 0x01, 0x02, 0x03)
		h, _ := startSnapshotExchange(t, bytes.NewReader(body), int64(len(body)), true)
		gate := make(chan struct{})
		slow := &snapshotPublisherFixture{publisherFixture: newPublisherFixture(nil, gate)}
		h.admit(t, slow)
		<-slow.started
		synctest.Wait()
		neighbor := newPublisherFixture(nil, nil)
		h.admit(t, neighbor)
		<-neighbor.closed
		neighbor.assertResponse(t, body)
		close(gate)
		h.drain(t)
		slow.assertResponse(t, body)
		if len(slow.writes) != 2 || slow.writes[0] != 48<<10 || slow.writes[1] != 3 {
			t.Fatalf("write sizes %v", slow.writes)
		}
	})
}
