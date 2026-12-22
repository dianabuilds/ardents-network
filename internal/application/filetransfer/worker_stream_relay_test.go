package filetransfer

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestByteStreamWorkerRelaysBothDirectionsAndHalfClose(t *testing.T) {
	var input, output bytes.Buffer
	credit := binary.BigEndian.AppendUint32(nil, 2)
	frames := []workerFrame{
		{kind: 1, id: 1}, {kind: 1, id: 3},
		{kind: 2, id: 1, body: []byte{0, 255}}, {kind: 3, id: 3, body: credit},
		{kind: 4, id: 1}, {kind: 2, id: 3, body: []byte{129, 0}},
		{kind: 4, id: 3}, {kind: 5, id: 1, body: []byte{0}},
	}
	var firstDataEnd int
	for i, frame := range frames {
		if err := writeWorkerFrame(&input, frame); err != nil {
			t.Fatal(err)
		}
		if i == 2 {
			firstDataEnd = input.Len()
		}
	}
	remaining := input.Len() - firstDataEnd
	firstDataWireSize := 9 + len(frames[2].body)
	partialOutput := relayTestWriter(func(body []byte) (int, error) {
		if output.Len() < firstDataWireSize && input.Len() != remaining {
			t.Error("relay read ahead before finishing the first frame's partial writes")
		}
		return output.Write(body[:1])
	})
	if err := relayWorkerStreams(struct {
		io.Reader
		io.Writer
	}{&input, partialOutput}); err != nil {
		t.Fatal(err)
	}
	sentFrames := frames[2:7]
	forwarded := make([]workerFrame, len(sentFrames))
	for i := range forwarded {
		got, err := readWorkerFrame(&output)
		if err != nil {
			t.Fatal(err)
		}
		forwarded[i] = got
	}
	receipt, err := readWorkerFrame(&output)
	if err != nil || receipt.kind != 5 || receipt.id != 1 || !bytes.Equal(receipt.body, []byte{0}) {
		t.Fatalf("worker did not acknowledge completion: %+v, %v", receipt, err)
	}
	if output.Len() != 0 {
		t.Fatal("unexpected additional worker output")
	}
	// The bridge can keep frames while its decoder reads subsequent bodies.
	for i, sent := range sentFrames {
		got := forwarded[i]
		if got.kind != sent.kind || got.id != 4-sent.id || !bytes.Equal(got.body, sent.body) {
			t.Fatalf("retained frame %+v differs from the sent frame %+v", got, sent)
		}
	}
}

type relayTestWriter func([]byte) (int, error)

func (write relayTestWriter) Write(body []byte) (int, error) { return write(body) }

func TestInstalledRoleWorkerSelectsStreamByExplicitInitialization(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	host, isolated := net.Pipe()
	defer host.Close()
	done := make(chan error, 1)
	go func() { done <- RunWorker(ctx, isolated, ReaderWorker) }()

	if err := InitializeWorker(ctx, host, ByteStreamWorker, [32]byte{1}, nil); err != nil {
		t.Fatal(err)
	}
	for _, frame := range []workerFrame{
		{kind: 1, id: 1}, {kind: 1, id: 3},
		{kind: 2, id: 1, body: []byte{255}},
	} {
		if err := writeWorkerFrame(host, frame); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := readWorkerFrame(host); err != nil || got.id != 3 || !bytes.Equal(got.body, []byte{255}) {
		t.Fatalf("installed role did not select its relay: %+v, %v", got, err)
	}
	_ = host.Close()
	if err := <-done; err == nil {
		t.Fatal("unconfirmed completion was accepted")
	}
}

func TestByteStreamWorkerBridgesIndependentPorts(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	host, isolated := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- RunWorker(ctx, isolated, PublisherWorker) }()
	if err := InitializeWorker(ctx, host, ByteStreamWorker, [32]byte{1}, nil); err != nil {
		t.Fatal(err)
	}
	firstBytes := bytes.Repeat([]byte{255, 0, 1}, 12000)
	secondBytes := bytes.Repeat([]byte{129, 0}, 21000)
	first := &relayPort{Reader: bytes.NewReader(firstBytes)}
	second := &relayPort{Reader: bytes.NewReader(secondBytes)}
	if err := BridgeByteStreamWorker(ctx, host, first, second); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.received.Bytes(), secondBytes) || !bytes.Equal(second.received.Bytes(), firstBytes) {
		t.Fatal("independent attachments did not receive exact bytes")
	}
	if !first.eof || !second.eof {
		t.Fatal("both ports did not receive directional EOF")
	}
}

func TestByteStreamWorkerPipelinesOneCreditWindowBeforeDestinationWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		host, isolated := net.Pipe()
		defer host.Close()
		worker, bridge := make(chan error, 1), make(chan error, 1)
		go func() { worker <- RunWorker(ctx, isolated, PublisherWorker) }()
		if err := InitializeWorker(ctx, host, ByteStreamWorker, [32]byte{1}, nil); err != nil {
			t.Fatal(err)
		}
		payload := bytes.Repeat([]byte{255, 0, 1, 7}, (workerCredit+workerFrameLimit+8)/4)
		first := &observedRelaySource{relayPort: &relayPort{Reader: bytes.NewReader(payload)}, reads: make(chan int, len(payload)/workerFrameLimit+1)}
		second := &heldRelayDestination{relayPort: &relayPort{Reader: bytes.NewReader(nil)}, ctx: ctx, gate: make(chan struct{})}
		go func() { bridge <- BridgeByteStreamWorker(ctx, host, first, second) }()
		synctest.Wait()
		select {
		case bytesRead := <-first.reads:
			if bytesRead != workerCredit || len(first.reads) != 0 {
				t.Fatal("source did not use exactly one credit window in one read", bytesRead)
			}
		default:
			t.Fatal("source did not read the available credit")
		}
		close(second.gate)
		if err := errors.Join(<-bridge, <-worker); err != nil {
			t.Fatal(err)
		}
		if !second.eof || !bytes.Equal(second.received.Bytes(), payload) {
			t.Fatal("only the exact payload may precede directional EOF")
		}
	})
}

func TestByteStreamWorkerRetainsReadFailureWithoutDestinationCredit(t *testing.T) {
	for _, test := range []struct {
		name     string
		lastByte string
		cancel   bool
	}{
		{name: "separate read failure"},
		{name: "separate read failure and cancellation", cancel: true},
		{name: "byte with read failure", lastByte: "X"},
		{name: "byte with read failure and cancellation", lastByte: "X", cancel: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				host, isolated := net.Pipe()
				defer host.Close()
				worker, bridge := make(chan error, 1), make(chan error, 1)
				go func() { worker <- RunWorker(ctx, isolated, ReaderWorker) }()
				if err := InitializeWorker(ctx, host, ByteStreamWorker, [32]byte{1}, nil); err != nil {
					t.Fatal(err)
				}
				request, input := io.Pipe()
				output, response := io.Pipe()
				local := pipeRelayPort{input: request, output: response}
				defer local.Close()
				defer input.Close()
				defer output.Close()
				source := &failingRelaySource{
					relayPort: &relayPort{Reader: bytes.NewReader(nil)},
					failure:   make(chan struct{}),
					lastByte:  test.lastByte,
				}
				go func() { bridge <- BridgeByteStreamWorker(ctx, host, local, source) }()
				prefix := make([]byte, 3)
				if _, err := io.ReadFull(output, prefix); err != nil || string(prefix) != "abc" {
					t.Fatalf("first response = %q, %v", prefix, err)
				}
				close(source.failure)
				synctest.Wait()
				if test.cancel {
					cancel()
					synctest.Wait()
				}
				select {
				case err := <-bridge:
					if !errors.Is(err, syscall.EIO) {
						t.Fatalf("bridge lost the source read error: %v", err)
					}
				default:
					t.Fatal("bridge did not finish with destination reads held")
				}
				<-worker
			})
		})
	}
}

type failingRelaySource struct {
	*relayPort
	failure  chan struct{}
	lastByte string
	sent     bool
}

func (source *failingRelaySource) Read(body []byte) (int, error) {
	if !source.sent {
		source.sent = true
		// The fourth byte is still waiting for destination credit when the
		// subsequent read returns an error.
		return copy(body, "abcY"), nil
	}
	<-source.failure
	return copy(body, source.lastByte), syscall.EIO
}

func TestByteStreamCreditRequiresOriginalOrderedDestinationConsumption(t *testing.T) {
	credit := workerRelayCredit{changed: make(chan struct{}, 1)}
	if credit.observeForwarded(9) || credit.acknowledge(9) || !credit.expose(9) || !credit.expose(17) {
		t.Fatal("relay accepted unsolicited output or refused original input")
	}
	if credit.observeForwarded(17) || !credit.observeForwarded(9) || !credit.observeForwarded(17) || credit.acknowledge(9) {
		t.Fatal("relay accepted out-of-order output or returned unconsumed credit")
	}
	if credit.consume(17) || !credit.consume(9) || credit.acknowledge(17) || !credit.acknowledge(9) || credit.acknowledge(17) {
		t.Fatal("relay credit was not bound to the consumed original block")
	}
	if !credit.consume(17) || !credit.acknowledge(17) || credit.acknowledge(17) || credit.count != 0 {
		t.Fatal("relay did not return the exact credit once")
	}
}

type relayPort struct {
	*bytes.Reader
	received bytes.Buffer
	eof      bool
}

func (port *relayPort) Write(body []byte) (int, error) { return port.received.Write(body) }
func (port *relayPort) CloseInput() error {
	port.eof = true
	return nil
}
func (*relayPort) Close() error { return nil }

type observedRelaySource struct {
	*relayPort
	reads chan int
}

func (port *observedRelaySource) Read(body []byte) (int, error) {
	n, err := port.relayPort.Read(body)
	if n > 0 {
		port.reads <- n
	}
	return n, err
}

type heldRelayDestination struct {
	*relayPort
	ctx  context.Context
	gate chan struct{}
}

func (port *heldRelayDestination) Write(body []byte) (int, error) {
	select {
	case <-port.gate:
		return port.relayPort.Write(body)
	case <-port.ctx.Done():
		return 0, port.ctx.Err()
	}
}

func TestByteStreamFailureDoesNotExposeUnderlyingDiagnostic(t *testing.T) {
	for _, category := range []error{errWorkerRelayProtocol, errWorkerRelayRead, errWorkerRelayWrite} {
		got := ByteStreamFailure(errors.Join(category, errors.New("private input")))
		if got != category.Error() {
			t.Fatalf("failure projection %q differs from %q", got, category)
		}
	}
}

// Both endpoints run independent workers and share only an unbuffered byte
// channel with directional EOF. Exercise the exact first installed failure
// geometry without Route or native worker launch prerequisites.
func TestByteStreamWorkerPairCrossesSegmentSize(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	leftIn, rightOut := io.Pipe()
	rightIn, leftOut := io.Pipe()
	links := [2]pipeRelayPort{{leftIn, leftOut}, {rightIn, rightOut}}
	payloads := [2][]byte{
		bytes.Repeat([]byte{0, 255, 128, 7}, (1<<20)+8192),
		bytes.Repeat([]byte{129, 0, 254, 3, 5}, 900000),
	}
	results := make(chan error, 2)
	workers := make(chan error, 2)
	locals := [2]*relayPort{}
	for index, link := range links {
		host, isolated := net.Pipe()
		defer host.Close()
		go func() { workers <- RunWorker(ctx, isolated, ReaderWorker) }()
		if err := InitializeWorker(ctx, host, ByteStreamWorker, [32]byte{byte(index + 1)}, nil); err != nil {
			t.Fatal(err)
		}
		local := &relayPort{Reader: bytes.NewReader(payloads[index])}
		locals[index] = local
		go func() { results <- BridgeByteStreamWorker(ctx, host, local, link) }()
	}
	for range links {
		if err := errors.Join(<-results, <-workers); err != nil {
			t.Fatal(err)
		}
	}
	for index, local := range locals {
		if !local.eof || !bytes.Equal(local.received.Bytes(), payloads[1-index]) {
			t.Fatalf("port %d got %d of %d bytes", index, local.received.Len(), len(payloads[1-index]))
		}
	}
}

type pipeRelayPort struct {
	input  *io.PipeReader
	output *io.PipeWriter
}

func (port pipeRelayPort) Read(body []byte) (int, error)  { return port.input.Read(body) }
func (port pipeRelayPort) Write(body []byte) (int, error) { return port.output.Write(body) }
func (port pipeRelayPort) CloseInput() error              { return port.output.Close() }
func (port pipeRelayPort) Close() error                   { return errors.Join(port.input.Close(), port.output.Close()) }

func TestByteStreamFailurePrefersFirstCauseOverCancellationCleanup(t *testing.T) {
	err := errors.Join(byteStreamFirstFailure{workerAttachmentFailure{message: originalByteStreamFailure, cause: errWorkerRelayRead}}, errWorkerRelayClosed)
	if got := ByteStreamCause(err); got != errWorkerRelayRead {
		t.Fatalf("original exchange failure = %v", got)
	}
	if got := ByteStreamFailure(err); got != errWorkerRelayRead.Error() {
		t.Fatal(got)
	}
}

func TestByteStreamFailureRetainsWorkerHalfCloseWriteFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	host, isolated := net.Pipe()
	defer host.Close()
	worker := make(chan error, 1)
	go func() { worker <- RunWorker(ctx, isolated, ReaderWorker) }()
	if err := InitializeWorker(ctx, host, ByteStreamWorker, [32]byte{1}, nil); err != nil {
		t.Fatal(err)
	}
	port := &relayPort{Reader: bytes.NewReader(nil)}
	other := &relayPort{Reader: bytes.NewReader(nil)}
	err := BridgeByteStreamWorker(ctx, refusedWorkerHalfClose{Conn: host}, port, other)
	<-worker
	if !errors.Is(err, syscall.EPIPE) || ByteStreamFailure(err) != errWorkerRelayProtocol.Error() {
		t.Fatalf("worker half-close write failure lost its origin: %v (%s)", err, ByteStreamFailure(err))
	}
}

type refusedWorkerHalfClose struct{ net.Conn }

func (attachment refusedWorkerHalfClose) Write(body []byte) (int, error) {
	if len(body) == 9 && body[0] == 4 {
		return 0, syscall.EPIPE
	}
	return attachment.Conn.Write(body)
}

func TestByteStreamDestinationReturnsBufferAfterLastPartialWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		incoming := make(chan workerFrame, 2)
		body := []byte("abcd")
		incoming <- workerFrame{kind: 2, id: 3, body: body}
		incoming <- workerFrame{kind: 4, id: 3}
		free := make(chan []byte, 1)
		steps := make(chan struct{})
		defer close(steps)
		port := &partialRelayDestination{relayPort: &relayPort{}, steps: steps}
		done := make(chan error, 1)
		go func() {
			done <- receiveWorkerBytes(ctx, port, incoming, free, func(kind byte, id uint32, packet []byte) error {
				if kind != 3 || id != 3 || binary.BigEndian.Uint32(packet[workerHeaderSize:]) != 4 || port.received.String() != "abcd" {
					return errors.New("incorrect destination credit")
				}
				select {
				case slot := <-free:
					if &slot[0] != &body[0] {
						return errors.New("destination returned a different slot")
					}
				default:
					return errors.New("credit preceded buffer return")
				}
				return nil
			})
		}()
		for range body {
			synctest.Wait()
			if len(free) != 0 {
				t.Fatal("pending Write lost exclusive ownership")
			}
			select {
			case steps <- struct{}{}:
			case err := <-done:
				t.Fatalf("destination finished before its last write: %v", err)
			}
		}
		if err := <-done; err != nil || !port.eof {
			t.Fatalf("destination completion = %v, EOF = %v", err, port.eof)
		}
	})
}

type partialRelayDestination struct {
	*relayPort
	steps <-chan struct{}
}

func (p *partialRelayDestination) Write(b []byte) (int, error) {
	if _, ok := <-p.steps; !ok {
		return 0, io.ErrClosedPipe
	}
	return p.received.Write(b[:1])
}

func TestByteStreamExcessDATAPreservesBodyReadError(t *testing.T) {
	var encoded bytes.Buffer
	if err := writeWorkerFrame(&encoded, workerFrame{kind: 2, id: 1, body: []byte("abcd")}); err != nil {
		t.Fatal(err)
	}
	// All destination slots are still held by earlier DATA.
	buffers := [2]chan []byte{make(chan []byte, workerRelayFrames), make(chan []byte, workerRelayFrames)}
	for _, tc := range []struct {
		name string
		n    int
		want error
	}{
		{"complete", encoded.Len(), errWorkerRelayProtocol},
		{"truncated", encoded.Len() - 1, io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := readWorkerRelayFrame(bytes.NewReader(encoded.Bytes()[:tc.n]), buffers); !errors.Is(err, tc.want) {
				t.Fatalf("read exhausted DATA: got %v, want %v", err, tc.want)
			}
		})
	}
}
