package filetransfer_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
)

type publisherHarness struct {
	incoming chan endpointstream.Stream
	finished chan struct{}
	err      error
	cancel   context.CancelFunc
}

func startPublisherHarness(t *testing.T, body []byte, decorate func(net.Conn) io.ReadWriteCloser) *publisherHarness {
	t.Helper()
	return startPublisherHarnessWithWorker(t, body, decorate, nil)
}

func startPublisherHarnessWithWorker(t *testing.T, body []byte, decorate, decorateWorker func(net.Conn) io.ReadWriteCloser) *publisherHarness {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	endpoint, worker := net.Pipe()
	var workerAttachment io.ReadWriteCloser = worker
	if decorateWorker != nil {
		workerAttachment = decorateWorker(worker)
	}
	workerFinished := make(chan struct{})
	go func() {
		defer close(workerFinished)
		_ = filetransfer.RunWorker(ctx, workerAttachment, filetransfer.PublisherWorker)
	}()
	t.Cleanup(func() { cancel(); _ = endpoint.Close(); _ = worker.Close(); <-workerFinished })
	if err := filetransfer.InitializeWorker(ctx, endpoint, filetransfer.PublisherWorker, [32]byte{1}, body); err != nil {
		t.Fatal(err)
	}
	var attachment io.ReadWriteCloser = endpoint
	if decorate != nil {
		attachment = decorate(endpoint)
	}
	harness := &publisherHarness{incoming: make(chan endpointstream.Stream), finished: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(harness.finished)
		result := filetransfer.ServeWorkerConnections(ctx, attachment, harness.incoming)
		harness.err = errors.Join(result.Exchange, result.ServiceCleanup)
	}()
	t.Cleanup(func() { cancel(); <-harness.finished })
	return harness
}

func (harness *publisherHarness) admit(t *testing.T, stream endpointstream.Stream) {
	t.Helper()
	select {
	case harness.incoming <- stream:
	case <-harness.finished:
		t.Fatalf("Publisher stopped before admission: %v", harness.err)
	case <-time.After(5 * time.Second):
		t.Fatal("Publisher admission stalled")
	}
}

func (harness *publisherHarness) drain(t *testing.T) {
	t.Helper()
	close(harness.incoming)
	select {
	case <-harness.finished:
		if harness.err != nil {
			t.Fatal(harness.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Publisher did not drain admitted streams")
	}
}

type publisherFixture struct {
	input     *bytes.Reader
	gate      <-chan struct{}
	started   chan struct{}
	startOnce sync.Once
	closed    chan struct{}
	closeOnce sync.Once
	terminal  chan endpointstream.Outcome
	doneOnce  sync.Once
	mu        sync.Mutex
	response  bytes.Buffer
	closeErr  error
}

func newPublisherFixture(request []byte, gate <-chan struct{}) *publisherFixture {
	return &publisherFixture{input: bytes.NewReader(request), gate: gate, started: make(chan struct{}),
		closed: make(chan struct{}), terminal: make(chan endpointstream.Outcome, 1)}
}

func (stream *publisherFixture) Read(body []byte) (int, error) { return stream.input.Read(body) }
func (stream *publisherFixture) Write(body []byte) (int, error) {
	stream.startOnce.Do(func() { close(stream.started) })
	if stream.gate != nil {
		select {
		case <-stream.gate:
		case <-stream.closed:
			return 0, io.ErrClosedPipe
		}
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	select {
	case <-stream.closed:
		return 0, io.ErrClosedPipe
	default:
		return stream.response.Write(body)
	}
}
func (stream *publisherFixture) CloseInput() error {
	stream.finish(endpointstream.CleanClose)
	return nil
}
func (stream *publisherFixture) finish(class endpointstream.OutcomeClass) {
	stream.doneOnce.Do(func() { stream.terminal <- endpointstream.Outcome{Class: class}; close(stream.terminal) })
}
func (stream *publisherFixture) Done() <-chan endpointstream.Outcome { return stream.terminal }
func (stream *publisherFixture) Close() error {
	stream.closeOnce.Do(func() { close(stream.closed); stream.finish(endpointstream.LocalCancellation) })
	return stream.closeErr
}
func (stream *publisherFixture) assertResponse(t *testing.T, body []byte) {
	t.Helper()
	stream.mu.Lock()
	defer stream.mu.Unlock()
	response := stream.response.Bytes()
	if !bytes.Equal(response, body) {
		t.Fatalf("Publisher response is not the exact snapshot (%d bytes)", len(response))
	}
	select {
	case <-stream.closed:
	default:
		t.Fatal("Publisher returned without closing the Service")
	}
}

func publisherRequest() []byte {
	return nil
}

func TestPublisherWorkerConnectionsShareSnapshotAndIsolateMalformedRequest(t *testing.T) {
	for _, size := range []int{0, 64 << 10, filetransfer.MaximumBytes} {
		t.Run(strconv.Itoa(size)+" bytes", func(t *testing.T) {
			body := bytes.Repeat([]byte{0xff}, size)
			harness := startPublisherHarness(t, body, nil)
			valid := newPublisherFixture(publisherRequest(), nil)
			malformed := newPublisherFixture(append(publisherRequest(), 1), nil)
			another := newPublisherFixture(publisherRequest(), nil)
			harness.admit(t, valid)
			harness.admit(t, malformed)
			harness.admit(t, another)
			harness.drain(t)
			valid.assertResponse(t, body)
			another.assertResponse(t, body)
			if malformed.response.Len() != 0 {
				t.Fatal("malformed request received snapshot bytes")
			}
		})
	}
}

func TestPublisherWorkerSlowServiceDoesNotBlockOtherStreams(t *testing.T) {
	body := bytes.Repeat([]byte("z"), 160<<10)
	harness := startPublisherHarness(t, body, nil)
	gate := make(chan struct{})
	slow := newPublisherFixture(publisherRequest(), gate)
	fast := newPublisherFixture(publisherRequest(), nil)
	harness.admit(t, slow)
	harness.admit(t, fast)
	select {
	case <-fast.closed:
		fast.assertResponse(t, body)
	case <-time.After(5 * time.Second):
		t.Fatal("one backpressured Service blocked another")
	}
	close(gate)
	harness.drain(t)
	slow.assertResponse(t, body)
}

func TestPublisherWorkerCancellationJoinsBlockedWrites(t *testing.T) {
	harness := startPublisherHarness(t, bytes.Repeat([]byte("a"), 160<<10), nil)
	stream := newPublisherFixture(publisherRequest(), make(chan struct{}))
	harness.admit(t, stream)
	select {
	case <-stream.started:
	case <-time.After(5 * time.Second):
		t.Fatal("Service writer did not start")
	}
	harness.cancel()
	select {
	case <-harness.finished:
		if !errors.Is(harness.err, context.Canceled) {
			t.Fatalf("cancel outcome = %v", harness.err)
		}
		select {
		case <-stream.closed:
		default:
			t.Fatal("cancel returned before Service Close")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Publisher cancellation did not join its blocked writes")
	}
}
