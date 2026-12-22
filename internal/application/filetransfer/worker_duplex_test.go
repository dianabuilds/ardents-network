package filetransfer

import (
	"bytes"
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

// Count calls at both ends of the attachment. Each end has a single
// serialized writer, and counts are only observed after both owners join.
type countedWorkerConn struct {
	net.Conn
	writes int
}

func (c *countedWorkerConn) Write(p []byte) (int, error) {
	c.writes++
	return c.Conn.Write(p)
}

func runWorkerDuplex(t testing.TB, left, right []byte) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	a, b := net.Pipe()
	host, worker := &countedWorkerConn{Conn: a}, &countedWorkerConn{Conn: b}
	defer host.Close()
	done := make(chan error, 1)
	go func() { done <- RunWorker(ctx, worker, ReaderWorker) }()
	if err := InitializeWorker(ctx, host, ByteStreamWorker, [32]byte{1}, nil); err != nil {
		t.Fatal(err)
	}
	first := &relayPort{Reader: bytes.NewReader(left)}
	second := &relayPort{Reader: bytes.NewReader(right)}
	first.received.Grow(len(right))
	second.received.Grow(len(left))
	if err := errors.Join(BridgeByteStreamWorker(ctx, host, first, second), <-done); err != nil {
		t.Fatal(err)
	}
	if !first.eof || !second.eof || !bytes.Equal(first.received.Bytes(), right) || !bytes.Equal(second.received.Bytes(), left) {
		t.Fatal("incorrect duplex output or missing directional EOF")
	}
	return host.writes + worker.writes
}

// Includes initialization, a complete duplex exchange and joined shutdown.
// net.Pipe models synchronous backpressure, not installed socket throughput.
func BenchmarkByteStreamWorkerDuplex(b *testing.B) {
	left := bytes.Repeat([]byte{0, 1, 2, 3}, 1<<18)
	right := bytes.Repeat([]byte{255, 254, 253, 252}, 1<<18)
	b.SetBytes(int64(len(left) + len(right)))
	b.ReportAllocs()
	var writes int64
	for b.Loop() {
		writes += int64(runWorkerDuplex(b, left, right))
	}
	b.ReportMetric(float64(writes)/float64(b.N), "writes/op")
}

// Every extra DATA frame also returns one CREDIT. Both traverse the
// attachment twice. Fixed setup, EOF and receipt costs cancel out.
func TestWorkerDuplexWritesOnePacketPerFrame(t *testing.T) {
	data := make([]byte, 4*workerFrameLimit+1)
	for i := range data {
		data[i] = byte(i*31 + i/workerFrameLimit)
	}
	empty := runWorkerDuplex(t, nil, nil)
	if got := runWorkerDuplex(t, data, data[:workerFrameLimit-1]) - empty; got != 6*4 {
		t.Fatalf("six DATA and six CREDIT frames in both hops took %d writes, want 24", got)
	}
}
