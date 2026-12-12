package connection

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/instance"
	"github.com/dianabuilds/ardents-network/internal/domain/route/join"
)

// AuthenticatedAttachment retains one actual initial role authentication
// result. It exposes no Application bytes: the logical stream must consume its
// exact initial state once, retaining original authority through all joins.
type AuthenticatedAttachment struct {
	operation                          *executionruntime.Operation
	service                            *instance.ServiceAttachment
	lease                              *instance.ServiceLease
	identity                           wire.LogicalIdentity
	logical, attachment, key, exporter [32]byte
	mu                                 sync.Mutex
	streamStart                        sync.Mutex // Serializes the initial flight before record actors.
	consumed, closed                   bool
	once                               sync.Once
	closeErr                           error
	cleanupErr                         error
	self                               *AuthenticatedAttachment
	role                               wire.Role
	initiator                          *initiatorAttachment
	logicalContext                     context.Context
	cancelLogical                      context.CancelFunc
	recipientRevision                  uint64
	publisherJoin                      *join.Joined // Read-only original Route provenance; Service owns cleanup.
}

// Logical authority survives retirement of an individual TLS Attachment. The
// actual transport separately requires its exact current physical provenance.
func (owner *AuthenticatedAttachment) checkLogical() error {
	if owner == nil || owner.self != owner || owner.operation == nil || owner.logicalContext == nil || owner.cancelLogical == nil {
		return errIntegrity
	}
	if err := owner.logicalContext.Err(); err != nil {
		return err
	}
	switch owner.role {
	case wire.RolePublisher:
		if owner.service == nil || owner.lease == nil || owner.initiator != nil {
			return errIntegrity
		}
		return owner.lease.CheckIdentity(owner.identity, owner.logical)
	case wire.RoleInitiator:
		if owner.initiator == nil || owner.lease != nil || owner.service != nil {
			return errIntegrity
		}
		return errors.Join(owner.logicalContext.Err(), owner.initiator.binding.check(false))
	default:
		return errIntegrity
	}
}

func (owner *AuthenticatedAttachment) check() error {
	if err := owner.checkLogical(); err != nil {
		return err
	}
	if owner.role == wire.RoleInitiator {
		return owner.initiator.check()
	}
	return owner.service.CheckIdentity(owner.identity, owner.logical, owner.attachment)
}

// Final logical checks are local. The caller first observes the original
// owners outside state locks, then enters their original Route barriers.
func (owner *AuthenticatedAttachment) checkLogicalCommit() error {
	if owner == nil || owner.self != owner || owner.operation == nil || owner.logicalContext == nil || owner.cancelLogical == nil {
		return errIntegrity
	}
	if err := owner.logicalContext.Err(); err != nil {
		return err
	}
	if owner.role == wire.RolePublisher {
		if owner.lease == nil || owner.service == nil || owner.initiator != nil {
			return errIntegrity
		}
		return owner.lease.CheckCommitIdentity(owner.identity, owner.logical)
	}
	if owner.role != wire.RoleInitiator || owner.initiator == nil || owner.lease != nil || owner.service != nil {
		return errIntegrity
	}
	binding := owner.initiator.binding
	if binding == nil || binding.self != binding || binding.operation != owner.operation || binding.identity != owner.identity || binding.logical != owner.logical ||
		binding.source == nil || binding.source.self != binding.source || binding.source.config.Operation != owner.operation || binding.source.ctx == nil {
		return errIntegrity
	}
	local, err := owner.operation.ConnectionContext()
	if err != nil {
		return err
	}
	if local == [32]byte{} || local != binding.localContext || local != binding.source.localContext {
		return errIntegrity
	}
	value := binding.proof.Delegation()
	now := time.Now()
	if value.Network != owner.identity.Network || value.Target != owner.identity.Target || value.Instance != owner.identity.Instance || value.Generation != owner.identity.InstanceGeneration ||
		now.Before(value.NotBefore) || !now.Before(value.NotAfter) || !now.Before(time.Unix(owner.identity.WorkSafetyNotAfter, 0)) {
		return errIntegrity
	}
	return binding.source.ctx.Err()
}

func (owner *AuthenticatedAttachment) context() context.Context {
	return owner.logicalContext
}

// The initial handoff already holds the exact JOIN/Source/Responder barriers.
// Recheck only local seals and the original operation/Instance here; full
// original-owner observations happened before those locks were acquired.
func (owner *AuthenticatedAttachment) checkInitialCommit() error {
	if owner == nil || owner.self != owner || owner.logicalContext == nil || owner.logicalContext.Err() != nil || owner.operation == nil {
		return errIntegrity
	}
	if owner.role == wire.RolePublisher {
		return errors.Join(owner.operation.CheckPublisher(), owner.service.CheckStreamCommit(owner.identity, owner.logical, owner.attachment))
	}
	if owner.role != wire.RoleInitiator || owner.initiator == nil || owner.initiator.self != owner.initiator || owner.initiator.binding == nil ||
		owner.initiator.binding.self != owner.initiator.binding || owner.initiator.binding.operation != owner.operation ||
		owner.initiator.binding.identity != owner.identity || owner.initiator.binding.logical != owner.logical || owner.initiator.binding.attachment != owner.attachment {
		return errIntegrity
	}
	owner.initiator.mu.Lock()
	defer owner.initiator.mu.Unlock()
	if !owner.initiator.initialComplete || owner.initiator.evidence == nil {
		return errIntegrity
	}
	return owner.initiator.checkLocked()
}

// The sealed owner selects its concrete original purpose-scoped transport;
// callers cannot provide an arbitrary successful Reader/Writer here.
type attachmentIO struct {
	owner     *AuthenticatedAttachment
	initiator *initiatorAttachment
	service   *instance.ServiceAttachment
	context   [32]byte
}

// One unpadded TLS 1.3 record adds a header, a content-type byte and a tag.
const serviceTLSOverhead = 5 + 1 + 16
const serviceTLSPlaintext = 16 << 10

func (attachment attachmentIO) dataWriteLimit() int {
	var joinLimit int
	if attachment.initiator != nil {
		joinLimit = attachment.initiator.physical.RecordWriteLimit()
	} else {
		joinLimit = attachment.service.RecordWriteLimit()
	}
	return min(wire.MaximumDataBytes, min(joinLimit, serviceTLSPlaintext)-serviceTLSOverhead-wire.DataEnvelopeOverhead)
}

func (attachment attachmentIO) continuousDataWriteLimit() int {
	const frames = 3
	var capacity int
	if attachment.initiator != nil {
		capacity = attachment.initiator.physical.BatchWriteLimit(frames)
	} else {
		capacity = attachment.service.BatchWriteLimit(frames)
	}
	return continuousDataForBatch(capacity)
}

func continuousDataForBatch(capacity int) int {
	// Charge one TLS overhead per record but just one DATA envelope per batch.
	const record = serviceTLSPlaintext + serviceTLSOverhead
	full, remainder := capacity/record, capacity%record
	limit := full*serviceTLSPlaintext + max(0, remainder-serviceTLSOverhead) - wire.DataEnvelopeOverhead
	if limit <= 0 {
		return wire.MaximumContinuousDataBytes
	}
	return min(wire.MaximumContinuousDataBytes, limit)
}

// The concrete transport observes its exact original Source or Instance lease
// and physical JOIN before and after I/O. Bind those observations to this
// original logical owner, including when it holds a replacement Attachment.
func (attachment attachmentIO) checkIOOwner() error {
	owner := attachment.owner
	if owner == nil || owner.self != owner || owner.operation == nil || owner.logicalContext == nil || owner.cancelLogical == nil {
		return errIntegrity
	}
	if err := owner.logicalContext.Err(); err != nil {
		return err
	}
	switch owner.role {
	case wire.RoleInitiator:
		if owner.initiator == nil || owner.initiator.binding == nil || attachment.initiator == nil || attachment.initiator.binding == nil || attachment.service != nil {
			return errIntegrity
		}
		binding := attachment.initiator.binding
		if binding.source != owner.initiator.binding.source || binding.operation != owner.operation ||
			binding.identity != owner.identity || binding.logical != owner.logical || binding.attachment != attachment.context {
			return errIntegrity
		}
		return owner.checkLogicalCommit()
	case wire.RolePublisher:
		if owner.lease == nil || owner.service == nil || owner.initiator != nil || attachment.service == nil || attachment.initiator != nil {
			return errIntegrity
		}
		if err := owner.operation.CheckPublisher(); err != nil {
			return err
		}
		return attachment.service.MatchIdentity(owner.lease, owner.identity, owner.logical, attachment.context)
	default:
		return errIntegrity
	}
}

func (attachment attachmentIO) Read(body []byte) (int, error) {
	if err := attachment.checkIOOwner(); err != nil {
		return 0, err
	}
	if attachment.owner.role == wire.RoleInitiator {
		return attachment.initiator.Read(body)
	}
	return attachment.service.Read(body)
}

func (attachment attachmentIO) Write(body []byte) (int, error) {
	if err := attachment.checkIOOwner(); err != nil {
		return 0, err
	}
	if attachment.owner.role == wire.RoleInitiator {
		return attachment.initiator.Write(body)
	}
	return attachment.service.Write(body)
}
func (attachment attachmentIO) decodedPeerClose() error {
	if attachment.owner == nil || attachment.owner.self != attachment.owner {
		return errIntegrity
	}
	if attachment.initiator != nil {
		physical := attachment.initiator.physical
		proof, err := physical.DecodedPeerClose()
		if err != nil {
			return err
		}
		return proof.CheckOriginal(physical)
	}
	if attachment.service != nil {
		_, err := attachment.service.DecodedPeerClose()
		return err
	}
	return errIntegrity
}

func (owner *AuthenticatedAttachment) Close() error {
	if owner == nil {
		return nil
	}
	if owner.self != owner {
		return errIntegrity
	}
	owner.once.Do(func() {
		// Synchronous logical denial precedes any mutex wait or physical join.
		if owner.cancelLogical != nil {
			owner.cancelLogical()
		}
		owner.mu.Lock()
		owner.closed = true
		owner.mu.Unlock()
		switch owner.role {
		case wire.RolePublisher:
			owner.closeErr = owner.lease.Close()
			owner.cleanupErr = owner.closeErr
		case wire.RoleInitiator:
			owner.closeErr = owner.initiator.Close()
			owner.cleanupErr = owner.initiator.cleanupErr
		default:
			owner.closeErr = errIntegrity
			owner.cleanupErr = errIntegrity
		}
		owner.mu.Lock()
		clear(owner.key[:])
		owner.mu.Unlock()
		if owner.operation != nil {
			owner.operation.RetainCleanup(owner.cleanupErr)
		}
	})
	return owner.closeErr
}
