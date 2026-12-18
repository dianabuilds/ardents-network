package transfer

import (
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

var (
	// ErrIntegrity identifies an inconsistent logical Connection binding or transition.
	ErrIntegrity = errors.New("service Connection integrity contradiction")
	// ErrBackpressure means the current ordered transfer must wait for capacity.
	ErrBackpressure = errors.New("service Connection send replay queue is full")
)

// State retains both directions and the exact current exchange of Terminal
// records. The caller serializes all transitions under the logical Stream lock.
type State struct {
	line                   TerminalBarrier
	lineArmed              bool
	send                   *sendLedger
	receive                *receiveLedger
	terminal               *terminalExchange
	ackSerial              uint64
	ackWritten             uint64
	acknowledged           uint64
	ackBatchBytes          uint64
	lastWasDataACK         bool
	installationACKPending bool
	awaitingPublisherACK   *RecoveryEpisode
}

func New(generation, sendLimit, receiveLimit uint64) (*State, error) {
	return newState(generation, sendLimit, receiveLimit, 0)
}

// NewContinuous coalesces cumulative acknowledgements for the ordinary byte stream.
func NewContinuous(generation, sendLimit, receiveLimit uint64) (*State, error) {
	state, err := newState(generation, sendLimit, receiveLimit, 64<<10)
	if err != nil {
		return nil, err
	}
	state.send.dataLimit = wire.MaximumContinuousDataBytes
	state.receive.dataLimit = wire.MaximumContinuousDataBytes
	return state, nil
}

func newState(generation, sendLimit, receiveLimit, ackBatchBytes uint64) (*State, error) {
	send, err := newSendLedger(generation, sendLimit)
	if err != nil {
		return nil, err
	}
	receive, err := newReceiveLedger(generation, receiveLimit)
	if err != nil {
		return nil, err
	}
	terminal, err := newTerminalExchange(generation)
	if err != nil {
		return nil, err
	}
	return &State{send: send, receive: receive, terminal: terminal, ackBatchBytes: ackBatchBytes}, nil
}

func (s *State) Generation() uint64 { return s.send.generation }

// ReplayOffsets reports the local bounded ranges used by authenticated Continuity.
type ReplayOffsets struct {
	SendBase, SendEnd, ReceiveNext uint64
}

func (s *State) ReplayOffsets() ReplayOffsets {
	return ReplayOffsets{SendBase: s.send.base, SendEnd: s.send.end, ReceiveNext: s.receive.next}
}

// Progress is comparable evidence of a change in accepted byte or control
// state, for the caller's existing recovery timer.
type Progress struct {
	sendBase, sentNext, receivedNext                                       uint64
	remoteClosed, remoteTerminalCurrent, receiptReceived, receiptConfirmed bool
	terminalWritten, receiptWritten, confirmationWritten                   bool
}

func (s *State) Progress() Progress {
	return Progress{s.send.base, s.send.next, s.receive.next, s.terminal.remoteClosed, s.terminal.remoteTerminalCurrent,
		s.terminal.receiptReceived, s.terminal.receiptConfirmed, s.terminal.terminalWritten, s.terminal.receiptWritten, s.terminal.confirmationWritten}
}

// Read delivers queued bytes and admits deferred ones into the space they
// free. Deferred bytes that enter the queue are acknowledged like any Data;
// the receive gauge counts them from their deferral.
func (s *State) Read(body []byte) (int, error) {
	before := s.receive.next
	n, err := s.receive.read(body)
	if s.receive.next != before {
		if err := s.received(); err != nil {
			return 0, err
		}
	}
	return n, err
}

// ReadReady reports whether a nonempty Application read would return bytes or EOF.
func (s *State) ReadReady() bool {
	return s.receive.readAt != s.receive.next || s.receive.pendingSize > 0 || s.receive.terminal
}

// ReceiveDeferred reports the fresh bytes retained beyond the unread queue.
func (s *State) ReceiveDeferred() int { return s.receive.pendingSize }

// DropReceivePending forgets the bytes this Attachment delivered beyond next.
// They were never acknowledged, so the peer replays them and renews its
// Terminal after recovery. The caller holds the Stream lock of the retiring
// Attachment before any replacement is prepared.
func (s *State) DropReceivePending() {
	s.receive.dropPending()
}

func (s *State) Write(body []byte) error {
	return s.send.accept(body)
}

// CheckWrite checks local admission without accepting bytes or changing capacity.
func (s *State) CheckWrite(size int) error { return s.send.checkAccept(size) }

// SendSpace reports the free space in the unsent queue and replay window.
func (s *State) SendSpace() (unsent, replay uint64) { return s.send.space() }

// CanExpandSendReplay reports whether expansion would admit this blocked write.
func (s *State) CanExpandSendReplay(size int) bool {
	unsent, replay := s.send.space()
	return s.send.dataLimit == wire.MaximumContinuousDataBytes && s.send.capacity == logicalQueueLimit &&
		uint64(size) > replay && uint64(size) <= min(unsent, replay+expandedReplayBytes-logicalQueueLimit) &&
		s.CheckWrite(size) == ErrBackpressure
}

// ExpandSendReplay transfers a reserved window to an active continuous sender.
// The caller holds the Stream lock and retains that reservation until join.
func (s *State) ExpandSendReplay(size int) bool {
	if !s.CanExpandSendReplay(size) {
		return false
	}
	s.send.growReplay()
	return true
}

func (s *State) InputClosed() bool { return s.send.closed }

func (s *State) CloseInput() error {
	return s.terminal.closeLocal(s.send.closeInput())
}

// AcceptRecord handles one already decoded record from the exact current
// Attachment. The caller owns original authority and rejects Data after
// logical settlement.
func (s *State) AcceptRecord(record wire.Record) error {
	if episode := s.awaitingPublisherACK; episode != nil {
		if !ConfirmsInstallation(record.Acknowledgement, s.Generation(), s.send.base) {
			return ErrIntegrity
		}
		episode.confirmGeneration()
		s.awaitingPublisherACK = nil
		return nil
	}
	switch {
	case record.Data != nil:
		// An Attachment may replay the missing suffix before renewing its
		// Terminal. Reject the whole record before copying or deferring bytes.
		data := record.Data
		if x := s.terminal; x.remoteClosed && (data.Offset > x.remoteOffset || uint64(len(data.Payload)) > x.remoteOffset-data.Offset) {
			return ErrIntegrity
		}
		if err := s.receive.accept(*data); err != nil {
			return err
		}
		return s.received()
	case record.Terminal != nil:
		// A replacement may still owe bytes up to a previously authenticated
		// Terminal. Check that final offset before exposing EOF at the new
		// Attachment's shorter cursor. Publish both ledgers under the lock.
		terminal := *s.terminal
		end := s.receive.next + uint64(s.receive.pendingSize)
		if _, err := terminal.receiveTerminal(*record.Terminal, end, false); err != nil {
			return err
		}
		if err := s.receive.closeInput(*record.Terminal); err != nil {
			return err
		}
		*s.terminal = terminal
		return nil
	case record.Acknowledgement != nil:
		value := *record.Acknowledgement
		if value.Terminal {
			if err := s.terminal.receiveAcknowledgement(value); err != nil {
				return err
			}
			if value.TerminalConfirmation {
				return nil
			}
		}
		return s.send.acknowledge(value.AttachmentGeneration, value.Offset)
	default:
		return ErrIntegrity
	}
}

// received counts one admitted Data record toward the next acknowledgement.
func (s *State) received() error {
	if s.ackSerial == ^uint64(0) {
		return ErrIntegrity
	}
	s.ackSerial++
	return nil
}

// TerminalComplete reports the current authenticated control receipts. The
// Stream separately retains delivery, logical outcome and the physical tail.
func (s *State) TerminalComplete() bool { return s.terminal.complete(s.send.base) }

// PeerConfirmedTerminal permits waiting for local delivery or the original
// writer after the exact peer CLOSE. It cannot supply a successful outcome.
func (s *State) PeerConfirmedTerminal() bool { return s.terminal.peerConfirmed(s.send.base) }

func (s *State) DeliveryComplete() bool {
	return s.receive.readAt == s.receive.next && s.receive.pendingSize == 0 && s.TerminalComplete()
}

// Retire releases storage and measurements after all actors have joined and
// the caller has sealed further effects. Terminal evidence remains available.
func (s *State) Retire() {
	s.send.retireObservation()
	s.receive.retireObservation()
	s.send.data = nil
	s.receive.data = nil
	s.receive.releasePending()
}

// ReceiveReadAhead bounds the fresh bytes a Stream retains beyond its unread
// queue while its reader decodes towards later acknowledgements: one peer
// replay window plus the record being decoded.
func ReceiveReadAhead(expanded bool, dataLimit int) int {
	window := logicalQueueLimit
	if expanded {
		window = expandedReplayBytes
	}
	return window + dataLimit
}

// Storage counts byte-buffer capacity, including the old and new deferred
// rings that can coexist during geometric growth. The first-send queue is
// part of replay and unread bytes share the comparison history. Continuous
// peers can expand independently of the local sender.
const (
	PlainStorage      = 2*logicalQueueLimit + 2*(logicalQueueLimit+wire.MaximumDataBytes)
	ContinuousStorage = 2*logicalQueueLimit + 2*(expandedReplayBytes+wire.MaximumContinuousDataBytes)
	// ReplayExpansion includes the full new ring while the original base
	// allocation is still the source of the copy.
	ReplayExpansion = expandedReplayBytes
)
