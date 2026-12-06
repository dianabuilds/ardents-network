package recordio

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

type recordInputTransport struct {
	*bytes.Reader
	reads, failAt int
	failure       error
}

func (r *recordInputTransport) Read(body []byte) (int, error) {
	r.reads++
	n, err := r.Reader.Read(body)
	if r.reads == r.failAt {
		err = errors.Join(err, r.failure)
	}
	return n, err
}

// These fixed grammar records confer no Connection or owner authority.
func recordInputFixture(t *testing.T, size int) ([]byte, []byte) {
	t.Helper()
	var data, terminal bytes.Buffer
	if err := wire.Write(&data, wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Payload: bytes.Repeat([]byte{42}, size)}}); err != nil {
		t.Fatal(err)
	}
	if err := wire.Write(&terminal, wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: 1, Offset: uint64(size)}}); err != nil {
		t.Fatal(err)
	}
	return data.Bytes(), terminal.Bytes()
}

func TestAttachmentRecordReaderRetainsSeparateRecordsAndPartialTail(t *testing.T) {
	data, terminal := recordInputFixture(t, 3)
	for _, partial := range []bool{false, true} {
		tail := terminal
		if partial {
			tail = terminal[:15]
		}
		transport := &recordInputTransport{Reader: bytes.NewReader(append(append([]byte(nil), data...), tail...))}
		input := NewStreamReader(transport)
		got, received, err := input.ReadRecord()
		if err != nil || got.Data == nil || received != len(data) || transport.reads != 1 {
			t.Fatal("buffered first record differs", err, received, transport.reads)
		}
		got, received, err = input.ReadRecord()
		if partial {
			if !errors.Is(err, io.ErrUnexpectedEOF) || received != 15 {
				t.Fatal("partial buffered successor became an empty terminal tail", err, received)
			}
		} else if err != nil || got.Terminal == nil || received != len(terminal) || transport.reads != 1 {
			t.Fatal("buffered successor lost its own boundary", err, received, transport.reads)
		}
		input.Discard()
		if !bytes.Equal(input.buffer[:], make([]byte, len(input.buffer))) || input.reader != nil || input.start != 0 || input.end != 0 {
			t.Fatal("retired reader retained prefetched bytes or transport")
		}
	}
}

func TestAttachmentRecordReaderConsumesOneFullTLSRecordInOneRead(t *testing.T) {
	const maxTLSPlaintext = 16 << 10
	data, _ := recordInputFixture(t, maxTLSPlaintext-wire.DataEnvelopeOverhead)
	if len(data) != maxTLSPlaintext {
		t.Fatalf("fixture size = %d, want %d", len(data), maxTLSPlaintext)
	}
	transport := &recordInputTransport{Reader: bytes.NewReader(data)}
	input := NewContinuousStreamReader(transport)
	defer input.Discard()
	got, received, err := input.ReadRecord()
	if err != nil || got.Data == nil || received != len(data) ||
		!bytes.Equal(got.Data.Payload, data[wire.DataEnvelopeOverhead:]) || transport.reads != 1 {
		t.Fatalf("full record changed or required another verified read: %d bytes, %d reads, %v", received, transport.reads, err)
	}
}

func TestAttachmentRecordReaderRejectsBytesAccompaniedByOriginalFailure(t *testing.T) {
	for _, size := range []int{3, wire.MaximumDataBytes} {
		data, _ := recordInputFixture(t, size)
		cause := errors.New("original transport refused while returning record bytes")
		failAt := 1
		if size == wire.MaximumDataBytes {
			failAt = 2 // The body continues beyond the fixed framing scratch.
		}
		transport := &recordInputTransport{Reader: bytes.NewReader(data), failAt: failAt, failure: cause}
		input := NewStreamReader(transport)
		got, received, err := input.ReadRecord()
		if !errors.Is(err, cause) || got.Data != nil || received == 0 {
			t.Fatal("buffered or direct read hid original failure", size, err, received)
		}
		calls := transport.reads
		if _, _, err := input.ReadRecord(); !errors.Is(err, cause) || transport.reads != calls {
			t.Fatal("failed reader resumed physical input", size, err)
		}
		input.Discard()
	}
}

func TestAttachmentRecordReaderReusesOnlyItsOwnBody(t *testing.T) {
	for _, continuous := range []bool{false, true} {
		limit, open, encode := wire.MaximumDataBytes, NewStreamReader, wire.Write
		if continuous {
			limit, open, encode = wire.MaximumContinuousDataBytes, NewContinuousStreamReader, wire.WriteContinuousRecord
		}
		var encoded bytes.Buffer
		first := bytes.Repeat([]byte{0x39}, limit)
		second := []byte{0xb1, 0x17}
		for i, body := range [][]byte{first, second, first} {
			record := wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Offset: uint64(i), Payload: body}}
			if err := encode(&encoded, record); err != nil {
				t.Fatal(err)
			}
		}
		original := open(bytes.NewReader(encoded.Bytes()))
		if original.body != nil {
			t.Fatal("body allocated before a header was read")
		}
		record, received, err := original.ReadRecord()
		if err != nil || record.Data == nil || received != limit+wire.DataEnvelopeOverhead || !bytes.Equal(record.Data.Payload, first) {
			t.Fatal("first Data did not decode", received, err)
		}
		if len(original.body) != limit+59 || cap(original.body) != len(original.body) {
			t.Fatal("record scratch differs from the body bound", len(original.body), cap(original.body))
		}
		body := original.body
		payloadStart := &record.Data.Payload[0]
		record, received, err = original.ReadRecord()
		if err != nil || record.Data == nil || received != len(second)+wire.DataEnvelopeOverhead || record.Data.Offset != 1 ||
			!bytes.Equal(record.Data.Payload, second) || &record.Data.Payload[0] != payloadStart || cap(record.Data.Payload) != len(second) {
			t.Fatal("second Data did not reuse the same bounded storage", received, err)
		}
		// A prefix of the following record is still in the original prefetch.
		if original.start == original.end {
			t.Fatal("fixture did not leave pending prefetch at retirement")
		}
		prefetch := original.buffer[:]
		original.Discard()
		if original.body != nil || original.reader != nil || original.start != 0 || original.end != 0 ||
			!bytes.Equal(body, make([]byte, len(body))) || !bytes.Equal(prefetch, make([]byte, len(prefetch))) {
			t.Fatal("discard left original body, prefetch, or references")
		}
		replacement := open(bytes.NewReader(encoded.Bytes()))
		record, _, err = replacement.ReadRecord()
		if err != nil || record.Data == nil || &record.Data.Payload[0] == payloadStart || !bytes.Equal(record.Data.Payload, first) ||
			!bytes.Equal(body, make([]byte, len(body))) {
			t.Fatal("replacement shared retired scratch", err)
		}
		replacement.Discard()
	}
}
