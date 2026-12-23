package release

import (
	"context"
	"errors"
)

// A history failure belongs to this owner, not to the candidate: the durable
// trust history could not be read or published, so the outcome is the one used
// for an unavailable verifier or history and the cause stays in Decision.Err.
// An invalid candidate keeps release-invalid and its own classes.
func historyUnavailable(notice string, cause error) Decision {
	return reject(outcomeReleaseUnavailable, notice, cause)
}

// evaluate leaves Floors zero when the history cannot be read, which means no
// observation and never an empty history. A readable history still reports
// its stored value on every rejected outcome.
func evaluate(ctx context.Context, in Inputs, store floorPersistence) Decision {
	if store == nil {
		return historyUnavailable("store is nil", nil)
	}
	if in.Local.RefTime.IsZero() {
		return reject(outcomeReleaseInvalid, "local reference time is missing", nil)
	}
	refTime := in.Local.RefTime.UTC()
	existing, err := store.ReadFloors()
	if err != nil {
		return historyUnavailable("read existing floors failed", err)
	}
	startingFloors := existing
	verified, decision := buildVerifiedSet(ctx, in, refTime, store, startingFloors)
	if decision.Outcome != "" {
		return attachCurrentFloors(store, decision)
	}
	if verified == nil {
		return attachCurrentFloors(store, reject(outcomeReleaseInvalid, "verified metadata is unavailable", nil))
	}
	rejectCurrent := func(outcome Outcome, notice string, cause error) Decision {
		return attachCurrentFloors(store, reject(outcome, notice, cause))
	}
	target, ok := verified.set.Targets[targetRole].Signed.Targets[in.TargetPath]
	if !ok {
		return rejectCurrent(outcomeReleaseInvalid, "target lookup failed", nil)
	}
	descriptor, err := customIdentity(target)
	if err != nil {
		return rejectCurrent(outcomeReleaseInvalid, "target identity is invalid", err)
	}
	targetDecision, err := verifyTargetIdentity(target, descriptor, in, in.Local)
	if err != nil {
		outcome := outcomeReleaseInvalid
		if errors.Is(err, ErrIncompatible) {
			outcome = outcomeReleaseIncompatible
		}
		return rejectCurrent(outcome, "target identity check failed", err)
	}
	existing, err = store.ReadFloors()
	if err != nil {
		return attachCurrentFloors(store, historyUnavailable("read existing floors failed", err))
	}
	rotation, err := checkRootRotation(verified.rootChain, startingFloors)
	if err != nil {
		if rotation.conflict {
			return rejectCurrent(outcomeReleaseConflict, err.Error(), err)
		}
		return rejectCurrent(outcomeReleaseInvalid, err.Error(), err)
	}
	successor, err := successorFloors(verified, rotation)
	if err != nil {
		return rejectCurrent(outcomeReleaseInvalid, err.Error(), err)
	}
	if descriptor.EmergencyReason != "" {
		if err := verifyEmergencyThreshold(verified.set.Root, verified.targetsBytes); err != nil {
			return rejectCurrent(outcomeReleaseInvalid, "emergency threshold is not met", err)
		}
	}
	protocol := classifyProtocol(descriptor, refTime)
	build := classifyBuildSafety(descriptor, refTime)
	combined, notice := combineOutcomes(protocol, build)
	if combined == outcomeReleaseAccepted && existing.RootVersion != 0 && floorSetEqual(successor, existing) {
		combined = outcomeNoUpdate
		notice = "authenticated release metadata is unchanged"
	}
	switch combined {
	case outcomeReleaseAccepted, outcomeNoUpdate:
		// Only publish floors when the candidate actually advances them.
		// NoUpdate leaves the existing durable floors untouched.
		if rotation.advanced || !floorSetEqual(successor, existing) {
			if err := store.CommitFloors(successor, rootBytes(verified.rootChain)); err != nil {
				return attachCurrentFloors(store, historyUnavailable("commit successor floors failed", err))
			}
		}
		targetDecision.Outcome = combined
		targetDecision.BuildSafety = build.classification
		targetDecision.Protocol = protocol.classification
		targetDecision.metadataExpiry = verified.metadataExpiry
		targetDecision.Floors = successor
		targetDecision.RootVersion = successor.RootVersion
		targetDecision.Notice = notice
		targetDecision.EvidenceNotice = h3EvidenceNotice
		return targetDecision
	default:
		targetDecision.Outcome = combined
		targetDecision.BuildSafety = build.classification
		targetDecision.Protocol = protocol.classification
		targetDecision.Floors = existing
		targetDecision.Notice = formatProtocolError(combined, notice)
		targetDecision.EvidenceNotice = h3EvidenceNotice
		return targetDecision
	}
}

func attachCurrentFloors(store floorPersistence, decision Decision) Decision {
	floors, err := store.ReadFloors()
	if err == nil {
		decision.Floors = floors
		decision.RootVersion = floors.RootVersion
	}
	return decision
}
