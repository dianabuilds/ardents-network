package transfer

import (
	"errors"
	"time"
)

const (
	recoveryProposalLimit = 3
	recoveryEpisodeLimit  = 15 * time.Second
	recoveryJoinReserve   = 10 * time.Millisecond
)

// ErrRecoveryExhausted identifies the exhausted original time or proposal bound.
var ErrRecoveryExhausted = errors.New("service Connection recovery bound reached")

// RecoveryEpisode retains the finite proposal budget under the stream lock.
// It is a scheduling mechanism, not an opener or authorization. The stream
// must check the original operation, Network and signed bounds around every
// effect, authenticate Continuity, and join rejected physical work. A ticket
// neither proves that work joined nor grants a replacement Attachment.
type RecoveryEpisode struct {
	generation   uint64
	base         uint64 // Last generation confirmed by progress from the peer.
	lastOffered  uint64 // Includes rejected and unanswered proposals.
	lastProgress time.Time
	cutoff       time.Time
	deadline     time.Time
	active       *RecoveryTicket
	stopped      bool
}

// RecoveryTicket identifies one retained proposal for the next generation.
type RecoveryTicket struct {
	generation uint64
	deadline   time.Time
	retry      bool
	consumed   bool
}

// NewRecoveryEpisode starts with the already admitted cutoff for original no-new-recovery
// authority. It may not be renewed when an Attachment or episode changes.
func NewRecoveryEpisode(generation uint64, started, cutoff time.Time) (*RecoveryEpisode, error) {
	if generation == 0 || started.IsZero() || !started.Before(cutoff) {
		return nil, ErrIntegrity
	}
	return &RecoveryEpisode{generation: generation, base: generation, lastOffered: generation, lastProgress: started, cutoff: cutoff}, nil
}

// Progress records actual authenticated byte/control progress, never an open
// attempt or physical retry. Progress cannot extend an already started episode.
func (episode *RecoveryEpisode) Progress(at time.Time) {
	if !episode.stopped && at.After(episode.lastProgress) {
		episode.lastProgress = at
	}
}

// PeerProgress confirms that the peer installed this local generation. A local
// commit or write alone cannot renew an episode whose response may have been
// lost. Only the original record reader supplies new peer progress.
func (episode *RecoveryEpisode) PeerProgress(at time.Time) {
	episode.Progress(at)
	if !episode.stopped && episode.active == nil && episode.generation > episode.base {
		episode.base = episode.generation
		episode.deadline = time.Time{}
	}
}

// ReplacementGenerationAllowed permits skipped proposals inside the original
// finite episode. No attachment can install a generation already used locally.
func ReplacementGenerationAllowed(base, offered uint64) bool {
	return offered > base && offered-base <= recoveryProposalLimit
}

// Begin spends a fresh Reader proposal number, including when a prior proposal
// could not be answered. It retains the ticket until Commit or joined Reject.
func (episode *RecoveryEpisode) Begin(failedGeneration uint64, detected time.Time) (*RecoveryTicket, error) {
	if episode.lastOffered == ^uint64(0) {
		return nil, ErrIntegrity
	}
	next := episode.lastOffered + 1
	if !ReplacementGenerationAllowed(episode.base, next) {
		return nil, ErrRecoveryExhausted
	}
	return episode.BeginOffered(failedGeneration, next, detected)
}

// BeginOffered retains the Reader's exact number on the Publisher. Missing an
// earlier proposal does not renew its budget or require it to replay that
// proposal. An already offered generation can never open a second attachment.
func (episode *RecoveryEpisode) BeginOffered(failedGeneration, offered uint64, detected time.Time) (*RecoveryTicket, error) {
	if offered <= episode.lastOffered || !ReplacementGenerationAllowed(episode.base, offered) {
		return nil, ErrIntegrity
	}
	if err := episode.Start(failedGeneration, detected); err != nil {
		return nil, err
	}
	if episode.active != nil {
		return nil, errors.New("service Connection recovery proposal already retained")
	}
	ticket := &RecoveryTicket{generation: offered, deadline: episode.deadline, retry: offered-episode.base > 1}
	episode.lastOffered = offered
	episode.active = ticket
	return ticket, nil
}

// Start records loss and starts the clock even before a replacement arrives. Waiting cannot
// postpone the original episode or reserve another proposal.
func (episode *RecoveryEpisode) Start(failedGeneration uint64, detected time.Time) error {
	if episode.stopped || detected.IsZero() || !detected.Before(episode.cutoff) {
		return ErrRecoveryExhausted
	}
	if failedGeneration != episode.generation || episode.generation == ^uint64(0) {
		return ErrIntegrity
	}
	if episode.deadline.IsZero() {
		start := episode.lastProgress
		if start.IsZero() || start.After(detected) {
			start = detected
		}
		episode.deadline = start.Add(recoveryEpisodeLimit).Add(-recoveryJoinReserve)
		if episode.cutoff.Before(episode.deadline) {
			episode.deadline = episode.cutoff
		}
	}
	if !detected.Before(episode.deadline) {
		return ErrRecoveryExhausted
	}
	return nil
}

// Reject is called after this proposal's real physical work joins. Preserve
// that actual error; even a stopped owner must still retire its exact ticket.
func (episode *RecoveryEpisode) Reject(ticket *RecoveryTicket, physicalErr error) error {
	if !episode.Owns(ticket) || physicalErr == nil {
		return errors.Join(ErrIntegrity, physicalErr)
	}
	ticket.consumed = true
	episode.active = nil
	return physicalErr
}

// Commit follows complete authentication, final live authority observations,
// and joining the old Attachment. Refusal retains the proposal for joined
// rejection; a late result cannot reset budgets or advance the generation.
func (episode *RecoveryEpisode) Commit(ticket *RecoveryTicket, at time.Time) error {
	if !episode.Owns(ticket) {
		return ErrIntegrity
	}
	if episode.stopped || at.IsZero() || !at.Before(ticket.deadline) || !at.Before(episode.cutoff) {
		return ErrRecoveryExhausted
	}
	ticket.consumed = true
	episode.active = nil
	episode.generation = ticket.generation
	return nil
}

// Stop latches admission off while keeping any original proposal retained
// until its physical owner has joined and calls reject.
func (episode *RecoveryEpisode) Stop() { episode.stopped = true }

// Owns checks the original unconsumed ticket at the current generation.
func (episode *RecoveryEpisode) Owns(ticket *RecoveryTicket) bool {
	return ticket != nil && !ticket.consumed && episode.active == ticket &&
		ticket.generation == episode.lastOffered && ticket.generation > episode.generation
}

// Deadline returns the original deadline fixed by Start.
func (episode *RecoveryEpisode) Deadline() time.Time { return episode.deadline }

// CanRetry reports whether the bound permits another proposal after retirement.
func (episode *RecoveryEpisode) CanRetry(at time.Time) bool {
	return !episode.stopped && episode.lastOffered != ^uint64(0) &&
		episode.lastOffered-episode.base < recoveryProposalLimit && at.Before(episode.deadline)
}

// Generation returns the Attachment generation reserved by the proposal.
func (ticket *RecoveryTicket) Generation() uint64 { return ticket.generation }

// Deadline returns the episode deadline copied into the ticket at admission.
func (ticket *RecoveryTicket) Deadline() time.Time { return ticket.deadline }

// IsRetry reports whether this proposal followed another in the same episode.
func (ticket *RecoveryTicket) IsRetry() bool { return ticket.retry }
