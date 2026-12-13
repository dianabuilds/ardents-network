package operator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
)

// inspectPermissionInputs works on public exports at the provisioning principal.
// The signer still requires the independently approved commitments at enrollment.
func inspectPermissionInputs(ctx context.Context, args []string, out io.Writer) int {
	report := admissionResult{"admission.inspect-permission-inputs", "input", admission.InvalidInput}
	if ctx == nil || len(args) != 3 {
		return writeAdmissionReport(out, report, string(report.Outcome))
	}
	var raw [3][]byte
	for i, path := range args {
		if ctx.Err() != nil {
			report.Outcome = admission.Canceled
			return writeAdmissionReport(out, report, string(report.Outcome))
		}
		data, err := artifacts.ReadBoundedFile(path, 1024)
		if err != nil {
			return writeAdmissionReport(out, report, string(report.Outcome))
		}
		raw[i] = data
	}
	scope, err := admission.DecodePermissionSignerScope(raw[0])
	if err != nil {
		return writeAdmissionReport(out, report, string(report.Outcome))
	}
	observed, err := admission.RegisteredInputs(raw[1], raw[2], scope.Signer)
	if err != nil || observed != scope {
		return writeAdmissionReport(out, report, string(report.Outcome))
	}
	reader, publisher := sha256.Sum256(raw[1]), sha256.Sum256(raw[2])
	if ctx.Err() != nil {
		report.Outcome = admission.Canceled
		return writeAdmissionReport(out, report, string(report.Outcome))
	}
	report.Phase = "inspected"
	report.Outcome = "inspected"
	return writeAdmissionReport(out, struct {
		admissionResult
		Reader    string `json:"reader_sha256"`
		Publisher string `json:"publisher_sha256"`
	}{report, hex.EncodeToString(reader[:]), hex.EncodeToString(publisher[:])}, "inspected", "inspected")
}
