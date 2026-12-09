package ardp

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

func TestHelloPreservesDistinctAuthorityBindings(t *testing.T) {
	raw := make([]byte, 209)
	for i := 0; i < 5; i++ {
		raw[i*32] = byte(i + 1)
	}
	raw[167] = 1
	raw[168] = 7
	raw[169] = 6
	raw[208] = 1
	got, err := DecodeHello(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.NetworkID != ([32]byte{1}) || got.StateGeneration != ([32]byte{2}) ||
		got.StateDigest != ([32]byte{3}) || got.ProfileDigest != ([32]byte{4}) ||
		got.RecipientNodeID != ([32]byte{5}) || !got.Deadline.Equal(time.Unix(1, 0)) {
		t.Fatal("distinct authority bindings swapped", got)
	}
}

func TestHelloDeadlineRange(t *testing.T) {
	raw := make([]byte, 209)
	for i := 0; i < 5; i++ {
		raw[i*32] = byte(i + 1)
	}
	raw[167], raw[168], raw[169] = 1, 7, 1
	for _, seconds := range []uint64{0, 1, 1_800_000_000, 1<<63 - 1, 1 << 63, ^uint64(0)} {
		binary.BigEndian.PutUint64(raw[201:], seconds)
		got, err := DecodeHello(raw)
		if seconds > 1<<63-1 {
			if err == nil {
				t.Fatalf("accepted deadline %d", seconds)
			}
			continue
		}
		if err != nil || got.Deadline.Unix() != int64(seconds) {
			t.Fatalf("deadline %d: %v", seconds, err)
		}
		encoded, err := EncodeHello(got)
		if err != nil || !bytes.Equal(encoded, raw) {
			t.Fatalf("round trip deadline %d: %v", seconds, err)
		}
	}
}
