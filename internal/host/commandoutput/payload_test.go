package commandoutput

import (
	"bytes"
	"errors"
	"io"
	"strconv"
	"testing"
	"testing/iotest"
)

func TestOutputPayloadStopsBeforeOwnerLease(t *testing.T) {
	for _, size := range []int{1, 511, 512, 513, 64 << 10, 4 << 20} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			body := bytes.Repeat([]byte{0xa5}, size)
			input := bytes.NewReader(append(body, 0x7b))
			got, err := readOutputPayload(input, size)
			if size <= 512 && cap(got) != size {
				t.Errorf("short payload capacity %d, want %d", cap(got), size)
			}
			if err != nil || !bytes.Equal(got, body) || input.Len() != 1 {
				t.Fatalf("read %d of %d, %d bytes left, error %v", len(got), size, input.Len(), err)
			}
		})
	}
}

func TestOutputPayloadRequiresCompleteInput(t *testing.T) {
	failure := errors.New("read failed")
	for _, size := range []int{512, 513} {
		body := bytes.Repeat([]byte{'x'}, size)
		got, err := readOutputPayload(iotest.OneByteReader(bytes.NewReader(body)), size)
		if err != nil || !bytes.Equal(got, body) {
			t.Fatalf("fragmented payload of %d bytes: got %d, %v", size, len(got), err)
		}
		short := body[:size-1]
		if _, err := readOutputPayload(bytes.NewReader(short), size); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("short payload of %d bytes: %v", size, err)
		}
		input := io.MultiReader(bytes.NewReader(short), iotest.ErrReader(failure))
		if _, err := readOutputPayload(input, size); !errors.Is(err, failure) {
			t.Fatalf("read failure before byte %d: %v", size, err)
		}
	}
}

type firstPayloadRead struct {
	size int
}

func (r *firstPayloadRead) Read(p []byte) (int, error) {
	r.size = len(p)
	return 0, io.EOF
}

func TestOutputPayloadBoundsInitialRead(t *testing.T) {
	for _, size := range []int{511, 512, 513, 8 << 20} {
		var input firstPayloadRead
		_, err := readOutputPayload(&input, size)
		if size <= 512 {
			if !errors.Is(err, io.EOF) || input.size != size {
				t.Fatalf("empty short body for %d bytes: first read %d, error %v", size, input.size, err)
			}
		} else if !errors.Is(err, io.ErrUnexpectedEOF) || input.size <= 0 || input.size >= size {
			t.Fatalf("empty large body for %d bytes: first read %d, error %v", size, input.size, err)
		}
	}
}

func BenchmarkOutputPayload(b *testing.B) {
	for _, size := range []int{58, 323, 512, 513, 1024, 64 << 10, 4 << 20} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			body := bytes.Repeat([]byte{0xa5}, size)
			b.ReportAllocs()
			b.SetBytes(int64(size))
			for b.Loop() {
				got, err := readOutputPayload(bytes.NewReader(body), size)
				if err != nil || !bytes.Equal(got, body) {
					b.Fatal("payload changed")
				}
			}
		})
	}
}
