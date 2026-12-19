//go:build join_limits

package channel

import (
	"io"
	"net"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// RelayFrom must not fall back to stream forwarding if either leg
// requires framed input. Both limits come from the original local OPEN.
func (l *Lane) relayBodies(source io.Reader) (bool, error) {
	src, _ := source.(*Lane)
	if !l.relay.enabled() && (src == nil || !src.relay.enabled()) {
		return false, nil
	}
	if src == nil || src == l || src.relay.limit != l.relay.limit {
		return true, errJoinFrame
	}
	src.s.mu.Lock()
	if src.relay.retired || src.relay.claimed {
		src.s.mu.Unlock()
		return true, errJoinFrame
	}
	src.relay.claimed, src.relay.copying = true, true
	src.s.mu.Unlock()
	defer func() {
		src.s.mu.Lock()
		src.relay.copying = false
		if src.relay.retired {
			src.relay.retire(src.s)
		}
		src.s.mu.Unlock()
	}()
	buffer := forwardCopyBuffers.Get().(*[]byte)
	defer forwardCopyBuffers.Put(buffer)
	staging := *buffer
	for {
		n, err := src.read(staging[ardp.HeaderSize:], nil, nil, true)
		if err == io.EOF {
			return true, nil
		}
		if err != nil {
			return true, err
		}
		if err := l.writeRelayBody(staging[:ardp.HeaderSize+n]); err != nil {
			return true, err
		}
	}
}

// The sole consumer obtained a complete authenticated body and its exact
// extent together under the source lock. No caller supplies a wire length.
func (l *Lane) writeRelayBody(raw []byte) error {
	body := raw[ardp.HeaderSize:]
	n := len(body)
	if n == 0 || n > l.relay.limit || n > l.RecordWriteLimit() {
		return errJoinFrame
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
