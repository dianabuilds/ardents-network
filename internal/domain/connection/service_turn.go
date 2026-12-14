package connection

import (
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// serviceTurn belongs to an authenticated physical generation. Stream.mu
// serializes both actors. A partial exchange cannot follow a replacement.
type serviceTurn struct {
	retryAt                          time.Time
	repeated, refused                bool
	covered                          int64 // Last effective terminal with live local payment.
	offer, decision, lastOffer, last wire.Continuation
	output                           wire.Record
}

func (t *serviceTurn) next(base wire.Continuation) (wire.Continuation, error) {
	base.Sequence = 1
	base.Previous = base.Logical
	if t.last.Sequence != 0 {
		if t.last.Sequence == ^uint64(0) {
			return wire.Continuation{}, errIntegrity
		}
		var err error
		base.Previous, err = t.last.ReceiptCommitment()
		if err != nil {
			return wire.Continuation{}, errIntegrity
		}
		base.Sequence = t.last.Sequence + 1
		base.Until = t.last.Until
		base.Revision = t.last.Revision
	}
	return base, nil
}

func (t *serviceTurn) propose(base wire.Continuation, revision uint64, until, now int64) error {
	next, err := t.next(base)
	if err != nil || base.Sender != wire.RolePublisher || now >= next.Until || until <= next.Until || revision <= next.Revision || t.offer.Sequence != 0 || t.output.Receipt != nil {
		return errIntegrity
	}
	next.Revision, next.Until = revision, until
	t.repeated = false
	t.offer = next
	t.output = wire.Record{Offer: &next}
	return nil
}

// consume checks the entire proposed tuple. An exact retry can only
// republish the same response. The previous receipt is never a new grant.
func (t *serviceTurn) consume(base wire.Continuation, record wire.Record, ceiling, now int64) error {
	next, err := t.next(base)
	if err != nil || now >= next.Until || (record.Offer == nil) == (record.Receipt == nil) {
		return errIntegrity
	}
	if record.Offer != nil {
		if base.Sender != wire.RoleInitiator {
			return errIntegrity
		}
		offer := *record.Offer
		if offer.Sequence == 0 {
			return errIntegrity
		}
		if offer == t.lastOffer && t.offer.Sequence == 0 {
			reply := t.last
			reply.Sender = wire.RoleInitiator
			t.output = wire.Record{Receipt: &reply}
			return nil
		}
		if offer.Revision <= next.Revision || offer.Until <= next.Until {
			return errIntegrity
		}
		next.Sender, next.Revision, next.Until = wire.RolePublisher, offer.Revision, offer.Until
		if next != offer || t.offer.Sequence != 0 && t.offer != offer {
			return errIntegrity
		}
		if t.offer.Sequence == 0 {
			if ceiling <= base.Until || ceiling <= t.last.Until {
				return nil
			}
			t.offer = offer
			t.decision = offer
			t.decision.Until = min(offer.Until, ceiling)
		}
		if t.refused {
			return nil
		}
		reply := t.decision
		reply.Sender = wire.RoleInitiator
		t.output = wire.Record{Receipt: &reply}
		return nil
	}
	receipt := *record.Receipt
	if receipt.Sequence == 0 || receipt.Sender == base.Sender || receipt.Until > ceiling {
		return errIntegrity
	}
	receipt.Sender = wire.RolePublisher
	if receipt == t.last && t.offer.Sequence == 0 {
		if base.Sender == wire.RolePublisher {
			t.output = wire.Record{Receipt: &receipt}
		}
		return nil
	}
	if t.offer.Sequence == 0 || receipt.Until <= next.Until || receipt.Until > t.offer.Until {
		return errIntegrity
	}
	expected := t.offer
	expected.Until = receipt.Until
	if expected != receipt {
		return errIntegrity
	}
	if base.Sender == wire.RoleInitiator {
		if t.refused || receipt != t.decision {
			return errIntegrity
		}
		t.confirm(receipt)
	} else {
		if t.decision.Sequence != 0 && receipt != t.decision {
			return errIntegrity
		}
		if t.refused {
			return nil
		}
		t.retryAt = time.Time{}
		t.decision = receipt
		t.output = wire.Record{Receipt: &receipt}
	}
	return nil
}

func (t *serviceTurn) confirm(receipt wire.Continuation) {
	t.retryAt = time.Time{}
	t.lastOffer, t.last = t.offer, receipt
	t.decision, t.offer = wire.Continuation{}, wire.Continuation{}
	t.output = wire.Record{}
}

func (t *serviceTurn) written(record wire.Record) {
	if v := record.Receipt; v != nil && v.Sender == wire.RolePublisher && *v == t.decision {
		t.confirm(*v)
	}
}

func (s *Stream) serviceBaseLocked() wire.Continuation {
	owner := s.owner
	return wire.Continuation{Sender: owner.role, Generation: s.records.generation, Logical: owner.logical, Attachment: s.records.physical.context, Publication: owner.identity.Publication, Revision: s.recipientRevision, Until: owner.identity.WorkSafetyNotAfter, Recovery: owner.identity.NoNewRecoveryAfter}
}

func (s *Stream) receiveServiceLocked(r wire.Record) error {
	if !s.continuous || s.records == nil || s.records.retiring || s.owner == nil || s.records.generation != 1 {
		return errIntegrity
	}
	turn := &s.records.service
	ceiling := s.owner.publisherJoin.RetentionEnd()
	if s.owner.role == wire.RoleInitiator {
		ceiling = s.owner.initiator.physical.RetentionEnd()
	}
	if s.settled {
		ceiling = time.Unix(s.effectiveEndLocked(), 0)
	}
	prior := turn.last
	if err := turn.consume(s.serviceBaseLocked(), r, ceiling.Unix(), time.Now().Unix()); err != nil {
		return err
	}
	if prior != turn.last {
		if s.settled || turn.covered < turn.last.Until || s.owner.role != wire.RoleInitiator || !s.owner.initiator.physical.Covers(time.Unix(turn.last.Until, 0)) {
			return errIntegrity
		}
		s.owner.initiator.binding.confirmed.Store(turn.last.Until)
	}
	if turn.output.Receipt != nil {
		s.notifyLocked(recordWriteReady)
	}
	return nil
}

// decline records an unwritten decision. A duplicate can arrive while
// coverage is being checked, so discard the queued copy as well.
func (t *serviceTurn) decline(v wire.Continuation) error {
	expected := v
	expected.Sender = wire.RolePublisher
	if t.refused || t.offer.Sequence == 0 || expected != t.decision || t.covered >= v.Until || t.output.Offer != nil || (t.output.Receipt != nil && *t.output.Receipt != v) {
		return errIntegrity
	}
	t.refused = true
	t.retryAt = time.Time{}
	t.output = wire.Record{}
	return nil
}

// Both receipts require fresh local payment. No state lock spans funding,
// an output deadline change or authenticated transport I/O.
func (s *Stream) writeServiceReceipt(records *attachmentRecords, v wire.Continuation, writer *attachmentRecordWriter) (refused bool, err error) {
	physical := s.owner.publisherJoin
	if s.owner.role == wire.RoleInitiator {
		physical = s.owner.initiator.physical
	}
	end := time.Unix(v.Until, 0).UTC()
	if declined, cause := physical.CoverThrough(s.ctx, end); cause != nil {
		return declined, cause
	}
	if err := s.commit(func() error {
		if s.records != records || records.retiring || records.generation != 1 || !physical.Covers(end) {
			return errIntegrity
		}
		turn := &records.service
		expected := v
		expected.Sender = wire.RolePublisher
		if expected != turn.decision && expected != turn.last {
			return errIntegrity
		}
		turn.covered = v.Until
		return nil
	}); err != nil {
		return false, err
	}
	if v.Sender == wire.RolePublisher {
		return false, records.physical.service.WriteServiceConfirmation(v)
	}
	return false, writer.write(records.physical, wire.Record{Receipt: &v})
}

// Called inside the normal Stream commit, before any transport completion.
// Only the original live pair may keep using its previously paid window.
func (s *Stream) declineServiceLocked(records *attachmentRecords, v wire.Continuation) error {
	if !s.continuous || s.records != records || records.retiring || records.generation != 1 || s.transfer.Generation() != records.generation ||
		records.physical.owner != s.owner || records.physical.initiator != s.owner.initiator || records.physical.service != s.owner.service ||
		v.Sender != s.owner.role || v.Attachment != records.physical.context || v.Generation != records.generation {
		return errIntegrity
	}
	physical := s.owner.publisherJoin
	if s.owner.role == wire.RoleInitiator {
		physical = s.owner.initiator.physical
	}
	prior := s.effectiveEndLocked()
	if v.Until <= prior || !physical.Covers(time.Unix(prior, 0)) {
		return errIntegrity
	}
	return records.service.decline(v)
}
