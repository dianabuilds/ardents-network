package filetransfer_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

type publisherFrameObservation struct {
	net.Conn
	mu        sync.Mutex
	header    [9]byte
	headerN   int
	remaining int
	total     int
	active    int
	maximum   int
	lastID    uint32
	invalidID bool
}

func (observer *publisherFrameObservation) Write(body []byte) (int, error) {
	n, err := observer.Conn.Write(body)
	observer.mu.Lock()
	defer observer.mu.Unlock()
	pending := body[:n]
	for len(pending) > 0 {
		if observer.remaining > 0 {
			consumed := min(len(pending), observer.remaining)
			observer.remaining -= consumed
			pending = pending[consumed:]
			continue
		}
		consumed := copy(observer.header[observer.headerN:], pending)
		observer.headerN += consumed
		pending = pending[consumed:]
		if observer.headerN != len(observer.header) {
			continue
		}
		observer.headerN = 0
		observer.remaining = int(binary.BigEndian.Uint32(observer.header[5:]))
		switch observer.header[0] {
		case 1:
			id := binary.BigEndian.Uint32(observer.header[1:5])
			observer.invalidID = observer.invalidID || id%2 != 1 || id <= observer.lastID
			observer.lastID = id
			observer.total++
			observer.active++
			observer.maximum = max(observer.maximum, observer.active)
		case 5:
			observer.active--
		}
	}
	return n, err
}

func TestPublisherWorkerBoundsOpenAndActiveConnections(t *testing.T) {
	var observer *publisherFrameObservation
	body := bytes.Repeat([]byte("p"), (64<<10)+1)
	harness := startPublisherHarness(t, body, func(conn net.Conn) io.ReadWriteCloser {
		observer = &publisherFrameObservation{Conn: conn}
		return observer
	})
	gate := make(chan struct{})
	streams := make([]*publisherFixture, 257)
	for index := range streams {
		streams[index] = newPublisherFixture(publisherRequest(), gate)
		if index < 256 {
			harness.admit(t, streams[index])
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		observer.mu.Lock()
		active := observer.active
		observer.mu.Unlock()
		if active == 64 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Publisher did not make progress to 64 active streams: %d", active)
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case harness.incoming <- streams[256]:
		t.Fatal("Publisher admitted a 257th open Connection")
	case <-harness.finished:
		t.Fatalf("Publisher failed at its supported boundary: %v", harness.err)
	case <-time.After(100 * time.Millisecond):
	}
	close(gate)
	harness.admit(t, streams[256])
	harness.drain(t)
	for _, stream := range streams {
		stream.assertResponse(t, body)
	}
	observer.mu.Lock()
	defer observer.mu.Unlock()
	if observer.maximum != 64 || observer.active != 0 || observer.total != 257 || observer.lastID != 513 || observer.invalidID {
		t.Fatalf("Publisher stream accounting: max=%d active=%d total=%d last=%d invalid=%v", observer.maximum, observer.active, observer.total, observer.lastID, observer.invalidID)
	}
}

type pendingPublisherRequest struct {
	*publisherFixture
	eof chan struct{}
}

func (s *pendingPublisherRequest) Read(p []byte) (int, error) {
	select {
	case <-s.eof:
		return s.publisherFixture.Read(p)
	case <-s.closed:
		return 0, io.ErrClosedPipe
	}
}

func TestPublisherWorkerOpensReadyRequestOnRelease(t *testing.T) {
	for _, test := range []struct {
		name           string
		releasingFirst bool
		secondWaiter   bool
	}{
		{name: "waiting first"},
		{name: "releasing first", releasingFirst: true},
		{name: "waiting on both sides", secondWaiter: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var observer *publisherFrameObservation
				body := []byte("snapshot")
				h := startPublisherHarness(t, body, func(conn net.Conn) io.ReadWriteCloser {
					observer = &publisherFrameObservation{Conn: conn}
					return observer
				})
				gate := make(chan struct{})
				waiting := &pendingPublisherRequest{newPublisherFixture(nil, gate), make(chan struct{})}
				releasing := &retainedPublisherFixture{publisherFixture: newPublisherFixture(nil, nil),
					joined: make(chan struct{}), waiting: make(chan struct{})}
				var first, last endpointstream.Stream = waiting, releasing
				if test.releasingFirst {
					first, last = last, first
				}
				h.admit(t, first)
				neighbors := make([]*publisherFixture, 63)
				for i := range neighbors {
					neighbors[i] = newPublisherFixture(nil, gate)
					h.admit(t, neighbors[i])
				}
				h.admit(t, last)
				synctest.Wait()
				select {
				case <-releasing.waiting:
				default:
					t.Fatal("Service did not reach its join barrier")
				}
				if observer.total != 64 {
					t.Fatalf("OPEN count before request EOF = %d, want 64", observer.total)
				}
				close(waiting.eof)
				synctest.Wait()
				if test.secondWaiter {
					// A later request must not bypass the first one on release.
					next := newPublisherFixture(nil, gate)
					h.admit(t, next)
					neighbors = append(neighbors, next)
					synctest.Wait()
				}
				if observer.total != 64 {
					t.Fatal("issued OPEN before Service cleanup joined")
				}
				close(releasing.joined)
				synctest.Wait()
				releasing.assertResponse(t, body)
				if observer.total != 65 || observer.lastID != 129 || observer.invalidID {
					t.Fatalf("after joined close got %d OPENs, last ID %d, want 65 OPENs through ID 129", observer.total, observer.lastID)
				}
				select {
				case <-waiting.started:
				default:
					t.Fatal("the first ready request did not get the released slot")
				}
				close(gate)
				h.drain(t)
				waiting.assertResponse(t, body)
				for _, neighbor := range neighbors {
					neighbor.assertResponse(t, body)
				}
			})
		})
	}
}

func TestPublisherSnapshotOpensReadyRequestAfterCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		body := []byte("snapshot")
		reads := &observedSnapshotSource{Reader: bytes.NewReader(body)}
		source, reading, resume := holdFirstSnapshotRead(reads)
		h, _ := startSnapshotExchange(t, source, int64(len(body)), true)
		defer resume()
		cancelled := newPublisherFixture(nil, nil)
		h.admit(t, cancelled)
		<-reading
		gate := make(chan struct{})
		for range 63 {
			h.admit(t, newPublisherFixture(nil, gate))
		}
		synctest.Wait()
		waiting := newPublisherFixture(nil, nil)
		h.admit(t, waiting)
		synctest.Wait()
		cancelled.finish(endpointstream.IndeterminateFailure)
		synctest.Wait()
		cancelled.assertResponse(t, nil)
		if reads.starts != 63 {
			t.Fatalf("neighbor reads while ReadAt held = %d, want 63", reads.starts)
		}
		resume()
		synctest.Wait()
		if reads.starts != 65 {
			t.Fatalf("reads after ReadAt and worker completion = %d, want 65", reads.starts)
		}
		waiting.assertResponse(t, body)
		close(gate)
		h.drain(t)
	})
}

func TestPublisherWorkerDrainsCancelledStreamWithoutLosingSnapshot(t *testing.T) {
	body := bytes.Repeat([]byte("a"), 160<<10)
	harness := startPublisherHarness(t, body, nil)
	failed := newPublisherFixture(publisherRequest(), make(chan struct{}))
	harness.admit(t, failed)
	select {
	case <-failed.started:
	case <-time.After(5 * time.Second):
		t.Fatal("failed stream did not start")
	}
	failed.finish(endpointstream.IndeterminateFailure)
	valid := newPublisherFixture(publisherRequest(), nil)
	harness.admit(t, valid)
	harness.drain(t)
	valid.assertResponse(t, body)
}

func TestPublisherWorkerPreservesServiceCleanupFailure(t *testing.T) {
	harness := startPublisherHarness(t, []byte("snapshot"), nil)
	stream := newPublisherFixture(publisherRequest(), nil)
	cleanupErr := errors.New("fixture cleanup did not join")
	stream.closeErr = cleanupErr
	harness.admit(t, stream)
	close(harness.incoming)
	select {
	case <-harness.finished:
		if !errors.Is(harness.err, cleanupErr) {
			t.Fatalf("cleanup error lost: %v", harness.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cleanup failure did not finish the Publisher job")
	}
}
