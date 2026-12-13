package recordio

import (
	"bytes"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// One operation reads a pair of pre-encoded records. Fresh includes the
// physical reader and Discard. Reuse isolates steady-state decoding.
func BenchmarkAttachmentBody(b *testing.B) {
	for _, profile := range []struct {
		name  string
		limit int
	}{{"16KiB", wire.MaximumDataBytes}, {"48KiB", wire.MaximumContinuousDataBytes}} {
		open, encode := NewStreamReader, wire.Write
		if profile.limit == wire.MaximumContinuousDataBytes {
			open, encode = NewContinuousStreamReader, wire.WriteContinuousRecord
		}
		data := func(size int) wire.Record {
			return wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Payload: bytes.Repeat([]byte{42}, size)}}
		}
		ack := wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 1}}
		terminal := wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: 1}}
		short, full := data(64), data(profile.limit)
		for _, pair := range []struct {
			name          string
			first, second wire.Record
		}{{"Control", ack, terminal}, {"Short", short, terminal}, {"Full", full, full}, {"Mixed", short, full}} {
			var encoded bytes.Buffer
			for _, record := range []wire.Record{pair.first, pair.second} {
				if err := encode(&encoded, record); err != nil {
					b.Fatal(err)
				}
			}
			for _, mode := range []string{"Fresh", "Reuse"} {
				b.Run(profile.name+"/"+pair.name+"/"+mode, func(b *testing.B) {
					var source bytes.Reader
					input := open(&source)
					readPair := func() {
						source.Reset(encoded.Bytes())
						for range 2 {
							if _, _, err := input.ReadRecord(); err != nil {
								b.Fatal(err)
							}
						}
					}
					readPair()
					bodySize := cap(input.body)
					b.ReportAllocs()
					if mode == "Fresh" {
						input.Discard()
					}
					for b.Loop() {
						if mode == "Fresh" {
							input = open(&source)
						}
						readPair()
						if mode == "Fresh" {
							input.Discard()
						}
					}
					input.Discard()
					b.ReportMetric(float64(bodySize), "body-B")
					b.ReportMetric(float64(len(input.buffer)), "prefetch-B")
				})
			}
		}
	}
}
