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
		small, large := []byte{0xb1, 0x17}, bytes.Repeat([]byte{0x39}, limit)
		for i, payload := range [][]byte{small, large, small, large, small, large} {
			if err := encode(&encoded, wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Offset: uint64(i), Payload: payload}}); err != nil {
				t.Fatal(err)
			}
		}
		read := func(input *StreamReader, offset uint64, want []byte) *byte {
			t.Helper()
			record, n, err := input.ReadRecord()
			if err != nil || record.Data == nil || n != len(want)+wire.DataEnvelopeOverhead || record.Data.Offset != offset ||
				!bytes.Equal(record.Data.Payload, want) || cap(record.Data.Payload) != len(want) {
				t.Fatal("unexpected borrowed Data", limit, offset, n, err)
			}
			return &record.Data.Payload[0]
		}
		original := open(bytes.NewReader(encoded.Bytes()))
		if original.body != nil {
			t.Fatal("body allocated before a header was read")
		}
		read(original, 0, small)
		retired := original.body
		if cap(retired) != 59+len(small) {
			t.Fatalf("small body retained %d bytes", cap(retired))
		}
		start := read(original, 1, large)
		body := original.body
		if len(body) != limit+59 || cap(body) != len(body) || !bytes.Equal(retired, make([]byte, len(retired))) {
			t.Fatal("growth left old bytes or exceeded the bound", limit, len(body), cap(body))
		}
		if read(original, 2, small) != start || read(original, 3, large) != start || read(original, 4, small) != start {
			t.Fatal("alternating sizes replaced the full body")
		}
		if original.start == original.end {
			t.Fatal("fixture did not leave pending prefetch at retirement")
		}
		original.Discard()
		if original.body != nil || original.reader != nil || original.start != 0 || original.end != 0 ||
			!bytes.Equal(body, make([]byte, len(body))) || original.buffer != [16 << 10]byte{} {
			t.Fatal("discard left original body, prefetch, or references")
		}
		replacement := open(bytes.NewReader(encoded.Bytes()))
		read(replacement, 0, small)
		if read(replacement, 1, large) == start || !bytes.Equal(body, make([]byte, len(body))) || !bytes.Equal(retired, make([]byte, len(retired))) {
			t.Fatal("replacement shared retired scratch")
		}
		replacement.Discard()
	}
}

func TestAttachmentRecordReaderCountsEachTruncationAfterPrefetch(t *testing.T) {
	data, terminal := recordInputFixture(t, 3)
	for cut := 0; cut < len(terminal); cut++ {
		source := bytes.NewReader(append(bytes.Clone(data), terminal[:cut]...))
		input := NewStreamReader(source)
		if _, n, err := input.ReadRecord(); err != nil || n != len(data) {
			t.Fatal(n, err)
		}
		got, n, err := input.ReadRecord()
		want := io.ErrUnexpectedEOF
		// Prefix, length and body are separate fields for truncation purposes.
		if cut == 0 || cut == 30 || cut == 32 {
			want = io.EOF
		}
		if got != (wire.StreamRecord{}) || n != cut || !errors.Is(err, want) || errors.Is(err, wire.ErrInvalidRecord) ||
			errors.Is(err, io.ErrUnexpectedEOF) != (want == io.ErrUnexpectedEOF) {
			t.Fatal("wrong truncated record", cut, n, err)
		}
		input.Discard()
	}
}

func TestAttachmentRecordReaderCountsTruncatedDirectBody(t *testing.T) {
	var frame bytes.Buffer
	if err := wire.WriteContinuousRecord(&frame, wire.Record{Data: &wire.Data{
		AttachmentGeneration: 1, Payload: make([]byte, wire.MaximumContinuousDataBytes),
	}}); err != nil {
		t.Fatal(err)
	}
	cut := frame.Len() - 1
	transport := &recordInputTransport{Reader: bytes.NewReader(frame.Bytes()[:cut])}
	input := NewContinuousStreamReader(transport)
	defer input.Discard()
	got, n, err := input.ReadRecord()
	if got != (wire.StreamRecord{}) || n != cut || !errors.Is(err, io.ErrUnexpectedEOF) || transport.reads != 3 {
		t.Fatal("truncated body spanning prefetch, direct read and EOF", n, err, transport.reads)
	}
}
