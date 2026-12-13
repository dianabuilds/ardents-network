package quota

import "github.com/dianabuilds/ardents-network/internal/domain/admission"

import (
	"bytes"
	"context"
	"crypto/sha256"
	"time"
)

type verifiedBatch struct {
	request, digest, permission, commitment [32]byte
	window                                  uint64
	class                                   uint8
	count                                   uint16
	maxima                                  [3]uint32
	grantStart, grantEnd                    uint64
	bootstrapLimit                          uint8
}

func verifyBatch(ctx context.Context, raw []byte, facts admission.Facts, binding LedgerBinding) (verifiedBatch, admission.Outcome) {
	var b verifiedBatch
	request, outcome := admission.InspectClosedTokenBatch(ctx, raw, facts)
	if outcome != admission.Accepted {
		return b, outcome
	}
	if !binding.matches(facts) || request.Permission.Delegated != (binding.PermissionSigner != [32]byte{}) {
		return b, admission.Binding
	}
	b.request = request.RequestID
	b.permission = request.Permission.PermissionID
	b.window = uint64(request.WindowStart.Unix())
	b.class = request.Class
	b.count = uint16(len(request.BlindedRequests))
	spki := request.SPKI[:]
	found := false
	for _, key := range binding.Keys {
		if key.Window == b.window && key.Class == b.class && bytes.Equal(key.SPKI, spki) {
			found = true
			break
		}
	}
	if !found {
		return b, admission.Binding
	}
	if ctx.Err() != nil {
		return b, admission.Canceled
	}
	b.digest = sha256.Sum256(raw)
	// The permission was decoded from these exact canonical bytes (Inspect above
	// validated them); re-encoding only to hash them again is redundant and hid
	// an ignored error (audit AD-6).
	size := admission.PermissionSize
	if request.Permission.Delegated {
		size = admission.ShortPermissionSize
		b.grantStart = uint64(request.Permission.NotBefore.Unix())
		b.grantEnd = uint64(request.Permission.NotAfter.Unix())
		b.bootstrapLimit = request.Permission.BootstrapBatches
		if !b.validAt(facts.Now) {
			return verifiedBatch{}, admission.Validity
		}
	}
	b.commitment = sha256.Sum256(raw[8 : 8+size])
	b.maxima = request.Permission.Maxima
	return b, admission.Accepted
}

func (b verifiedBatch) validAt(now time.Time) bool {
	start := time.Unix(int64(b.window), 0)
	if b.grantEnd == 0 {
		return !now.Before(start) && now.Before(start.Add(time.Hour))
	}
	return !now.Before(start) && now.Before(start.Add(31*time.Minute)) && now.Unix() >= int64(b.grantStart) && now.Unix() < int64(b.grantEnd)
}

func (b verifiedBatch) quotaKey() quotaKey {
	window := b.window
	if b.grantEnd != 0 {
		window = 0
	}
	return quotaKey{b.permission, window, b.class}
}
