package channel

import (
	"sync"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// Executable accounting model for ADR-0143. A prefix is one physical parent
// pair, never a Node or a logical Connection. Its lock models the atomic
// JOIN, Interior, Entry decision. No authority or physical I/O lives here.
const (
	horizon      = 256 << 10
	minFrame     = ardp.HeaderSize + 1
	pieceLimit   = 16256
	enclosure    = ardp.HeaderSize + transport.TLS13RecordOverhead
	lowWater     = 16 << 20
	increment    = 32 << 20
	roleControls = 64 << 10
	prefixWork   = 2 << 20
	prefixQueues = 3260464
	sideQueues   = 327744
)

// Always indexed in order of the original accounts.
type prices [3]uint64

func roundUp(n, d uint64) uint64 { return (n + d - 1) / d }

// Call only on outstanding amounts in [0,H], never cumulative positions.
func promise(n uint64) prices {
	return prices{n, roundUp(55*n, 17), roundUp(93*n, 17)}
}

func packed(n uint64) prices {
	overhead := roundUp(n, pieceLimit) * enclosure
	return prices{n, n + overhead, n + 2*overhead}
}

func protection() prices {
	h := promise(horizon)
	i := 50 + roundUp(h[1]+roleControls, 32768)
	e := 50 + roundUp(h[2]+roleControls+58*i, 32768)
	return prices{roleControls, roleControls + 2*20*i, roleControls + 2*(58*i+20*e)}
}

type paidAccount struct {
	gross, held, selected, maximum uint64
	funding                        *purchase
	shortage                       bool
}

type paidPrefix struct {
	mu      sync.Mutex
	parents [2]paidAccount
	sealed  bool
	memory  uint64
	changed chan struct{}
}

// Extras include every separately priced sibling. Queue claims remain
// independent of money. Stock work on a different Source stays there.
func newPaidPrefix(interior, entry, extraPaid, extraQueues uint64) *paidPrefix {
	if extraPaid > lowWater-prefixWork-paidControlReserve || extraQueues > 4<<20-prefixQueues {
		return nil
	}
	base := paidControlReserve + prefixWork + extraPaid
	p := &paidPrefix{memory: prefixQueues + extraQueues, changed: make(chan struct{})}
	for i, g := range [2]uint64{interior, entry} {
		if g < base || g > 2*increment {
			return nil
		}
		p.parents[i] = paidAccount{gross: g, held: base, maximum: base}
	}
	return p
}

// Closing one child never seals the original parent generation.
func (p *paidPrefix) seal() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sealed = true
	p.notify()
}

func (p *paidPrefix) notify() {
	close(p.changed)
	p.changed = make(chan struct{})
}

type paidSide struct {
	prefix           *paidPrefix
	path             [3]*paidAccount
	flow             [2]paidDirection
	control          prices
	refillUsed       prices
	sealed, released bool
}

type paidDirection struct {
	position, end uint64
	active        *frameClaim
	converted     prices
}

func (p *paidPrefix) open(gross uint64) *paidSide {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sealed || gross > 2*increment || p.memory+sideQueues > 4<<20 {
		return nil
	}
	s := &paidSide{prefix: p, control: protection()}
	s.path = [3]*paidAccount{{gross: gross, held: paidControlReserve, maximum: paidControlReserve}, &p.parents[0], &p.parents[1]}
	h := promise(horizon)
	for i, a := range s.path {
		if a.maximum+s.control[i]+2*h[i] > min(lowWater, a.gross) {
			return nil
		}
	}
	for i, a := range s.path {
		amount := s.control[i] + 2*h[i]
		a.maximum += amount
		a.held += amount
	}
	for i := range s.flow {
		s.flow[i].end = horizon
	}
	p.memory += sideQueues
	return s
}

// Stop admission now. Only the joined event can discard remaining promises.
// In particular an old completion cannot release a replacement's balance.
func (s *paidSide) stop(joined bool) bool {
	p := s.prefix
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.released {
		return false
	}
	s.sealed = true
	p.notify()
	if !joined || s.flow[0].active != nil || s.flow[1].active != nil {
		return false
	}
	for _, a := range s.path {
		if a.funding != nil && a.funding.side == s {
			return false
		}
	}
	h, k := promise(horizon), protection()
	for i, a := range s.path {
		for _, d := range s.flow {
			a.held -= promise(d.end - d.position)[i] - d.converted[i]
		}
		a.held -= s.control[i]
		a.maximum -= k[i] + 2*h[i]
	}
	p.memory -= sideQueues
	s.released = true
	return true
}

type frameClaim struct {
	side      *paidSide
	direction int
	price     prices
	posted    [3]bool
}

// Reserve one whole frame against the existing promise. Keep even packing
// slack unavailable until the last enclosing charge is known. Direction 1
// models validation of a complete input, never a short transport read.
func (s *paidSide) selectFrame(direction int, body, grant uint64) *frameClaim {
	s.prefix.mu.Lock()
	defer s.prefix.mu.Unlock()
	d := &s.flow[direction]
	if s.prefix.sealed || s.sealed || d.active != nil || body == 0 || body > ardp.MaximumJoinBytes ||
		grant > d.end || grant < d.position || grant-d.position < body+ardp.HeaderSize {
		return nil
	}
	f := &frameClaim{side: s, direction: direction, price: packed(body + ardp.HeaderSize)}
	d.active = f
	if direction == 0 {
		for i, a := range s.path {
			a.selected += f.price[i]
		}
	}
	return f
}

// Each physical owner converts its share exactly once. A started frame
// cannot be cancelled as unstarted. Keep C fixed until complete settlement.
func (f *frameClaim) post(level int) bool {
	s := f.side
	s.prefix.mu.Lock()
	defer s.prefix.mu.Unlock()
	d := &s.flow[f.direction]
	if d.active != f || f.posted[level] {
		return false
	}
	a, n := s.path[level], f.price[level]
	a.gross -= n
	a.held -= n
	if f.direction == 0 {
		a.selected -= n
	}
	f.posted[level] = true
	if f.posted == [3]bool{true, true, true} {
		before := promise(d.end - d.position)
		d.position += f.price[0]
		for i, after := range promise(d.end - d.position) {
			s.path[i].held -= before[i] - after - f.price[i]
		}
		d.active = nil
	}
	s.prefix.notify()
	return true
}

// A proven unstarted selection restores the promise. On ambiguous I/O
// retain the actual debits and all unresolved coverage through join.
func (f *frameClaim) cancel(joined bool) bool {
	s := f.side
	s.prefix.mu.Lock()
	defer s.prefix.mu.Unlock()
	d := &s.flow[f.direction]
	if d.active != f {
		return false
	}
	if f.posted != [3]bool{} {
		s.sealed = true
		s.prefix.notify()
		if !joined {
			return false
		}
		// Retirement subtracts the entire original range, including the
		// portion already converted. Exclude the posted part from that return.
		for i, posted := range f.posted {
			if posted {
				d.converted[i] = f.price[i]
			}
		}
	}
	if f.direction == 0 {
		for i, a := range s.path {
			if !f.posted[i] {
				a.selected -= f.price[i]
			}
		}
	}
	d.active = nil
	s.prefix.notify()
	return true
}
