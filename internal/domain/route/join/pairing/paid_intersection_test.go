package pairing

import (
	"math"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// One pair-lock state machine. Components are the two offers and two
// independently funded Rendezvous ends, all in this direction's units.
const (
	fullCover  = 256 << 10
	leastFrame = ardp.HeaderSize + 1
)

type intersection struct {
	ingress, forwarded         uint64
	sendOffer, receiveOffer    uint64
	incoming, outgoing         uint64
	grant, delivered           uint64
	demand, requested, relayed bool
}

type fundedPair struct {
	flow     [2]intersection
	gross    [2]uint64
	feedback [2]uint64
	sealed   bool
}

// A fixture can start at a partially restored horizon. Initial admission
// always starts at H. Both dedicated accounts keep their own K and floor.
func newFundedPair(first, second uint64) *fundedPair {
	const minimum = 2*fullCover + 65536 + 16384
	if min(first, second) < minimum || max(first, second) > 64<<20 {
		return nil
	}
	p := &fundedPair{gross: [2]uint64{first, second}}
	for i := range p.flow {
		p.flow[i] = intersection{sendOffer: fullCover, receiveOffer: fullCover,
			incoming: fullCover, outgoing: fullCover, grant: fullCover, delivered: fullCover}
	}
	return p
}

// Keep outstanding egress fully covered even before the other pump runs.
func (p *fundedPair) held(side int) uint64 {
	in, out := p.flow[side], p.flow[1-side]
	return 16384 + 65536 - p.feedback[side] + (in.incoming - in.ingress) + (out.outgoing - out.forwarded)
}

func (p *fundedPair) charge(side int, n uint64) bool {
	if p.sealed || p.feedback[side]+n > 8192 {
		p.sealed = true
		return false
	}
	p.feedback[side] += n
	p.gross[side] -= n
	return true
}

func (p *fundedPair) offer(side int, send, receive uint64) bool {
	in, out := &p.flow[side], &p.flow[1-side]
	if p.sealed || send > in.ingress && send-in.ingress > fullCover ||
		receive > out.forwarded && receive-out.forwarded > fullCover ||
		send < in.sendOffer && receive > out.receiveOffer ||
		send > in.sendOffer && receive < out.receiveOffer {
		p.sealed = true
		return false
	}
	if !p.charge(side, 32) {
		return false
	}
	in.sendOffer = max(in.sendOffer, send)
	out.receiveOffer = max(out.receiveOffer, receive)
	return true
}

// Called after both local checks, including definitive shortage for a
// partial increase. Take both increments or neither under the pair lock.
func (p *fundedPair) cover(dir int, in, out uint64) bool {
	d := &p.flow[dir]
	if p.sealed || in < d.incoming || out < d.outgoing ||
		in-d.ingress > fullCover || out-d.forwarded > fullCover ||
		in-d.incoming > p.gross[dir]-p.held(dir) ||
		out-d.outgoing > p.gross[1-dir]-p.held(1-dir) {
		return false
	}
	d.incoming, d.outgoing = in, out
	return true
}

func (d *intersection) minimum() uint64 {
	return min(d.sendOffer, d.receiveOffer, d.incoming, d.outgoing)
}

// X starts at most one round before the next complete frame. Remember
// started requests even if an already exposed grant crosses the round.
func (p *fundedPair) request(dir int) bool {
	d := &p.flow[dir]
	if p.sealed || d.requested || d.delivered-d.ingress >= leastFrame {
		return false
	}
	if d.ingress > math.MaxUint64-leastFrame || !p.charge(dir, 16) {
		p.sealed = true
		return false
	}
	d.demand, d.requested = true, true
	return true
}

// Grant selection uses local exposure only. It never waits for peer receipt.
// Re-evaluate after every input, grant, settlement or funding event. The
// two local deficiencies are independent. Relay to Y once, in order,
// even when another component sets the current minimum.
func (p *fundedPair) progress(dir int) (wakeIn, wakeOut bool, grant uint64) {
	d := &p.flow[dir]
	if p.sealed || d.ingress > math.MaxUint64-leastFrame {
		return false, false, 0
	}
	target := d.ingress + leastFrame
	if d.demand {
		wakeIn, wakeOut = d.incoming < target, d.outgoing < target
		if d.receiveOffer < target && !d.relayed && d.ingress == d.forwarded {
			if !p.charge(1-dir, 16) {
				return false, false, 0
			}
			d.relayed = true
		}
	}
	if end := d.minimum(); end >= target && end > d.grant {
		if !p.charge(dir, 24) {
			return false, false, 0
		}
		d.grant = end
		return wakeIn, wakeOut, end
	}
	return wakeIn, wakeOut, 0
}

func (p *fundedPair) deliver(dir int, end uint64) bool {
	d := &p.flow[dir]
	if p.sealed || end != d.grant || end <= d.delivered {
		return false
	}
	d.delivered = end
	if end-d.ingress >= leastFrame {
		d.demand = false
	}
	return true
}

func (d *intersection) body() uint64 {
	if d.delivered-d.ingress < leastFrame {
		return 0
	}
	return min(ardp.MaximumJoinBytes, d.delivered-d.ingress-ardp.HeaderSize)
}

func (p *fundedPair) frame(dir int, n uint64) bool {
	d := &p.flow[dir]
	if p.sealed || d.demand || n == 0 || n > d.body() || d.ingress != d.forwarded {
		return false
	}
	d.ingress += ardp.HeaderSize + n
	p.gross[dir] -= ardp.HeaderSize + n
	d.requested, d.relayed = false, false
	return true
}

func (p *fundedPair) forward(dir int) bool {
	d := &p.flow[dir]
	if p.sealed || d.ingress == d.forwarded {
		return false
	}
	p.gross[1-dir] -= d.ingress - d.forwarded
	d.forwarded = d.ingress
	return true
}
