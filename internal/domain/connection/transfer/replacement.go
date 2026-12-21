package transfer

import (
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// ConfirmsInstallation checks the first post-commit record against the exact
// generation and offset the peer authenticated during Continuity.
func ConfirmsInstallation(ack *wire.Acknowledgement, generation, receiveNext uint64) bool {
	return ack != nil && ack.AttachmentGeneration == generation && ack.Offset == receiveNext &&
		!ack.Terminal && !ack.TerminalConfirmation
}

// InstallReplacement commits the ticket and both byte ledgers under the
// stream lock. The Publisher requires the Reader's post-installation ACK
// before it can emit its own ACK or any bytes on this generation.
func (s *State) InstallReplacement(episode *RecoveryEpisode, ticket *RecoveryTicket, peer wire.Continuity, readerACK *wire.Acknowledgement) error {
	if episode == nil || !episode.Owns(ticket) || episode.generation != s.Generation() || peer.AttachmentGeneration != ticket.Generation() {
		return ErrIntegrity
	}
	switch peer.Role {
	case wire.RoleInitiator:
		if !ConfirmsInstallation(readerACK, ticket.Generation(), peer.ReceiveNext) {
			return ErrIntegrity
		}
	case wire.RolePublisher:
		if readerACK != nil {
			return ErrIntegrity
		}
	default:
		return ErrIntegrity
	}
	next, err := s.PrepareReplacement(ticket.Generation(), peer)
	if err != nil {
		return err
	}
	if err := episode.Commit(ticket, time.Now()); err != nil {
		next.Discard()
		return err
	}
	next.Commit()
	s.installationACKPending = true
	if peer.Role == wire.RolePublisher {
		s.awaitingPublisherACK = episode
	} else {
		episode.confirmGeneration()
	}
	return nil
}

// CheckReplacement verifies the peer's retained ranges without changing active
// bytes. The independent original authority checks belong to the Connection.
func (s *State) CheckReplacement(generation uint64, peer wire.Continuity) error {
	if s.line != nil {
		return ErrIntegrity
	}
	// Dropping deferred bytes reopens the receive queue for replay, but
	// the logical Terminal still fixes the peer's exact send end.
	if s.terminal.remoteClosed && peer.SendEnd != s.terminal.remoteOffset {
		return ErrIntegrity
	}
	return errors.Join(s.send.checkReplacement(generation, peer.ReceiveNext),
		s.receive.checkReplacement(generation, peer.SendBase, peer.SendEnd))
}

// CanReplace reports whether the current ledgers agree on their generation and
// have returned all Data and Terminal write tickets.
func (s *State) CanReplace() bool {
	return s.line == nil && s.send.active == nil && s.terminal.active == nil && s.SameGeneration()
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
	if err := s.CheckReplacement(generation, peer); err != nil {
		return nil, err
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
