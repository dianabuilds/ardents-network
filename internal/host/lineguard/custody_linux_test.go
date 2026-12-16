package lineguard

import (
	"encoding/binary"
	"testing"
)

func TestKernelAcknowledgementBinding(t *testing.T) {
	var reply [36]byte
	for i, op := range []uint16{3, 0, 3, 6} {
		seq := uint32(i) + 2
		for offset, val := range map[int]uint32{0: 36, 4: 2, 8: seq, 20: 20, 24: 0xa00 + uint32(op), 28: seq} {
			binary.NativeEndian.PutUint32(reply[offset:], val)
		}
		if !ack(reply[:], seq) {
			t.Fatal(seq)
		}
		for _, offset := range []int{4, 8, 16, 24, 28} {
			reply[offset] ^= 1
			if ack(reply[:], seq) {
				t.Fatal(seq, offset)
			}
			reply[offset] ^= 1
		}
		if ack(reply[:35], seq) || ack(reply[:], seq+1) {
			t.Fatal("accepted stale or short reply")
		}
	}
}
