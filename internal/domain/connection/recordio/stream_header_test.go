package recordio

import (
	"bytes"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

type fragmentedInput struct {
	bytes.Reader
	chunk int
}

func (r *fragmentedInput) Read(p []byte) (int, error) {
	return r.Reader.Read(p[:min(len(p), r.chunk)])
}

// One warm physical reader, one pre-encoded record per operation.
func BenchmarkStreamHeader(b *testing.B) {
	for _, test := range []struct {
		name   string
		record wire.Record
	}{
		{"Data", wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Payload: make([]byte, 64)}}},
		{"ACK", wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 1}}},
		{"Terminal", wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: 1}}},
	} {
		var frame bytes.Buffer
		if err := wire.Write(&frame, test.record); err != nil {
			b.Fatal(err)
		}
		for _, mode := range []struct {
			name  string
			chunk int
		}{{"Full", frame.Len()}, {"Fragmented", 7}} {
			b.Run(test.name+"/"+mode.name, func(b *testing.B) {
				source := &fragmentedInput{chunk: mode.chunk}
				input := NewStreamReader(source)
				defer input.Discard()
				read := func() {
					source.Reset(frame.Bytes())
					if _, n, err := input.ReadRecord(); err != nil || n != frame.Len() {
						b.Fatal(n, err)
					}
				}
				read()
				b.ReportAllocs()
				for b.Loop() {
					read()
				}
			})
		}
	}
}
