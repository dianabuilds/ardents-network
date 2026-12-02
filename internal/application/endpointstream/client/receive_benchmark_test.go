package client

import (
	"bytes"
	"io"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

type framedInput struct{ *bytes.Reader }

func (framedInput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
func (framedInput) Close() error              { return nil }
func (framedInput) CloseWrite() error         { return nil }

// Only the receive path is timed. Each iteration delivers every framed byte
// through the real Application pipe and consumes its terminal outcome.
func BenchmarkReceive33MiB(b *testing.B) {
	const size = 33 << 20
	block := bytes.Repeat([]byte{0x7a}, endpointstream.MaximumFrame)
	var encoded bytes.Buffer
	encoded.Grow(size + (size/len(block))*4 + 64)
	for n := 0; n < size; n += len(block) {
		if err := endpointstream.WriteData(&encoded, block); err != nil {
			b.Fatal(err)
		}
	}
	encoded.Write([]byte{0, 0, 0, 0})
	if err := writeClientPeerTerminal(&encoded, endpointstream.Outcome{Class: endpointstream.CleanClose}); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		stream := newClientWithStop(framedInput{bytes.NewReader(encoded.Bytes())}, nil)
		stream.directionalEOF = true
		go stream.receive()
		n, err := io.Copy(io.Discard, stream)
		if err != nil || n != size {
			b.Fatalf("received %d bytes: %v", n, err)
		}
		if got := <-stream.Done(); got.Class != endpointstream.CleanClose {
			b.Fatal(got)
		}
		if err := stream.Close(); err != nil {
			b.Fatal(err)
		}
	}
}
