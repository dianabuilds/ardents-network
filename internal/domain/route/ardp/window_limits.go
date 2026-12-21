//go:build join_limits

package ardp

import (
	"encoding/binary"
	"errors"
)

// Isolated S keeps kind 13 only for an eligible child grant. Lane-zero
// window offers and echoes use kind 17 with the same exact window value.
func validForwardingCreditShape(lane uint32, size int) bool {
	return lane != 0 && size == 4
}

func validParentWindowShape(lane uint32, size int) bool {
	return lane == 0 && size == 4
}

// ParentWindowFrame returns the isolated S lane-zero paid forwarding window.
// The same frame is the Node Carrier edition exchange before its first OPEN.
func ParentWindowFrame() Frame {
	return Frame{Kind: KindParentWindow, Lane: 0, Body: binary.BigEndian.AppendUint32(nil, ForwardingWindow)}
}

// CheckParentWindow validates the exact isolated S parent window frame.
func CheckParentWindow(f Frame) error {
	if f.Kind != KindParentWindow || f.Lane != 0 || len(f.Body) != 4 || binary.BigEndian.Uint32(f.Body) != ForwardingWindow {
		return errors.New("route parent window frame invalid")
	}
	return nil
}
