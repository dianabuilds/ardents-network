package authorization

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

var (
	errWithdrawn = errors.New("permission enrollment unavailable")
	errExhausted = errors.New("permission grant budget exhausted")
	errConflict  = errors.New("permission enrollment conflict")
)

type inputSlot struct {
	Public     [32]byte
	Consumed   [32]byte
	Commitment [32]byte
	Receipt    []byte
}

type enrollment struct {
	Slots      [2]inputSlot
	Withdrawn  bool
	Session    [32]byte
	Sequence   uint64
	LastGrant  [32]byte
	Permission []byte
	Credit     [4]uint32
	Floor      int64
}

type journal struct {
	Scope         [32]byte
	Registrations [2][32]byte
	Floor         int64
	Revision      uint64
	Previous      [32]byte
	Roles         [2]enrollment
	RetiredKeys   *[32]byte `json:",omitempty"`
}

var bursts = [2][4]uint32{{32, 32, 0, 2}, {32, 32, 2, 2}}

// Credit uses sixtieths of a token. The last component is cold-start slots.
var perSecond = [2][4]uint32{{30, 24, 0, 1}, {30, 24, 1, 1}}

func freshCredits(role int) (credit [4]uint32) {
	for i, b := range bursts[role] {
		credit[i] = b * 60
	}
	return credit
}

func (e *enrollment) charge(role int, now int64, r request) error {
	if now < 0 || now < e.Floor {
		return errConflict
	}
	elapsed := uint64(now - e.Floor)
	amount := [4]uint32{r.maxima[0], r.maxima[1], r.maxima[2], 0}
	if r.cold {
		amount[3] = 1
	}
	next := e.Credit
	for i, rate := range perSecond[role] {
		cap := bursts[role][i] * 60
		if next[i] > cap || amount[i] > bursts[role][i] {
			return errExhausted
		}
		if rate != 0 {
			// Compare with time to saturation first, including very long idle periods.
			missing := cap - next[i]
			if elapsed >= uint64((missing+rate-1)/rate) {
				next[i] = cap
			} else {
				next[i] += uint32(elapsed) * rate
			}
		}
		cost := amount[i] * 60
		if cost > next[i] {
			return errExhausted
		}
		next[i] -= cost
	}
	e.Credit, e.Floor = next, now
	return nil
}

func (j journal) registered(key [32]byte) bool {
	for _, role := range j.Roles {
		if role.Session == key {
			return true
		}
		for _, slot := range role.Slots {
			if slot.Public == key || slot.Consumed == key {
				return true
			}
		}
	}
	return false
}

// decide works on a copy of the retained journal. Its caller must commit and
// recheck before returning any response. Replays require the original proof
// on the fresh role TLS channel and never create a new effect.
func (j *journal) decide(r request, commit [32]byte, scope admission.PermissionSignerScope, key ed25519.PrivateKey, now, end time.Time) ([]byte, bool, error) {
	if r.scope != j.Scope || r.key == scope.Signer || len(key) != ed25519.PrivateKeySize || [32]byte(key[ed25519.SeedSize:]) != scope.Signer || now.Unix() < j.Floor || !now.Before(end) {
		return nil, false, errRequest
	}
	for index := range j.Roles {
		e := &j.Roles[index]
		if e.Withdrawn {
			continue
		}

		if r.operation == grant && r.key == e.Session {
			if commit == e.LastGrant && r.sequence == e.Sequence {
				previous, err := admission.DecodePermission(e.Permission)
				if err != nil || !now.Before(previous.NotAfter) {
					return nil, false, errConflict
				}
				return bytes.Clone(e.Permission), false, nil
			}
			if e.Sequence == ^uint64(0) || r.sequence != e.Sequence+1 || r.holder == scope.Signer || j.registered(r.holder) {
				return nil, false, errConflict
			}
			if err := e.charge(index, now.Unix(), r); err != nil {
				return nil, false, err
			}
			start := now.UTC().Truncate(time.Second)
			deadline := start.Add(120 * time.Second)
			if end.Before(deadline) {
				deadline = end.UTC().Truncate(time.Second)
			}
			if !deadline.After(now) {
				return nil, false, errConflict
			}
			p := admission.Permission{NetworkID: scope.Network, IssuerNodeID: scope.Issuer, DutyGeneration: scope.Duty, PermissionID: commit, HolderKey: r.holder, NotBefore: start, NotAfter: deadline, Maxima: r.maxima, Delegated: true}
			if r.cold {
				p.BootstrapBatches = 2
			}
			copy(p.Signature[:], ed25519.Sign(key, admission.PermissionTranscript(p)))
			raw, err := admission.EncodePermission(p)
			if err != nil {
				return nil, false, err
			}
			j.Floor = now.Unix()
			e.Sequence, e.LastGrant, e.Permission = r.sequence, commit, raw
			return bytes.Clone(raw), true, nil
		}
		for i := range e.Slots {
			slot := &e.Slots[i]
			if r.operation == status && r.key == slot.Public && r.nonce == slot.Commitment && len(slot.Receipt) != 0 {
				return bytes.Clone(slot.Receipt), false, nil
			}
			if r.operation != activate {
				continue
			}
			if r.key == slot.Consumed && commit == slot.Commitment && r.session == e.Session {
				return bytes.Clone(slot.Receipt), false, nil
			}
			if r.key != slot.Public {
				continue
			}
			if j.registered(r.replacement) || j.registered(r.session) || r.replacement == scope.Signer || r.session == scope.Signer {
				return nil, false, errConflict
			}
			// Rotate only the active session and the consumed input. Carry the
			// enrollment's full remaining credit and fractional earning time.
			receipt := append([]byte("ARDPAC01"), j.Scope[:]...)
			receipt = append(receipt, commit[:]...)
			receipt = append(receipt, r.replacement[:]...)
			receipt = append(receipt, r.session[:]...)
			receipt = binary.BigEndian.AppendUint64(receipt, uint64(now.Unix()))
			receipt = append(receipt, ed25519.Sign(key, append([]byte("ardents-activation-receipt-v1\x00"), receipt...))...)
			if err := e.charge(index, now.Unix(), r); err != nil {
				return nil, false, err
			}
			j.Floor = now.Unix()
			*slot = inputSlot{Public: r.replacement, Consumed: r.key, Commitment: commit, Receipt: receipt}
			e.Session, e.Sequence, e.LastGrant, e.Permission = r.session, 0, [32]byte{}, nil
			return bytes.Clone(receipt), true, nil
		}
	}
	return nil, false, errWithdrawn
}

// eligibleResponse validates the already committed output after the separate
// Network observation. It cannot sign, debit, mutate or start another decision.
func (j *journal) eligibleResponse(r request, commitment [32]byte, response []byte, at time.Time) bool {
	if at.Unix() < j.Floor {
		return false
	}
	for _, role := range j.Roles {
		if role.Withdrawn {
			continue
		}
		if r.operation == grant && role.Session == r.key && role.LastGrant == commitment && role.Sequence == r.sequence && bytes.Equal(role.Permission, response) {
			p, err := admission.DecodePermission(response)
			return err == nil && !at.Before(p.NotBefore) && at.Before(p.NotAfter)
		}
		for _, slot := range role.Slots {
			if len(slot.Receipt) == 0 || !bytes.Equal(slot.Receipt, response) {
				continue
			}
			switch r.operation {
			case activate:
				if r.key == slot.Consumed && commitment == slot.Commitment && r.session == role.Session {
					return true
				}
			case status:
				if r.key == slot.Public && r.nonce == slot.Commitment {
					return true
				}
			}
		}
	}
	return false
}
