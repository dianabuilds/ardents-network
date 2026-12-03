package ardp_test

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func TestJoinRequestMatchesIndependentWire(t *testing.T) {
	// Protocol oracle: operation, local nonce, secret, side, context, u64
	// deadline, version 2, 768 KiB receive credit and zero padding.
	prefix, err := hex.DecodeString("05" + strings.Repeat("11", 32) + strings.Repeat("22", 32) + "02" + strings.Repeat("33", 32) + "000000007123456702000c0000")
	if err != nil {
		t.Fatal(err)
	}
	wire := append(prefix, make([]byte, 3985)...)
	var nonce, secret, context [32]byte
	copy(nonce[:], bytes.Repeat([]byte{0x11}, 32))
	copy(secret[:], bytes.Repeat([]byte{0x22}, 32))
	copy(context[:], bytes.Repeat([]byte{0x33}, 32))
	want := ardp.JoinRequest{Nonce: nonce, Secret: secret, Side: 2, Context: context, Deadline: time.Unix(0x71234567, 0).UTC(), ReceiveCredit: 768 << 10}
	got, err := ardp.DecodeJoinRequest(wire)
	if err != nil || got != want {
		t.Fatal("independent JOIN request refused or changed", err)
	}
	encoded, err := ardp.EncodeJoinRequest(want)
	if err != nil || !bytes.Equal(encoded, wire) {
		t.Fatal("JOIN output differs from canonical bytes", err)
	}
}

func TestJoinResultBindsVersionAndBothWindowsToLocalNonce(t *testing.T) {
	var nonce [32]byte
	nonce[0], nonce[31] = 0x41, 0x99
	for status := uint8(0); status <= 4; status++ {
		wire := make([]byte, 16384)
		wire[0], wire[31], wire[32], wire[33] = 0x41, 0x99, status, 2
		want := ardp.JoinResult{Status: status}
		if status == 0 {
			wire[35], wire[39] = 12, 2
			want.SendCredit, want.ReceiveCredit = 768<<10, 128<<10
		}
		encoded, err := ardp.EncodeJoinResult(nonce, want)
		if err != nil || !bytes.Equal(encoded, wire) {
			t.Fatal("JOIN RESULT differs from the independent wire", err)
		}
		actual, err := ardp.DecodeJoinResult(wire, nonce)
		if err != nil || actual != want {
			t.Fatal("independent RESULT refused", err)
		}
		previous := bytes.Clone(wire)
		previous[33] = 1
		if _, err := ardp.DecodeJoinResult(previous, nonce); err == nil {
			t.Fatal("accepted a version 1 result")
		}
		for _, offset := range []int{0, 31, 33, 34, 35, 39, 42, 16383} {
			altered := bytes.Clone(wire)
			altered[offset] ^= 1
			if _, err := ardp.DecodeJoinResult(altered, nonce); err == nil {
				t.Fatalf("accepted wrong nonce, payload length or padding at %d", offset)
			}
		}
	}
	if _, err := ardp.EncodeJoinResult(nonce, ardp.JoinResult{Status: 5}); err == nil {
		t.Fatal("unknown result status accepted")
	}
}

func TestJoinRequestRejectsMalformedAndConcatenatedOperations(t *testing.T) {
	// Sparse literal fields keep the decoder checks independent of its encoder.
	wire := make([]byte, 4096)
	wire[0], wire[1], wire[33], wire[65], wire[66], wire[105] = 5, 1, 2, 1, 3, 1
	wire[106], wire[108] = 2, 1
	if _, err := ardp.DecodeJoinRequest(wire); err != nil {
		t.Fatal("valid independent control", err)
	}
	for name, change := range map[string]func([]byte) []byte{
		"short":            func(b []byte) []byte { return b[:4095] },
		"concatenated":     func(b []byte) []byte { return append(b, b...) },
		"wrong-operation":  func(b []byte) []byte { b[0] = 4; return b },
		"zero-nonce":       func(b []byte) []byte { b[1] = 0; return b },
		"zero-secret":      func(b []byte) []byte { b[33] = 0; return b },
		"zero-context":     func(b []byte) []byte { b[66] = 0; return b },
		"zero-side":        func(b []byte) []byte { b[65] = 0; return b },
		"unknown-side":     func(b []byte) []byte { b[65] = 3; return b },
		"zero-deadline":    func(b []byte) []byte { b[105] = 0; return b },
		"overflow":         func(b []byte) []byte { b[98] = 0x80; return b },
		"legacy-version":   func(b []byte) []byte { clear(b[106:111]); return b },
		"previous-version": func(b []byte) []byte { b[106] = 1; return b },
		"future-version":   func(b []byte) []byte { b[106] = 3; return b },
		"invalid-credit":   func(b []byte) []byte { b[108] = 3; return b },
		"padding-first":    func(b []byte) []byte { b[111] = 1; return b },
		"padding-last":     func(b []byte) []byte { b[4095] = 1; return b },
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ardp.DecodeJoinRequest(change(bytes.Clone(wire))); err == nil {
				t.Fatal("invalid JOIN accepted")
			}
		})
	}
	request, err := ardp.DecodeJoinRequest(wire)
	if err != nil {
		t.Fatal(err)
	}
	request.Deadline = request.Deadline.Add(time.Nanosecond)
	if _, err := ardp.EncodeJoinRequest(request); err == nil {
		t.Fatal("fractional deadline silently rounded")
	}
}
