package ardp

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"testing"
	"time"
)

func TestForwardRequestCommitmentAndReplay(t *testing.T) {
	end := time.Unix(1900000000, 0).UTC()
	binding := [32]byte{1}
	token := bytes.Repeat([]byte{5}, 354)
	first := ForwardRequest{Binding: binding, Sequence: 1, Until: end, Token: token}
	frame, err := first.Frame()
	if err != nil {
		t.Fatal(err)
	}
	// Construct the independent fixed byte representation including the header.
	expect := make([]byte, 451)
	copy(expect, []byte{'A', 'R', 'D', 'P', 0, 3, 14, 0, 0, 0, 0, 0, 0, 0, 1, 179})
	expect[16] = 1
	expect[55] = 1
	binary.BigEndian.PutUint64(expect[89:97], 1900000000)
	copy(expect[97:], token)
	raw, err := EncodeFrame(frame)
	if err != nil || !bytes.Equal(raw, expect) {
		t.Fatal("forward request encoding differs", err)
	}
	frame, err = ReadFrame(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var last ForwardReceipt
	request, duplicate, err := last.CheckNext(frame, binding)
	if err != nil || duplicate || request.RefillBytes || !request.Until.Equal(end) {
		t.Fatal("initial successor", duplicate, err)
	}
	last, err = CommitForward(frame, end, 12345)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := last.Frame()
	if err != nil {
		t.Fatal(err)
	}
	canonical := make([]byte, 56)
	canonical[7] = 1
	commitment := sha256.Sum256(expect[16:])
	copy(canonical[8:40], commitment[:])
	binary.BigEndian.PutUint64(canonical[40:48], 1900000000)
	binary.BigEndian.PutUint64(canonical[48:], 12345)
	if receipt.Kind != 15 || !bytes.Equal(receipt.Body, canonical) {
		t.Fatal("receipt differs from committed effects")
	}
	parsed, err := DecodeForwardReceipt(receipt)
	if err != nil || parsed != last {
		t.Fatal("receipt decode", err)
	}
	if _, duplicate, err := last.CheckNext(frame, binding); err != nil || !duplicate {
		t.Fatal("exact replay", err)
	}
	for _, index := range []int{0, 39, 72, 80, 81, 434} {
		changed := Frame{Kind: KindForwardRenew, Body: bytes.Clone(frame.Body)}
		changed.Body[index] ^= 1
		if _, _, err := last.CheckNext(changed, binding); err == nil {
			t.Fatal("changed replay", index)
		}
	}
	if _, _, err := last.CheckNext(frame, [32]byte{2}); err == nil {
		t.Fatal("foreign exporter accepted")
	}
	next := first
	next.Sequence, next.Previous, next.RefillBytes = 2, commitment, true
	second, err := next.Frame()
	if err != nil {
		t.Fatal(err)
	}
	if _, duplicate, err := last.CheckNext(second, binding); err != nil || duplicate {
		t.Fatal("next successor", duplicate, err)
	}
	next.Sequence = 3
	skipped, err := next.Frame()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := last.CheckNext(skipped, binding); err == nil {
		t.Fatal("skipped sequence")
	}
}
