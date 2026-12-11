package state

import (
	"context"
	"errors"
	"fmt"
	"sync"

	source2 "github.com/dianabuilds/ardents-network/internal/domain/network/source"
)

func (s *State) serveSource(ctx context.Context, ready chan<- error) error {
	return s.config.source.Serve(ctx, ready,
		func() bool {
			if s.config.permitWork != nil && s.config.permitWork() != nil {
				return true
			}
			s.mu.RLock()
			defer s.mu.RUnlock()
			return s.closed || s.distribution.Conflicting || s.terminalErr != nil
		},
		s.sourceConnectionActive,
		s.resolveDistributionRequest)
}

// A response can keep predecessor bytes after a successor is published. The
// last accepted handler releases those predecessor guards after it closes.
func (s *State) sourceConnectionActive(delta int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if delta > 0 {
		s.activeSource++
		return
	}
	s.activeSource--
	if s.activeSource != 0 || s.closed || len(s.servingPredecessors) == 0 {
		return
	}
	if err := s.releaseSourcePredecessors(); err != nil {
		s.terminalErr = fmt.Errorf("release joined Source predecessors: %w", err)
		s.retireStateLocked()
		return
	}
	s.servingPredecessors = nil
}

func (s *State) resolveDistributionRequest(ctx context.Context, request source2.Message) source2.Message {
	if s.config.permitWork != nil && s.config.permitWork() != nil {
		return source2.Message{Status: "busy"}
	}
	if request.NetworkDigest != source2.NetworkDigest(s.config.networkID) {
		return source2.Message{Status: "bad-request"}
	}
	s.mu.RLock()
	if s.closed || s.current == nil || s.distribution.Conflicting || s.automaticErr != nil || s.terminalErr != nil {
		s.mu.RUnlock()
		return source2.Message{Status: "busy"}
	}
	decision := *s.current
	digest := decision.Header.Digest
	s.mu.RUnlock()
	if request.Operation == "history" {
		return s.serveEpochHistory(ctx, request, &decision)
	}
	if request.Operation == "by-digest" && request.ObjectDigest != digest {
		return source2.Message{Status: "not-found"}
	}
	material, err := decision.Materialization(request.MaterialIndex)
	if err != nil {
		return source2.Message{Status: "internal"}
	}
	payload, err := source2.EncodeBundle(source2.Bundle{Epoch: decision.EpochBytes, Inputs: decision.Inputs, Materials: [][]byte{material}})
	if err != nil {
		return source2.Message{Status: "internal"}
	}
	if request.Operation == "latest-profile" {
		record, profile, err := s.storage.LoadClosedProfile(digest)
		if err != nil || record.Conflict != [32]byte{} {
			return source2.Message{Status: "busy"}
		}
		if len(profile) != 0 {
			payload, err = source2.AttachProfile(payload, profile)
			if err != nil {
				return source2.Message{Status: "internal"}
			}
		}
	}
	return source2.Message{Status: "ok", ObjectDigest: digest, Payload: payload}
}

// SourceCompletion retains this original serving producer beyond State.Close
// while command-owned inputs, observations and process protection join. Copies
// share the same one-shot outcome. It grants no software or recovery authority.
type SourceCompletion struct{ original *sourceCompletion }

type sourceCompletion struct {
	owner  *State
	joined chan error
	once   sync.Once
	result error
}

// RetainSourceCompletion is available once on the original serving State before
// physical Close starts. An already latched retirement failure is not cleared.
// Once retained, Close joins State and releases its storage lease but preserves
// the producer. A new Source cannot claim it; inspection also refuses it.
func (s *State) RetainSourceCompletion() (SourceCompletion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || !s.config.sourceInfo.Serving || s.serverDone == nil || s.sourceCompletion != nil {
		return SourceCompletion{}, errors.New("source completion retention unavailable")
	}
	c := &sourceCompletion{owner: s, joined: make(chan error, 1)}
	s.sourceCompletion = c
	return SourceCompletion{original: c}, nil
}

// Finish consumes the original State join and the command's actual additional
// terminal outcome. A supplied nil cannot override a failed/unjoined State.
// State/command failure preserves the live producer, including after expiry.
// Final native removal/close errors remain errors; the participation owner
// retains its durable commit/uncertainty rules. This supplies no reset/adoption.
// Call only after State.Close
// and every command-owned observation/input/process user have joined.
func (c SourceCompletion) Finish(commandResult error) error {
	if c.original == nil {
		return errors.New("source completion absent")
	}
	o := c.original
	o.once.Do(func() {
		select {
		case stateResult := <-o.joined:
			o.result = errors.Join(stateResult, commandResult)
			if o.result == nil {
				o.result = o.owner.releaseSourceServer()
			}
		default:
			o.result = errors.Join(errors.New("original Source State has not joined"), commandResult)
		}
	})
	return o.result
}
