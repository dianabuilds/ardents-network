package channel

import (
	"math"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// The model starts after authentication. One physical purchase belongs to
// the account at its starting depth. A JOIN account stays private.
// Interior and Entry are shared.
type purchase struct {
	side  *paidSide
	depth int
}

// Only a definite refusal before presentation can leave covered work
// usable. A pending or already installed result cannot turn into shortage.
func (s *paidSide) refuse(depth int) bool {
	p := s.prefix
	p.mu.Lock()
	defer p.mu.Unlock()
	a := s.path[depth]
	if p.sealed || s.sealed || a.funding != nil || a.shortage || a.gross-a.selected >= lowWater {
		return false
	}
	a.shortage = true
	p.notify()
	return true
}

// Both flights draw on the separate refill/close partition. The model
// covers one exchange per account before the next control reservation.
func (s *paidSide) refill(depth int) *purchase {
	p := s.prefix
	p.mu.Lock()
	defer p.mu.Unlock()
	a := s.path[depth]
	if p.sealed || s.sealed || a.shortage || a.funding != nil || a.gross-a.selected >= lowWater ||
		a.gross <= 371 || a.gross-371 > increment {
		return nil
	}
	admit, accept := packed(371), packed(21)
	for i := depth; i < len(s.path); i++ {
		if s.refillUsed[i]+admit[i-depth]+accept[i-depth] > 8192 {
			return nil
		}
	}
	for i := depth; i < len(s.path); i++ {
		s.refillUsed[i] += admit[i-depth] + accept[i-depth]
		s.chargeControl(i, admit[i-depth])
	}
	a.funding = &purchase{s, depth}
	p.notify()
	return a.funding
}

func (s *paidSide) chargeControl(i int, n uint64) {
	a := s.path[i]
	a.gross -= n
	a.held -= n
	s.control[i] -= n
}

// A valid ACCEPT installs exactly one increment, preserving all debits
// since presentation. A sealed attempt can only settle its original costs.
func (r *purchase) accept() bool {
	s := r.side
	p := s.prefix
	p.mu.Lock()
	defer p.mu.Unlock()
	a := s.path[r.depth]
	if a.funding != r {
		return false
	}
	response := packed(21)
	for i := r.depth; i < len(s.path); i++ {
		s.chargeControl(i, response[i-r.depth])
	}
	a.funding = nil
	p.notify()
	// The initiating side supplies the protected reply slot through
	// settlement. Only the original account owns the increment.
	if p.sealed || (r.depth == 0 && s.sealed) {
		return false
	}
	a.gross += increment
	return true
}

type restoration uint8

const (
	unchanged restoration = iota
	extended
	waiting
	needsFunding
	exhausted
	retired
)

// Recheck and subscribe in one turn. A nil channel means there is no
// future event to wait for. Definite pre-presentation shortage is sticky.
func (s *paidSide) restore(direction int, blocked bool) (restoration, <-chan struct{}) {
	p := s.prefix
	p.mu.Lock()
	defer p.mu.Unlock()
	d := &s.flow[direction]
	if p.sealed || s.sealed {
		return retired, nil
	}
	if d.active != nil {
		return waiting, p.changed
	}
	left := d.end - d.position
	if left > horizon/2 {
		return unchanged, nil
	}
	if d.position > math.MaxUint64-horizon {
		s.sealed = true
		p.notify()
		return retired, nil
	}
	target := uint64(horizon)
	for depth := len(s.path) - 1; depth >= 0; depth-- {
		a := s.path[depth]
		if a.gross >= a.maximum {
			continue
		}
		if !a.shortage && a.funding == nil {
			return needsFunding, nil
		}
		if a.funding != nil {
			return waiting, p.changed
		}
		if !blocked || left >= minFrame {
			return unchanged, nil
		}
		target = horizon - 1
	}
	before := promise(left)
	// Every control and CREDIT batch for H remains prepaid, including the
	// final refusal. Invert the rounded prices against the actual free sums.
	for i, a := range s.path {
		capacity := before[i] + a.gross - a.held
		target = min(target, capacity*17/(17+uint64(i)*enclosure))
	}
	if target < minFrame {
		return exhausted, nil
	}
	for i, n := range promise(target) {
		s.path[i].held += n - before[i]
	}
	d.end = d.position + target
	p.notify()
	return extended, nil
}

// A paid one-operation exchange has independent counters for each direction.
// Returning Forwarding CREDIT cannot reset either lifetime counter.
type operationFlight struct{ ciphertext, fragments uint64 }

func (f *operationFlight) include(n uint64) bool {
	if n == 0 || n > pieceLimit+transport.TLS13RecordOverhead || f.fragments >= 64 || n > 32768-f.ciphertext {
		return false
	}
	f.ciphertext += n
	f.fragments++
	return true
}
