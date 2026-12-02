package channel

import (
	"bytes"
	"testing"
)

func TestOrdinaryInputOwnsFirstBodyUntilDrained(t *testing.T) {
	var q laneInput
	first := []byte("abc")
	q.append(first)
	if &q.buffer[0] != &first[0] {
		t.Fatal("empty ordinary input copied the received frame")
	}
	var one [1]byte
	q.read(one[:])
	q.append([]byte("de"))
	var rest [4]byte
	if n := q.read(rest[:]); n != len(rest) || one[0] != 'a' || string(rest[:]) != "bcde" {
		t.Fatal("partial read and second frame changed byte order", n, rest)
	}
	if q.buffer != nil {
		t.Fatal("drained ordinary input retained its last frame")
	}
}

func TestFundedInputKeepsUnreadBytesInPlaceAcrossRefill(t *testing.T) {
	var q laneInput
	q.append([]byte("abc"))
	storage := make([]byte, 13)
	q.reserve(storage)
	q.append([]byte("defghijklm"))
	head := make([]byte, 5)
	if n := q.read(head); n != len(head) || string(head) != "abcde" {
		t.Fatal("initial bytes changed during funding", n, string(head))
	}
	q.append([]byte("nopqr"))
	if !bytes.Equal(storage[5:], []byte("fghijklm")) {
		t.Fatal("refill moved unread bytes")
	}
	for _, want := range []string{"fghijkl", "mnop", "qr"} {
		got := make([]byte, len(want))
		if n := q.read(got); n != len(got) || string(got) != want {
			t.Fatal("wrapped bytes out of order", n, string(got), want)
		}
	}
	if q.size() != 0 || q.read(head) != 0 {
		t.Fatal("drained bytes remained available")
	}
}
