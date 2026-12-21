//go:build join_limits

package ardp

import (
	"bytes"
	"encoding/hex"
	"testing"
)

// Isolated S replaces lane-zero kind 13 by kind 17 with the exact big-endian
// u32 1,572,864 and keeps kind 13 only for a non-zero child lane grant.
func TestJoinLimitParentWindowCanonicalBytes(t *testing.T) {
	frame := ParentWindowFrame()
	if frame.Kind != KindParentWindow || frame.Lane != 0 || len(frame.Body) != 4 {
		t.Fatalf("isolated parent window shape: %+v", frame)
	}
	oracle, err := hex.DecodeString("4152445000031100000000000000000400180000")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := EncodeFrame(frame)
	if err != nil || !bytes.Equal(raw, oracle) {
		t.Fatalf("isolated parent window bytes: %x, %v", raw, err)
	}
	decoded, err := ReadFrame(bytes.NewReader(oracle))
	if err != nil || decoded.Kind != KindParentWindow || decoded.Lane != 0 || !bytes.Equal(decoded.Body, []byte{0x00, 0x18, 0x00, 0x00}) {
		t.Fatalf("isolated parent window decode: %+v, %v", decoded, err)
	}
	if err := CheckParentWindow(frame); err != nil {
		t.Fatal(err)
	}
	if err := CheckParentWindow(ForwardingCredit(0)); err == nil {
		t.Fatal("isolated S accepted lane-zero kind 13")
	}
	if ValidFrame(ForwardingCredit(0)) {
		t.Fatal("isolated S validated lane-zero kind 13")
	}
	if _, err := EncodeFrame(ForwardingCredit(0)); err == nil {
		t.Fatal("isolated S encoded lane-zero kind 13")
	}
	child := ForwardingCredit(3)
	if !ValidFrame(child) || child.Kind != KindForwardingCredit || child.Lane != 3 {
		t.Fatal("isolated S refused the eligible child kind 13 grant")
	}
	if _, err := EncodeFrame(child); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Frame{
		{Kind: KindParentWindow, Lane: 0, Body: []byte{0, 0x18, 0, 1}},
		{Kind: KindParentWindow, Lane: 1, Body: []byte{0, 0x18, 0, 0}},
		{Kind: KindParentWindow, Lane: 0, Body: []byte{0, 0x18, 0}},
		{Kind: KindForwardingCredit, Lane: 1, Body: []byte{0, 0x18, 0, 1}},
		{Kind: KindForwardingCredit, Lane: 0, Body: []byte{0, 0x18, 0, 0}},
	} {
		if ValidFrame(bad) {
			t.Fatalf("isolated S validated invalid window frame %+v", bad)
		}
	}
	for _, bad := range []Frame{
		{Kind: KindParentWindow, Lane: 0, Body: []byte{0, 0x18, 0, 1}},
		{Kind: KindParentWindow, Lane: 1, Body: []byte{0, 0x18, 0, 0}},
		{Kind: KindParentWindow, Lane: 0, Body: []byte{0, 0x18, 0}},
		{Kind: KindForwardingCredit, Lane: 0, Body: []byte{0, 0x18, 0, 0}},
	} {
		if err := CheckParentWindow(bad); err == nil {
			t.Fatalf("isolated S accepted invalid parent window %+v", bad)
		}
	}
	for _, raw := range []string{
		"4152445000030d00000000000000000400180000", // lane-zero kind 13
		"4152445000031100000000000000000400180001", // wrong value
		"4152445000031100000000010000000400180000", // child lane kind 17
		"4152445000030900000000000000000100",       // unrelated shape
	} {
		wire, err := hex.DecodeString(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ReadFrame(bytes.NewReader(wire)); err == nil {
			t.Fatalf("isolated S decoded forbidden window frame %s", raw)
		}
	}
}
