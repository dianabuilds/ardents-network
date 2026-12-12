package state

import (
	"context"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/journal"
)

// A Source may temporarily lack an authenticated predecessor. This marker
// is set only for the history contact, after committing its digest attempt.
var errHistoryUnavailable = errors.New("signed Source history temporarily unavailable")

// Only the current decision's ancestry is addressable. Never select a staged
// fork by a peer-supplied generation name. Keep the current Source guard for
// the materialization identity and family throughout the response.
func (s *State) serveEpochHistory(ctx context.Context, request source.Message, current *epoch.Decision) source.Message {
	if s.config.acceptedProfile != closedRouteProfile || request.ObjectDigest != current.Header.Previous || current.Header.Number < 2 {
		return source.Message{Status: "not-found"}
	}
	var payload source.HistoryPayload
	digest := current.Header.Previous
	for n := current.Header.Number - 1; n > 0 && current.Header.Number-n <= epoch.MaxEpochChain; n-- {
		if ctx.Err() != nil {
			return source.Message{Status: "busy"}
		}
		g, err := s.storage.ReadGeneration(digest)
		if err != nil {
			break
		}
		h, err := epoch.Inspect(g.Epoch)
		if err != nil || h.Digest != digest || h.Number != n {
			break
		}
		cfg := s.config
		cfg.now = h.ValidFrom
		decision, err := authenticateDecision(cfg, g.Epoch, g.Inputs, nil, false)
		if err != nil || requireClosedIntakeSchema(cfg, decision.Header) != nil ||
			decision.Snapshot.NodeID != current.Snapshot.NodeID || decision.Snapshot.DeclaredFamily != current.Snapshot.DeclaredFamily {
			break
		}
		material, err := decision.Materialization(request.MaterialIndex)
		if err != nil {
			break
		}
		if err := payload.Append(source.Bundle{Epoch: g.Epoch, Inputs: g.Inputs, Materials: [][]byte{material}}); err != nil {
			break
		}
		digest = h.Previous
	}
	if len(payload) == 0 {
		return source.Message{Status: "not-found"}
	}
	return source.Message{Status: "ok", ObjectDigest: request.ObjectDigest, Payload: payload}
}

// Fetch at most once from this source under the same durable digest attempt
// as the ordinary fallback. The query identifies only the advertised parent.
func (s *State) fetchEpochHistory(ctx context.Context, index int, base, tip *epoch.Decision) ([]*epoch.Decision, error) {
	digest := tip.Header.Previous
	if err := s.beginDigestAttempt(index, digest); err != nil {
		return nil, err
	}
	r, err := s.fetchSource(ctx, index, source.Message{Operation: "history", NetworkDigest: source.NetworkDigest(s.config.networkID), ObjectDigest: digest, MaterialIndex: s.config.sourceInfo.MaterialIndex})
	if completeErr := s.finishDigestAttempt(index, err == nil); completeErr != nil {
		return nil, completeErr
	}
	if err != nil {
		if temporarySourceContact(err) {
			return nil, errors.Join(errHistoryUnavailable, err)
		}
		return nil, err
	}
	if err := validateByDigestResponse(digest, r.ObjectDigest); err != nil {
		return nil, err
	}
	bundles, err := source.DecodeHistory(r.Payload)
	if err != nil {
		return nil, err
	}
	var chain []*epoch.Decision
	for _, bundle := range bundles {
		if err := ctx.Err(); err != nil {
			return chain, err
		}
		h, err := epoch.Inspect(bundle.Epoch)
		if err != nil || h.Digest != digest || h.Number != tip.Header.Number-uint64(len(chain))-1 {
			return chain, errors.New("source history does not continue advertised epoch")
		}
		idx, idxErr := epoch.InspectMaterializationIndex(bundle.Materials[0])
		if idxErr != nil || idx != s.config.sourceInfo.MaterialIndex {
			return chain, errors.New("invalid historical materialization index")
		}
		cfg := s.config
		cfg.now = h.ValidFrom
		decision, err := authenticateDecision(cfg, bundle.Epoch, bundle.Inputs, bundle.Materials, true)
		if err != nil {
			return chain, err
		}
		if err := requireClosedIntakeSchema(cfg, decision.Header); err != nil {
			return chain, err
		}
		if err := s.rejectDecisionSourceCollisions(&decision); err != nil {
			return chain, err
		}
		chain = append(chain, &decision)
		digest = h.Previous
		if h.Number == base.Header.Number+1 && digest == base.Header.Digest {
			return chain, nil
		}
		if h.Number <= base.Header.Number+1 {
			return chain, errors.New("signed parent differs from the retained pin")
		}
	}
	return chain, errHistoryUnavailable
}

func (s *State) collectEpochHistory(ctx context.Context, index int, base *epoch.Decision, r *sourceResult) {
	if base == nil || r.decision.Header.Number > epoch.MaxEpochChain || r.decision.Header.Number <= base.Header.Number || r.decision.Header.Number-base.Header.Number <= 1 {
		return
	}
	chain, err := s.fetchEpochHistory(ctx, index, base, &r.decision)
	slot := journal.ByDigestSlot(index)
	if err != nil {
		r.observations[slot] = classifySourceOutcome(err)
		r.history = chain
		r.historyErr = err
		return
	}
	r.observations[slot] = journal.OutcomeValid
	r.history = chain
}
