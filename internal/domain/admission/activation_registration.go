package admission

import (
	"bytes"

	"encoding/hex"
	"encoding/json"
	"errors"
)

// ActivationRegistration contains only the two unopened public keys and their
// enrollment role. The original private inputs stay at the Endpoint.
type ActivationRegistration struct {
	Schema         string    `json:"schema"`
	Network        string    `json:"network"`
	Issuer         string    `json:"issuer"`
	DutyGeneration uint64    `json:"duty_generation"`
	Role           string    `json:"role"`
	PublicKeys     [2]string `json:"public_keys"`
}

// RegisteredInputs decodes the original Endpoint
// exports for the closed Reader and Publisher. It grants no live Permission.
func RegisteredInputs(reader, publisher []byte, signer [32]byte) (PermissionSignerScope, error) {
	var scope PermissionSignerScope
	var seen = map[[32]byte]bool{signer: true}
	for i, raw := range [][]byte{reader, publisher} {
		if len(raw) > 1024 {
			return PermissionSignerScope{}, errors.New("activation registration exceeds limit")
		}
		var reg ActivationRegistration
		if err := json.Unmarshal(raw, &reg); err != nil {
			return PermissionSignerScope{}, errors.New("invalid activation registration")
		}
		canonical, err := json.Marshal(reg)
		if err != nil || !bytes.Equal(append(canonical, '\n'), raw) || reg.Schema != "ardents-admission-registration-v1" || reg.Role != [2]string{"reader", "publisher"}[i] || reg.DutyGeneration == 0 {
			return PermissionSignerScope{}, errors.New("invalid activation role registration")
		}
		network, ok := registrationKey(reg.Network)
		issuer, valid := registrationKey(reg.Issuer)
		if !ok || !valid {
			return PermissionSignerScope{}, errors.New("invalid activation duty identity")
		}
		current := PermissionSignerScope{Network: network, Issuer: issuer, Duty: reg.DutyGeneration, Signer: signer}
		if i != 0 && scope != current {
			return PermissionSignerScope{}, errors.New("activation registrations select different duties")
		}
		scope = current
		for _, encoded := range reg.PublicKeys {
			key, ok := registrationKey(encoded)
			if !ok || seen[key] {
				return PermissionSignerScope{}, errors.New("invalid or reused activation key")
			}
			seen[key] = true
		}
	}
	if _, err := scope.Encode(); err != nil {
		return PermissionSignerScope{}, err
	}
	return scope, nil
}

func registrationKey(s string) ([32]byte, bool) {
	var key [32]byte
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != len(key) || hex.EncodeToString(raw) != s {
		return key, false
	}
	copy(key[:], raw)
	return key, key != [32]byte{}
}
