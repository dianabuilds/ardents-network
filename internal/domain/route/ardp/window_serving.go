//go:build !join_limits

package ardp

import (
	"encoding/binary"
	"errors"
)

// Serving A keeps the paid parent exchange on lane-zero kind 13 and never
// accepts the isolated kind 17 frame.
func validForwardingCreditShape(_ uint32, size int) bool { return size == 4 }

func validParentWindowShape(_ uint32, _ int) bool { return false }

// ParentWindowFrame returns the serving A lane-zero paid forwarding window.
func ParentWindowFrame() Frame { return ForwardingCredit(0) }

// CheckParentWindow validates the exact serving A parent window frame.
func CheckParentWindow(f Frame) error {
	if f.Kind != KindForwardingCredit || f.Lane != 0 || len(f.Body) != 4 || binary.BigEndian.Uint32(f.Body) != ForwardingWindow {
		return errors.New("route parent window frame invalid")
	}
	return nil
}
