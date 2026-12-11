//go:build linux

package endpoint

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

// The registration contains only public input for the authorization role.
// The protected seeds remain separate so activation can consume one slot
// without reading or rewriting its spare.
type activationRegistration struct {
	Schema         string    `json:"schema"`
	Network        string    `json:"network"`
	Issuer         string    `json:"issuer"`
	DutyGeneration uint64    `json:"duty_generation"`
	Role           string    `json:"role"`
	PublicKeys     [2]string `json:"public_keys"`
}

func prepareActivationInputs(ctx context.Context, directory *os.File, roles []string, facts admission.AuthorityFacts) (result error) {
	root, err := os.OpenRoot(directory.Name())
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, root.Close()) }()
	original, err := directory.Stat()
	if err != nil {
		return err
	}
	current, err := root.Stat(".")
	if err != nil || !os.SameFile(original, current) {
		return errors.New("Admission activation directory changed")
	}
	for _, role := range roles {
		registration := activationRegistration{Schema: "ardents-admission-registration-v1", Network: hex.EncodeToString(facts.NetworkID[:]),
			Issuer: hex.EncodeToString(facts.IssuerNodeID[:]), DutyGeneration: facts.IssuerDutyGeneration, Role: role}
		for i, slot := range []string{"first", "spare"} {
			if err := ctx.Err(); err != nil {
				return err
			}
			public, private, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				return err
			}
			err = writeActivationFile(root, role+"-"+slot+".seed", private[:ed25519.SeedSize])
			clear(private)
			if err != nil {
				return err
			}
			registration.PublicKeys[i] = hex.EncodeToString(public)
		}
		// Both seed entries must survive a crash before their public keys
		// can be registered with the authority.
		if err := directory.Sync(); err != nil {
			return err
		}
		raw, err := json.Marshal(registration)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := writeActivationFile(root, role+"-registration.json", append(raw, '\n')); err != nil {
			return err
		}
	}
	return directory.Sync()
}

func writeActivationFile(root *os.Root, name string, raw []byte) error {
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(raw)
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}
