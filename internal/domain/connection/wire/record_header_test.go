package wire

import (
	"bytes"
	"errors"
	"testing"
)

type recordHeaderTransport struct {
	*bytes.Reader
	reads, chunk int
	failure      error
}

func (reader *recordHeaderTransport) Read(body []byte) (int, error) {
	reader.reads++
	if reader.chunk > 0 && len(body) > reader.chunk {
		body = body[:reader.chunk]
	}
	n, err := reader.Reader.Read(body)
	return n, errors.Join(err, reader.failure)
}

func TestRecordHeaderCoalescesWithoutReadingBodyOrFollowingRecordAhead(t *testing.T) {
	first := independentEnvelope(4, append(independentOffsets(1, 0), 0, 1, 42))
	second := independentEnvelope(6, independentOffsets(1, 1))
	for _, chunk := range []int{0, 7, 31} {
		reader := &recordHeaderTransport{Reader: bytes.NewReader(append(append([]byte(nil), first...), second...)), chunk: chunk}
		got, err := ReadStream(reader)
		if err != nil || got.Data == nil || len(got.Data.Payload) != 1 || got.Data.Payload[0] != 42 {
			t.Fatal("coalesced or fragmented header changed the record", chunk, err)
		}
		if chunk == 0 && reader.reads != 2 {
			t.Fatal("header repeated a transport observation", reader.reads)
		}
		if reader.Len() != len(second) {
			t.Fatal("record read consumed its successor", chunk, reader.Len())
		}
		got, err = ReadStream(reader)
		if err != nil || got.Terminal == nil || got.Terminal.Offset != 1 || reader.Len() != 0 {
			t.Fatal("following record was not preserved", chunk, err)
		}
	}
}

func TestRecordHeaderRetainsFailureWithCompleteHeaderBeforeBodyRead(t *testing.T) {
	frame := independentEnvelope(4, append(independentOffsets(1, 0), 0, 1, 42))
	cause := errors.New("original header read failed with bytes")
	reader := &recordHeaderTransport{Reader: bytes.NewReader(frame), failure: cause}
	if record, err := ReadStream(reader); !errors.Is(err, cause) || record.Data != nil {
		t.Fatal("complete buffered header hid its original failure", err)
	}
	if reader.reads != 1 || reader.Len() != len(frame)-32 {
		t.Fatal("failed header acquired body bytes", reader.reads, reader.Len())
	}
}

func TestBorrowedStreamKeepsHeaderChecksBeforeBodyAcquisition(t *testing.T) {
	cause := errors.New("complete header carried a physical failure")
	for _, continuous := range []bool{false, true} {
		limit, owning := MaximumDataBytes, ReadStream
		if continuous {
			limit, owning = MaximumContinuousDataBytes, ReadContinuousStream
		}
		frame := independentEnvelope(4, append(independentOffsets(1, 0), 0, 1, 42))
		headerSize := len(connectionPrefix) + 2
		oversized := bytes.Clone(frame)
		size := dataHeaderSize + limit + 1
		oversized[headerSize-2], oversized[headerSize-1] = byte(size>>8), byte(size)
		malformed := bytes.Clone(frame)
		malformed[0] ^= 1
		invalidBody := bytes.Clone(frame)
		invalidBody[headerSize+2] = 0xff
		for _, test := range []struct {
			frame          []byte
			failure        error
			wantAllocation bool
			wantInvalid    bool
		}{
			{oversized, nil, false, true},
			{malformed, nil, false, true},
			{frame, cause, false, false},
			{invalidBody, nil, true, true},
		} {
			open := func() *recordHeaderTransport {
				return &recordHeaderTransport{Reader: bytes.NewReader(test.frame), failure: test.failure}
			}
			before, after := open(), open()
			_, baselineErr := owning(before)
			var scratch []byte
			record, err := ReadBorrowedStream(after, &scratch, continuous)
			if err == nil || baselineErr == nil || err.Error() != baselineErr.Error() ||
				errors.Is(err, ErrInvalidRecord) != test.wantInvalid || test.failure != nil && !errors.Is(err, test.failure) ||
				record != (StreamRecord{}) || before.reads != after.reads || before.Len() != after.Len() ||
				(scratch != nil) != test.wantAllocation {
				t.Fatal("borrowed decoder changed header order or refusal", continuous, err, after.reads, after.Len(), len(scratch))
			}
		}
	}
}

func TestRecordHeaderAllocation(t *testing.T) {
	frame := independentEnvelope(6, independentOffsets(1, 1))
	var source bytes.Reader
	// The fixed header can escape through io.Reader. No secondary reader or
	// separate prefix and length buffers are needed.
	if got := testing.AllocsPerRun(100, func() {
		source.Reset(frame)
		if _, err := readRecordHeader(&source, MaximumDataBytes); err != nil {
			t.Fatal(err)
		}
	}); got > 1 {
		t.Fatalf("header allocated %g objects, want at most one", got)
	}
}

func TestRecordHeaderRejectsPrefixBeforeLength(t *testing.T) {
	frame := independentEnvelope(6, independentOffsets(1, 1))
	frame[0] ^= 1
	for _, chunk := range []int{1, 5, 30, 31, 32} {
		reader := &recordHeaderTransport{Reader: bytes.NewReader(frame), chunk: chunk}
		var scratch []byte
		_, err := ReadBorrowedStream(reader, &scratch, false)
		if !errors.Is(err, ErrInvalidRecord) || reader.Len() != len(frame)-max(30, chunk) || scratch != nil {
			t.Fatal("invalid prefix read further or acquired body", chunk, reader.Len(), err)
		}
	}
}

func TestRecordHeaderFieldFailureWithBytes(t *testing.T) {
	frame := independentEnvelope(6, independentOffsets(1, 1))
	cause := errors.New("transport failed")
	for _, chunk := range []int{1, 29, 30, 31, 32} {
		reader := &recordHeaderTransport{Reader: bytes.NewReader(frame), chunk: chunk, failure: cause}
		_, err := readRecordHeader(reader, MaximumDataBytes)
		want := "transport failed\ntransport failed"
		if chunk == 32 {
			want = "transport failed"
		}
		if reader.reads != 1 || reader.Len() != len(frame)-chunk || !errors.Is(err, cause) || err.Error() != want {
			t.Fatal("field and physical errors changed", chunk, err)
		}
	}
}
