package transfer

import (
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// CheckReplacement verifies the peer's retained ranges without changing active
// bytes. The independent original authority checks belong to the Connection.
func (s *State) CheckReplacement(generation uint64, peer wire.Continuity) error {
	return errors.Join(s.send.checkReplacement(generation, peer.ReceiveNext),
		s.receive.checkReplacement(generation, peer.SendBase, peer.SendEnd))
}

// CanReplace reports whether the current ledgers agree on their generation and
// have returned all Data and Terminal write tickets.
func (s *State) CanReplace() bool {
	return s.send.active == nil && s.terminal.active == nil && s.SameGeneration()
}

// SameGeneration reports the coherent identity used to plan Continuity.
func (s *State) SameGeneration() bool {
	return s.send.generation == s.receive.generation && s.send.generation == s.terminal.generation
}

// Replacement holds the proposed next generation. All calls happen during a
// single Stream mutex hold after the original physical record actors join.
type Replacement struct {
	owner    *State
	send     *sendLedger
	receive  *receiveLedger
	terminal *terminalExchange
}

// PrepareReplacement stages cursors for the joined Attachment. The replay and
// receive windows stay owned by the Stream. The caller must finish the same
// recovery ticket before installing the cursors within this mutex hold.
func (s *State) PrepareReplacement(generation uint64, peer wire.Continuity) (*Replacement, error) {
	if !s.CanReplace() {
		return nil, ErrIntegrity
	}
	send, sendErr := s.send.prepareReplacement(generation, peer.ReceiveNext)
	receive, terminal := *s.receive, *s.terminal
	if err := errors.Join(sendErr, receive.replace(generation, peer.SendBase, peer.SendEnd), terminal.replace(generation)); err != nil {
		return nil, err
	}
	return &Replacement{s, send, &receive, &terminal}, nil
}

// Commit installs the complete candidate under the unchanged original Stream lock.
func (p *Replacement) Commit() {
	if p.owner == nil {
		return
	}
	p.owner.send.finishReplacement(p.send)
	p.owner.send, p.owner.receive, p.owner.terminal = p.send, p.receive, p.terminal
	p.owner.ackWritten = p.owner.ackSerial
	p.owner.acknowledged = p.receive.next
	p.owner.lastWasDataACK = false
	*p = Replacement{}
}

// Discard drops the staged cursors and returns the borrowed window references.
func (p *Replacement) Discard() {
	*p = Replacement{}
}
