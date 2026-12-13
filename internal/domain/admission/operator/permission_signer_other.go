//go:build !linux

package operator

import (
	"context"
	"io"
)

func preparePermissionSigner(_ context.Context, _ []string, out io.Writer) int {
	report := admissionResult{"admission.prepare-permission-signer", "input", "unsupported-platform"}
	return writeAdmissionReport(out, report, string(report.Outcome))
}

func enrollPermissionInputs(_ context.Context, _ []string, out io.Writer) int {
	report := admissionResult{"admission.enroll-permission-inputs", "input", "unsupported-platform"}
	return writeAdmissionReport(out, report, string(report.Outcome))
}

func withdrawPermissionEnrollment(_ context.Context, _ []string, out io.Writer) int {
	report := admissionResult{"admission.withdraw-permission-enrollment", "input", "unsupported-platform"}
	return writeAdmissionReport(out, report, string(report.Outcome))
}
