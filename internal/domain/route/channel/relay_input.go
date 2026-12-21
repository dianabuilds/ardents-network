//go:build join_limits

package channel

import (
	"math/bits"
	"net"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// One end bit per possible queued byte covers even a window of single-byte
// bodies. Positions belong to the logical FIFO, independent of ring wrap
// and of a later transfer from the base queue to a funded window.
type relayInput struct {
	limit                     int // immutable after child allocation
	ends                      []uint64
	head                      int
	claimed, copying, retired bool
}

const relayStaging = ardp.HeaderSize + ardp.MaximumBodySize

type relayProfile struct {
	enabled bool
	limit   int
}

func prepareRelay(enabled bool, conn net.Conn) relayProfile {
	if !enabled {
		return relayProfile{}
	}
	// Immutable projection outside Session.mu.
	return relayProfile{true, transport.TLSWriteLimit(conn) - ardp.HeaderSize}
}

// Reserve the index and the existing copy buffer before an incoming
// handler or outgoing OPEN can expose implicit credit. Ordinary payload
// and the serialized output turn retain their separate queue charges.
func (s *Session) reserveRelayLocked(body []byte) (relayInput, bool) {
	if !s.relay.enabled {
		return relayInput{}, true
	}
	var opened ardp.Open
	restricted := false
	if s.nodeCarrier {
		envelope, err := ardp.DecodeNodeOpen(body)
		if err != nil {
			return relayInput{}, false
		}
		opened = envelope.Recipient
		restricted = envelope.Restriction != ardp.OrdinaryChild
	} else {
		var err error
		opened, err = ardp.DecodeOpen(body)
		if err != nil {
			return relayInput{}, false
		}
	}
	if restricted || s.restrictedBootstrap {
		return relayInput{}, true
	}
	limit := joinPiece + joinOverhead - ardp.HeaderSize
	switch ardp.Purpose(opened.Purpose) {
	case ardp.PurposeForwarding:
		limit += joinOverhead
	case ardp.PurposeDataJoin:
	case ardp.PurposeIssuer, ardp.PurposeReachability,
		ardp.PurposeSubmission, ardp.PurposeAuthorization:
	default:
		return relayInput{}, true
	}
	window := Window
	if s.forwardingReceive != nil {
		window = ardp.ForwardingWindow
	}
	charge := uint64(window/8) + relayStaging
	if s.relay.limit < limit || s.queued+s.outbound+charge > 4<<20 || !s.queues.reserve(charge) {
		return relayInput{}, false
	}
	s.queued += charge
	return relayInput{limit: limit, ends: make([]uint64, window/64)}, true
}

func (r *relayInput) enabled() bool   { return r.limit != 0 }
func (r *relayInput) fits(n int) bool { return !r.enabled() || n <= r.limit }

// Called only after the complete validated body enters the lane queue.
func (r *relayInput) publish(queued int) {
	if r.enabled() {
		last := (r.head + queued - 1) % (64 * len(r.ends))
		r.ends[last/64] |= uint64(1) << (last % 64)
	}
}

// Under Session.mu consume exactly one end marker with the same bytes.
// A missing or out-of-range marker can never turn into a short output.
func (r *relayInput) take(queued, width int) int {
	if !r.enabled() {
		return width
	}
	n := min(queued, width, r.limit)
	for pos, skipped := r.head, 0; skipped < n; {
		offset := pos % 64
		word := r.ends[pos/64] >> offset
		if word != 0 {
			delta := bits.TrailingZeros64(word)
			size := skipped + delta + 1
			if size > n {
				return 0
			}
			r.ends[pos/64] &^= uint64(1) << (offset + delta)
			r.head = (r.head + size) % (64 * len(r.ends))
			return size
		}
		skipped += 64 - offset
		pos = (pos + 64 - offset) % (64 * len(r.ends))
	}
	return 0
}

// A pooled Carrier may retire while its borrower still writes the body
// on the other leg. The second of retirement and copy return releases it.
func (r *relayInput) retire(s *Session) {
	r.retired = true
	if r.copying || r.ends == nil {
		return
	}
	charge := uint64(len(r.ends)*8) + relayStaging
	r.ends = nil
	s.queued -= charge
	s.queues.release(charge)
}
