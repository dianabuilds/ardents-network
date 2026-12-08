package command

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/dianabuilds/ardents-network/internal/domain/custody"
)

var errMissingAuthorityBinding = errors.New("custody operation requires lowercase SHA-256 commitments")

func verifyRecord(ctx context.Context, arguments []string, output io.Writer, input custody.SecretInput) (resultErr error) {
	flags := flag.NewFlagSet("verify-record", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var root, record, environment, network, authorityRoot, kind, identity string
	flags.StringVar(&root, "vault-root", "", "exclusive custody vault root")
	flags.StringVar(&record, "record", "", "opaque vault record identifier")
	flags.StringVar(&environment, "environment-commitment", "", "environment SHA-256 commitment")
	flags.StringVar(&network, "network-commitment", "", "network SHA-256 commitment")
	flags.StringVar(&authorityRoot, "root-commitment", "", "authority-root SHA-256 commitment")
	flags.StringVar(&kind, "kind", "", "authority kind: service, name, or admission")
	flags.StringVar(&identity, "id-commitment", "", "authority identity SHA-256 commitment")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 0 || root == "" || record == "" || input == nil {
		return errors.New("verify-record requires vault-root, record, all public commitments, kind, and interactive secret input")
	}
	binding, err := commandBinding(environment, network, authorityRoot, kind, identity)
	if err != nil {
		return err
	}
	vault, err := custody.Open(custody.VaultConfig{Root: root})
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, vault.Close()) }()
	receipt, err := vault.Execute(ctx, custody.Operation{Kind: custody.OperationVerifyVaultRecord, RecordID: record, Expected: binding}, input)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(struct {
		Schema     string              `json:"schema"`
		Operation  string              `json:"operation"`
		RecordID   string              `json:"record_id"`
		State      custody.RecordState `json:"state"`
		Generation uint64              `json:"generation"`
		Revision   uint64              `json:"revision"`
		Watermarks []custody.Watermark `json:"watermarks"`
	}{Schema: "ardents-custody-verification-v1", Operation: string(receipt.Operation), RecordID: receipt.RecordID, State: receipt.State, Generation: receipt.Authority.Generation, Revision: receipt.Authority.Revision, Watermarks: receipt.Authority.Watermarks})
}

func commandBinding(environment, network, root, kind, identity string) (custody.AuthorityBinding, error) {
	var binding custody.AuthorityBinding
	if environment == "" || network == "" || root == "" || kind == "" || identity == "" {
		return custody.AuthorityBinding{}, errMissingAuthorityBinding
	}
	if err := decodeAuthorityCoordinates(&binding, environment, network, root); err != nil {
		return custody.AuthorityBinding{}, fmt.Errorf("custody operation requires lowercase SHA-256 coordinates: %w", err)
	}
	if err := decodeCommandCommitment(identity, binding.IDCommitment[:]); err != nil {
		return custody.AuthorityBinding{}, fmt.Errorf("custody operation requires a lowercase SHA-256 identity commitment: %w", err)
	}
	binding.Kind = custody.AuthorityKind(kind)
	if binding.Kind != custody.AuthorityService && binding.Kind != custody.AuthorityName && binding.Kind != custody.AuthorityAdmission {
		return custody.AuthorityBinding{}, errors.New("custody operation kind must be service, name, or admission")
	}
	return binding, nil
}

func newAuthorityBinding(mode string, kind custody.AuthorityKind, environment, network, root string) (custody.AuthorityBinding, error) {
	var binding custody.AuthorityBinding
	if err := decodeAuthorityCoordinates(&binding, environment, network, root); err != nil {
		return custody.AuthorityBinding{}, errors.New(mode + " requires lowercase public commitments")
	}
	binding.Kind = kind
	return binding, nil
}

func decodeAuthorityCoordinates(binding *custody.AuthorityBinding, environment, network, root string) error {
	for _, value := range []struct {
		text string
		dest []byte
	}{{environment, binding.Environment[:]}, {network, binding.Network[:]}, {root, binding.Root[:]}} {
		if err := decodeCommandCommitment(value.text, value.dest); err != nil {
			return err
		}
	}
	return nil
}

func decodeCommandCommitment(value string, destination []byte) error {
	decoded, err := hex.DecodeString(value)
	if err != nil || len(value) != 64 || len(decoded) != len(destination) || hex.EncodeToString(decoded) != value {
		return errors.New("invalid lowercase SHA-256 commitment")
	}
	copy(destination, decoded)
	return nil
}
