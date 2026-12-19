//go:build join_limits

package channel

import (
	"math"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// JoinCover is one dedicated account after both initial ends are reserved.
// The holder and each Rendezvous leg own separate copies under their own
// serialization. The two positions are local send and receive respectively.
// The local pipe profile has no Stock provider or lower paid transports.
type JoinCover struct {
	Position, End [2]uint64
	Protected     uint64
	feedback      [4]uint8
}

// Remaining is the unconsumed promise for one direction.
func (a *JoinCover) Remaining(i int) uint64 { return a.End[i] - a.Position[i] }

// Restore keeps covered work usable below the full admission bound. This
// finite profile has no further rights. Only a blocked frontier permits
// using the last free bytes after the definitive local shortage.
func (a *JoinCover) Restore(i int, gross uint64, blocked bool) error {
	left := a.Remaining(i)
	if left > joinRefresh {
		return nil
	}
	held := a.Remaining(0) + a.Remaining(1) + a.Protected
	if held > gross || a.Position[i] > math.MaxUint64-joinWindow {
		return ErrJoinCapacity
	}
	increase := uint64(joinWindow) - left
	if gross < 2*joinWindow+joinControl+paidControlReserve {
		if !blocked || left >= joinMinimum {
			return nil
		}
		// A full extension requires full admission, even on shortage.
		increase = min(increase-1, gross-held)
		if left+increase < joinMinimum {
			return ErrJoinCapacity
		}
	}
	if increase > gross-held {
		return ErrJoinCapacity
	}
	a.End[i] += increase
	return nil
}

// Control converts prepaid control to a debit outside both positions.
// Never recycle a slot merely because a local write completed.
func (a *JoinCover) Control(kind uint8, size uint64, output bool) error {
	if a.Protected < paidControlReserve+size {
		return ErrJoinCapacity
	}
	if kind >= ardp.KindJoinOffer && kind <= ardp.KindJoinDemand {
		slot := kind - ardp.KindJoinOffer
		if kind == ardp.KindJoinDemand && output {
			slot++
		}
		n := &a.feedback[slot]
		if *n >= 12 {
			return ErrJoinCapacity
		}
		*n++
	}
	a.Protected -= size
	return nil
}
