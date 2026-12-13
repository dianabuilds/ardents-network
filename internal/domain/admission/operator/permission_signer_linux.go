//go:build linux

package operator

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/authorization"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
)

// preparePermissionSigner creates the duty-bound signer before any Endpoint
// can select it from State. Enrollment is a separate once-only operation.
func preparePermissionSigner(ctx context.Context, args []string, out io.Writer) int {
	report := admissionResult{"admission.prepare-permission-signer", "input", admission.InvalidInput}
	if len(args) != 4 || ctx == nil {
		return writeAdmissionReport(out, report, string(report.Outcome))
	}
	network, nOK := publicDigest(args[0])
	issuer, iOK := publicDigest(args[1])
	duty, err := strconv.ParseUint(args[2], 10, 64)
	if !nOK || !iOK || duty == 0 || err != nil || strconv.FormatUint(duty, 10) != args[2] {
		return writeAdmissionReport(out, report, string(report.Outcome))
	}
	if ctx.Err() != nil {
		report.Outcome = admission.Canceled
		return writeAdmissionReport(out, report, string(report.Outcome))
	}
	digest, err := prepareSignerInventory(ctx, network, issuer, duty, args[3])
	if err != nil {
		return signerPreparationFailure(ctx, out, report)
	}
	report.Phase = "prepared"
	report.Outcome = "prepared"
	return writeAdmissionReport(out, struct {
		admissionResult
		RequestSHA256 string `json:"request_sha256"`
	}{report, hex.EncodeToString(digest[:])}, "prepared", "prepared")
}
func prepareSignerInventory(ctx context.Context, network, issuer [32]byte, duty uint64, path string) ([32]byte, error) {
	if os.Geteuid() != 0 {
		return [32]byte{}, artifacts.ErrInput
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return [32]byte{}, err
	}
	defer clear(private)
	scope := admission.PermissionSignerScope{Network: network, Issuer: issuer, Duty: duty, Signer: [32]byte(public)}
	request, err := scope.Encode()
	if err != nil {
		return [32]byte{}, err
	}
	err = artifacts.PublishPrivate(ctx, path, []artifacts.Content{{Name: "permission-signer.seed", Data: private[:ed25519.SeedSize]}, {Name: "delegation-request.bin", Data: request}}, ctx.Err, nil)
	return sha256.Sum256(request), err
}
func enrollPermissionInputs(ctx context.Context, args []string, out io.Writer) int {
	report := admissionResult{"admission.enroll-permission-inputs", "input", admission.InvalidInput}
	if len(args) != 5 || ctx == nil {
		return writeAdmissionReport(out, report, string(report.Outcome))
	}
	reader, ok := publicDigest(args[2])
	publisher, ok2 := publicDigest(args[4])
	if !ok || !ok2 {
		return writeAdmissionReport(out, report, string(report.Outcome))
	}
	if err := enrollSignerInventory(ctx, args[0], args[1], args[3], [2][32]byte{reader, publisher}); err != nil {
		return signerPreparationFailure(ctx, out, report)
	}
	report.Phase = "enrolled"
	report.Outcome = "enrolled"
	return writeAdmissionReport(out, report, "enrolled", "enrolled")
}
func signerPreparationFailure(ctx context.Context, out io.Writer, r admissionResult) int {
	r.Outcome = "preparation-refused"
	if ctx.Err() != nil {
		r.Outcome = admission.Canceled
	}
	return writeAdmissionReport(out, r, string(r.Outcome))
}
func publicDigest(s string) ([32]byte, bool) {
	var d [32]byte
	if len(s) != 64 {
		return d, false
	}
	_, err := hex.Decode(d[:], []byte(s))
	return d, err == nil && d != [32]byte{} && hex.EncodeToString(d[:]) == s
}
func enrollSignerInventory(ctx context.Context, root, readerPath, publisherPath string, pins [2][32]byte) (result error) {
	if ctx.Err() != nil || os.Geteuid() != 0 || !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return artifacts.ErrInput
	}
	request, err := artifacts.OpenProtectedInput(ctx, filepath.Join(root, "delegation-request.bin"), 512, false)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, request.Close(), ctx.Err()) }()
	scope, err := admission.DecodePermissionSignerScope(request.Bytes())
	if err != nil {
		return err
	}
	seed, err := artifacts.OpenProtectedInput(ctx, filepath.Join(root, "permission-signer.seed"), ed25519.SeedSize, true)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, seed.Close()) }()
	if len(seed.Bytes()) != ed25519.SeedSize {
		return artifacts.ErrInput
	}
	key := ed25519.NewKeyFromSeed(seed.Bytes())
	matched := [32]byte(key[ed25519.SeedSize:]) == scope.Signer
	clear(key)
	if !matched {
		return artifacts.ErrInput
	}
	reader, err := artifacts.OpenProtectedInput(ctx, readerPath, 1024, false)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, reader.Close()) }()
	publisher, err := artifacts.OpenProtectedInput(ctx, publisherPath, 1024, false)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, publisher.Close()) }()
	if sha256.Sum256(reader.Bytes()) != pins[0] || sha256.Sum256(publisher.Bytes()) != pins[1] {
		return artifacts.ErrInput
	}
	initial, checkpoint, err := authorization.InitialHistory(scope, reader.Bytes(), publisher.Bytes())
	if err != nil {
		return err
	}
	return artifacts.PublishPrivate(ctx, filepath.Join(root, "enrollments"), []artifacts.Content{
		{Name: "reader-registration.json", Data: reader.Bytes()}, {Name: "publisher-registration.json", Data: publisher.Bytes()},
		{Name: "snapshot-0", Data: initial}, {Name: "current", Data: checkpoint}, {Name: "lock", Data: []byte("ardents-permission-authorization-lock-v1\n")},
	}, func() error {
		return errors.Join(request.Check(ctx), seed.Check(ctx), reader.Check(ctx), publisher.Check(ctx))
	}, nil)
}

func withdrawPermissionEnrollment(ctx context.Context, args []string, out io.Writer) int {
	report := admissionResult{"admission.withdraw-permission-enrollment", "input", admission.InvalidInput}
	if ctx == nil || len(args) != 2 && len(args) != 3 {
		return writeAdmissionReport(out, report, string(report.Outcome))
	}
	pin, ok := publicDigest(args[1])
	if !ok {
		return writeAdmissionReport(out, report, string(report.Outcome))
	}
	var journal string
	if len(args) == 3 {
		if !filepath.IsAbs(args[2]) || filepath.Clean(args[2]) != args[2] {
			return writeAdmissionReport(out, report, string(report.Outcome))
		}
		journal = args[2]
	}
	if err := withdrawRegistered(ctx, args[0], pin, journal); err != nil {
		return signerPreparationFailure(ctx, out, report)
	}
	report.Phase, report.Outcome = "committed", "withdrawn"
	return writeAdmissionReport(out, report, "withdrawn", "withdrawn")
}

func withdrawRegistered(ctx context.Context, path string, pin [32]byte, journal string) (result error) {
	request, err := artifacts.OpenProtectedInput(ctx, filepath.Join(path, "delegation-request.bin"), 512, false)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, request.Close()) }()
	scope, err := admission.DecodePermissionSignerScope(request.Bytes())
	if err != nil {
		return err
	}
	var signer *authorization.Store
	if journal == "" {
		signer, err = authorization.Open(ctx, path, scope)
	} else {
		signer, err = authorization.OpenInstalled(ctx, path, journal, scope)
	}
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, signer.Close()) }()
	if err := request.Check(ctx); err != nil {
		return err
	}
	return signer.Withdraw(ctx, pin)
}
