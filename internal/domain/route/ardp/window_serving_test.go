//go:build !join_limits

package ardp

import (
	"bytes"
	"testing"
)

// Serving A keeps lane-zero kind 13 with the exact window value and refuses
// the isolated kind 17 frame. This is the independent A byte oracle.
func TestParentWindowServingOracle(t *testing.T) {
	frame := ParentWindowFrame()
	if frame.Kind != KindForwardingCredit || frame.Lane != 0 || !bytes.Equal(frame.Body, []byte{0x00, 0x18, 0x00, 0x00}) {
		t.Fatalf("serving parent window changed: %+v", frame)
	}
	if err := CheckParentWindow(frame); err != nil {
		t.Fatal(err)
	}
	want := append([]byte{'A', 'R', 'D', 'P', 0, 3, KindForwardingCredit, 0, 0, 0, 0, 0, 0, 0, 0, 4}, 0, 0x18, 0, 0)
	raw, err := EncodeFrame(frame)
	if err != nil || !bytes.Equal(raw, want) {
		t.Fatalf("serving parent window bytes changed: %x, %v", raw, err)
	}
	if err := CheckParentWindow(Frame{Kind: KindParentWindow, Body: frame.Body}); err == nil {
		t.Fatal("serving A accepted isolated kind 17")
	}
	if ValidFrame(Frame{Kind: KindParentWindow, Lane: 0, Body: frame.Body}) {
		t.Fatal("serving A validated isolated kind 17")
	}
	if _, err := ReadFrame(bytes.NewReader(append([]byte{'A', 'R', 'D', 'P', 0, 3, KindParentWindow, 0, 0, 0, 0, 0, 0, 0, 0, 4}, 0, 0x18, 0, 0))); err == nil {
		t.Fatal("serving A decoded isolated kind 17")
	}
	if err := CheckParentWindow(Frame{Kind: KindForwardingCredit, Lane: 0, Body: []byte{0, 0x18, 0, 1}}); err == nil {
		t.Fatal("serving A accepted a wrong window value")
	}
}
