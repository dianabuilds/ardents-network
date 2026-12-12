package authorization

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

const maxHistoryBytes = 16 << 10

type checkpoint struct {
	Revision uint64
	Digest   [32]byte
}

func encodeHistory(j journal) ([]byte, checkpoint, error) {
	raw, err := json.Marshal(j)
	if err != nil || len(raw) > maxHistoryBytes {
		return nil, checkpoint{}, errors.New("invalid Permission enrollment history")
	}
	return raw, checkpoint{Revision: j.Revision, Digest: sha256.Sum256(raw)}, nil
}

// InitialHistory creates the original snapshot and checkpoint for atomic
// publication together with the exact public registrations. Retained open
// never calls this operation to reconstruct a missing snapshot.
func InitialHistory(scope admission.PermissionSignerScope, reader, publisher []byte) (snapshot, guard []byte, err error) {
	checked, err := admission.RegisteredInputs(reader, publisher, scope.Signer)
	if err != nil || checked != scope {
		return nil, nil, errRequest
	}
	request, err := scope.Encode()
	if err != nil {
		return nil, nil, err
	}
	j := journal{Scope: sha256.Sum256(request), RetiredKeys: new([32]byte)}
	for role, raw := range [][]byte{reader, publisher} {
		var reg admission.ActivationRegistration
		if json.Unmarshal(raw, &reg) != nil {
			return nil, nil, errRequest
		}
		j.Registrations[role] = sha256.Sum256(raw)
		j.Roles[role].Credit = freshCredits(role)
		for i, key := range reg.PublicKeys {
			if _, err := hex.Decode(j.Roles[role].Slots[i].Public[:], []byte(key)); err != nil {
				return nil, nil, err
			}
		}
	}
	snapshot, ck, err := encodeHistory(j)
	if err != nil {
		return nil, nil, err
	}
	guard, err = json.Marshal(ck)
	return snapshot, guard, err
}

func decodeCanonical(raw []byte, value any) error {
	if len(raw) == 0 || len(raw) > maxHistoryBytes || json.Unmarshal(raw, value) != nil {
		return errConflict
	}
	canonical, err := json.Marshal(value)
	if err != nil || !bytes.Equal(raw, canonical) {
		return errConflict
	}
	return nil
}

func nextHistory(prior checkpoint, next journal) ([]byte, checkpoint, error) {
	if prior.Revision == math.MaxUint64 || next.Revision != prior.Revision {
		return nil, checkpoint{}, errConflict
	}
	next.Previous = prior.Digest
	next.Revision++
	return encodeHistory(next)
}
