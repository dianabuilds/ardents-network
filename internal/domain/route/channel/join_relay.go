//go:build join_limits

package channel

import (
	"io"
	"net"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// RelayJoinBody takes one verified Forwarding body length and the caller's
// charged staging. Never infer a boundary from Read, or consume part of the
// next body. Purpose is the local OPEN purpose, not a path identifier.
func (l *Lane) RelayJoinBody(source io.Reader, n int, purpose ardp.Purpose, staging []byte) error {
	limit := joinPiece + joinOverhead - ardp.HeaderSize
	switch purpose {
	case ardp.PurposeForwarding:
		limit += joinOverhead
	case ardp.PurposeDataJoin:
	default:
		return errJoinFrame
	}
	if source == nil || n < 1 || n > limit || n > l.RecordWriteLimit() || n > len(staging)-ardp.HeaderSize {
		return errJoinFrame
	}
	raw := staging[:ardp.HeaderSize+n]
	body := raw[ardp.HeaderSize:]
	if _, err := io.ReadFull(source, body); err != nil {
		return err
	}
	if err := ardp.EncodeBytesInPlace(raw, l.id, false); err != nil {
		return err
	}

	// Serialize this lane only. Wait for the entire grant before asking
	// the Session for a turn. Physical admission checks the credit again.
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	var timer laneTimer
	defer timer.stop()
	for {
		l.s.mu.Lock()
		if l.closed || l.outputEOF || l.s.stopped {
			l.s.mu.Unlock()
			return net.ErrClosed
		}
		if int(l.credit) >= n {
			l.s.mu.Unlock()
			return l.s.writeFrame(l, ardp.Frame{Kind: ardp.KindBytes, Lane: l.id, Body: body}, false, raw, false, nil)
		}
		w, end := l.notifyLocked(), l.writeEnd
		l.s.mu.Unlock()
		err := waitLane(w.ch, end, &timer)
		l.s.mu.Lock()
		l.forgetLocked(w)
		l.s.mu.Unlock()
		if err != nil {
			return err
		}
	}
}
