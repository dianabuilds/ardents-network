//go:build linux || darwin

package issuer

import (
	"context"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
)

// BatchResponse returns the canonical response after current-authority
// issuance and retains cancellation and uncertain retirement as errors.
func (result Result) BatchResponse(ctx context.Context) ([]byte, error) {
	if ctx == nil {
		return nil, errors.New("issuer context is unavailable")
	}
	if err := ctx.Err(); err != nil {
		clear(result.Response)
		return nil, err
	}
	_, outcome := result.Status()
	if outcome == "storage-uncertain" {
		clear(result.Response)
		return nil, errors.New("route issuer retirement uncertain")
	}
	if result.Response != nil {
		return result.Response, nil
	}
	status := admission.ClosedTokenUnavailable
	if outcome == string(quota.Exhausted) {
		status = admission.ClosedTokenExhausted
	}
	return admission.EncodeClosedTokenBatchResult(admission.ClosedTokenBatchResult{Status: status})
}
