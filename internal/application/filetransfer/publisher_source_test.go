package filetransfer_test

import (
	"bytes"
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
)

type observedSnapshotSource struct {
	*bytes.Reader
	mu          sync.Mutex
	maximumRead int
	starts      int
}

func (source *observedSnapshotSource) ReadAt(body []byte, offset int64) (int, error) {
	source.mu.Lock()
	source.maximumRead = max(source.maximumRead, len(body))
	if offset == 0 {
		source.starts++
	}
	source.mu.Unlock()
	return source.Reader.ReadAt(body, offset)
}

type snapshotPublisherFixture struct {
	*publisherFixture
	writes        []int
	afterWrite    func([]byte)
	preferredSize int
}

func (stream *snapshotPublisherFixture) PreferredWriteSize() int { return stream.preferredSize }

func (stream *snapshotPublisherFixture) Write(body []byte) (int, error) {
	stream.writes = append(stream.writes, len(body))
	n, err := stream.publisherFixture.Write(body)
	if stream.afterWrite != nil {
		stream.afterWrite(body)
	}
	return n, err
}

func TestPublisherSnapshotSourceStreamsIndependentBoundedReads(t *testing.T) {
	for _, size := range []int{0, 16<<10 + 1, 160<<10 + 1, filetransfer.MaximumBytes + 17} {
		body := bytes.Repeat([]byte{0x80, 0xff, 0x00, 0x4d}, (size+3)/4)[:size]
		source := &observedSnapshotSource{Reader: bytes.NewReader(body)}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		endpoint, worker := net.Pipe()
		workerDone := make(chan error, 1)
		go func() { workerDone <- filetransfer.RunWorker(ctx, worker, filetransfer.PublisherWorker) }()
		harness := &publisherHarness{incoming: make(chan endpointstream.Stream), finished: make(chan struct{}), cancel: cancel}
		var serving bool
		t.Cleanup(func() {
			cancel()
			_ = endpoint.Close()
			_ = worker.Close()
			if serving {
				<-harness.finished
			}
			<-workerDone
		})
		if err := filetransfer.InitializeSnapshotWorker(ctx, endpoint, [32]byte{17}); err != nil {
			t.Fatal(err)
		}
		if source.starts != 0 {
			t.Fatal("worker initialization read snapshot contents")
		}
		serving = true
		go func() {
			defer close(harness.finished)
			result := filetransfer.ServeWorkerSnapshot(ctx, endpoint, harness.incoming, source, int64(size))
			harness.err = errors.Join(result.Exchange, result.ServiceCleanup)
		}()
		first := &snapshotPublisherFixture{publisherFixture: newPublisherFixture(nil, nil)}
		second := &snapshotPublisherFixture{publisherFixture: newPublisherFixture(nil, nil), preferredSize: 48799}
		invalid := newPublisherFixture([]byte{0x01}, nil)
		harness.admit(t, first)
		harness.admit(t, invalid)
		harness.admit(t, second)
		starts := 2
		borrowUnchanged := true
		if size > 64<<10 {
			interrupted := &snapshotPublisherFixture{
				publisherFixture: newPublisherFixture(nil, make(chan struct{})),
				afterWrite: func(block []byte) {
					borrowUnchanged = bytes.Equal(block, body[:len(block)])
				},
			}
			harness.admit(t, interrupted)
			select {
			case <-interrupted.started:
			case <-ctx.Done():
				t.Fatal("interrupted Publisher snapshot did not start a Service write")
			}
			interrupted.finish(endpointstream.IndeterminateFailure)
			starts++
		}
		harness.drain(t)
		first.assertResponse(t, body)
		second.assertResponse(t, body)
		invalid.assertResponse(t, nil)
		for _, stream := range []*snapshotPublisherFixture{first, second} {
			limit := 48 << 10
			if stream.preferredSize > 0 {
				limit = stream.preferredSize
			}
			remaining := size
			for _, count := range stream.writes {
				if want := min(limit, remaining); count != want {
					t.Fatalf("Service write = %d bytes, want %d with %d remaining", count, want, remaining)
				}
				remaining -= count
			}
			if remaining != 0 {
				t.Fatalf("Service writes omitted %d bytes", remaining)
			}
		}
		if !borrowUnchanged {
			t.Fatal("cancellation changed bytes still borrowed by the Service writer")
		}
		if size > 0 && (source.maximumRead != 16<<10 || source.starts != starts) {
			t.Fatalf("source reads = largest %d, %d initial positions", source.maximumRead, source.starts)
		}
	}
}
