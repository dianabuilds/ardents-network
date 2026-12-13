package connection

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/recordio"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/instance"
	"github.com/dianabuilds/ardents-network/internal/domain/route/join"
)

// AuthenticatePublisher executes the coalesced request/response over an actual
// JOIN and non-exporting original Instance. Setup cancellation is joined and
// detached at accepted transfer; the original operation and bounds remain.
func AuthenticatePublisher(ctx context.Context, operation *executionruntime.Operation, binding *RecipientBinding,
	lifetime *instance.PublicationLifetime, opening *instance.Opening, physical *join.Joined) (_ *AuthenticatedAttachment, result error) {
	defer measurement.Begin(runtimeevent.ConnectionAuthenticate).End()

	if binding == nil || ctx == nil || operation == nil {
		return nil, errIntegrity
	}
	if err := binding.Check(ctx, operation); err != nil {
		return nil, err
	}
	lease, service, err := lifetime.BeginService(operation, opening, physical)
	if err != nil {
		return nil, err
	}
	logicalContext, cancelLogical := context.WithCancel(lease.Context())
	owner := &AuthenticatedAttachment{role: wire.RolePublisher, operation: operation, service: service, lease: lease, identity: binding.facts.Identity, logical: binding.facts.Logical, attachment: binding.facts.Attachment, recipientRevision: binding.facts.Revision, publisherJoin: physical,
		logicalContext: logicalContext, cancelLogical: cancelLogical}
	owner.self = owner
	defer func() {
		if result != nil {
			result = errors.Join(result, owner.Close())
		}
	}()
	callerDone := make(chan struct{})
	stopCaller := context.AfterFunc(ctx, func() { defer close(callerDone); _ = owner.Close() })
	var callerOnce sync.Once
	joinCaller := func() {
		callerOnce.Do(func() {
			if !stopCaller() {
				<-callerDone
			}
		})
	}
	defer joinCaller()
	check := func() error {
		if err := binding.Check(ctx, operation); err != nil {
			return err
		}
		if _, _, err := opening.Request(ctx); err != nil {
			return err
		}
		// BeginService constructs both handles together. Service identity
		// checking fully observes its same original lease, then matches this
		// immutable logical and Attachment tuple before returning.
		return service.CheckIdentity(binding.facts.Identity, binding.facts.Logical, binding.facts.Attachment)
	}
	if err := check(); err != nil {
		return nil, err
	}
	if err := service.Handshake(ctx); err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	evidence, err := service.Evidence()
	if err != nil {
		return nil, err
	}
	flight := recordio.NewInitialRequestReader(service)
	first, err := flight.ReadRecord()
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	if first.Challenge == nil {
		return nil, errIntegrity
	}
	second, err := flight.ReadRecord()
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	if second.Continuity == nil {
		return nil, errIntegrity
	}
	expected := wire.Challenge{Network: binding.facts.Identity.Network, Target: binding.facts.Identity.Target, InstanceGeneration: binding.facts.Identity.InstanceGeneration, Context: binding.facts.Logical}
	receipt, err := wire.VerifyInitialRequest(evidence, expected, *first.Challenge, *second.Continuity)
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	proof, err := service.ProveInitial(ctx, receipt)
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	key, exporter := evidence.Secrets()
	defer clear(key[:])
	continuity, err := wire.NewContinuity(key, wire.RolePublisher, 1, 0, 0, 0, binding.facts.Logical, exporter)
	if err != nil {
		return nil, err
	}
	response, err := wire.NewInitialResponse(receipt, binding.facts.Identity.Instance, proof, continuity)
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	if err := service.SendInitial(ctx, response); err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	joinCaller()
	if err := errors.Join(ctx.Err(), operation.CheckPublisher(), service.CheckIdentity(binding.facts.Identity, binding.facts.Logical, binding.facts.Attachment)); err != nil {
		return nil, err
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.closed {
		return nil, errIntegrity
	}
	owner.key, owner.exporter = key, exporter
	return owner, nil
}

// OfferRegistration queues a proposal only. The Publisher calls it after
// committing Store's acknowledgement of the same signed Publication.
func (s *Stream) OfferRegistration(recipient *instance.Recipient) {
	if s == nil || s.self != s || s.owner == nil || s.owner.role != wire.RolePublisher {
		return
	}
	if !s.continuous || s.owner.publisherJoin.RetentionEnd().Unix() <= s.owner.identity.WorkSafetyNotAfter {
		return
	}
	revision, expiry, err := s.owner.service.RegistrationBound(recipient)
	if err != nil {
		return
	}
	until := min(expiry, s.owner.publisherJoin.RetentionEnd().Unix())
	err = s.commit(func() error {
		if s.settled || s.records.generation != 1 || s.records.retiring || until <= s.effectiveEndLocked() {
			return nil
		}
		t := &s.records.service
		if revision <= s.recipientRevision || revision <= t.last.Revision || t.offer.Sequence != 0 || t.output.Receipt != nil {
			return nil
		}
		if err := t.propose(s.serviceBaseLocked(), revision, until, time.Now().Unix()); err != nil {
			return err
		}
		s.notifyLocked(recordWriteReady)
		return nil
	})
	if err != nil {
		s.mu.Lock()
		if !s.closing {
			s.sealRetirementLocked(err)
		}
		s.mu.Unlock()
	}
}
