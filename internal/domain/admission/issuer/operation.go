package issuer

import "github.com/dianabuilds/ardents-network/internal/domain/admission/quota"

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuance"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuerprofile/signing"
	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

// Plan fixes three independently owned non-nested roots and offline bindings.
type Plan struct {
	AdmissionRoot    string
	AdmissionBinding quota.LedgerBinding
	KeyRoot          string
	KeyBinding       issuance.Binding
	ResultRoot       string
}

// Completion records one phase without retaining raw errors or private inputs.
type Completion struct {
	Phase, Outcome string
}

// Result retains the primary operation and each acquired owner's cleanup.
// Cleanup slots follow results/profile, keys, admission/identity retirement order.
// Status projects the existing command outcome; any cleanup failure suppresses
// response export without erasing the operation or another owner's result.
type Result struct {
	Phase, Outcome string
	Response       []byte
	Cleanup        [3]Completion
}

func (r Result) Status() (phase, outcome string) {
	phase, outcome = r.Phase, r.Outcome
	for _, closed := range r.Cleanup {
		if closed.Phase != "" && closed.Outcome != "closed" {
			phase, outcome = closed.Phase, "storage-uncertain"
		}
	}
	return phase, outcome
}

func (r *Result) closeOwner(slot int, phase string, close func() error) {
	result := Completion{Phase: phase, Outcome: "closed"}
	if err := close(); err != nil {
		result.Outcome = category(err)
		r.Response = nil
	}
	r.Cleanup[slot] = result
}

func category(err error) string {
	switch {
	case errors.Is(err, issuance.ErrUncertain), errors.Is(err, quota.ErrUncertain), errors.Is(err, signing.ErrUncertain):
		return "storage-uncertain"
	case errors.Is(err, issuance.ErrUnsupported), errors.Is(err, quota.ErrUnsupported), errors.Is(err, signing.ErrUnsupported):
		return "unsupported-platform"
	case errors.Is(err, issuance.ErrBusy), errors.Is(err, quota.ErrBusy), errors.Is(err, signing.ErrBusy):
		return "busy"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "canceled"
	case errors.Is(err, issuance.ErrInvalid), errors.Is(err, quota.ErrInvalid), errors.Is(err, signing.ErrInvalid):
		return "invalid-input"
	case errors.Is(err, issuance.ErrValidity):
		return "outside-validity"
	case errors.Is(err, issuance.ErrConflict):
		return "request-conflict"
	case errors.Is(err, issuance.ErrCapacity):
		return "result-capacity"
	default:
		return "storage-unavailable"
	}
}
func (p Plan) valid() bool {
	roots := []string{p.AdmissionRoot, p.KeyRoot, p.ResultRoot}
	for i, a := range roots {
		if !pathsyntax.IsCleanAbsolute(a) {
			return false
		}
		for j, b := range roots {
			if i != j && (a == b || strings.HasPrefix(a, b+string(filepath.Separator))) {
				return false
			}
		}
	}
	return true
}

// Initialize creates only a fresh result root against existing ledger and keys.
func Initialize(ctx context.Context, p Plan) Result {
	return execute(ctx, p, nil, admission.Facts{}, 0, true)
}

// Issue opens all owners before any debit and closes them in reverse order.
func Issue(ctx context.Context, p Plan, raw []byte, f admission.Facts, kind quota.Kind) Result {
	return execute(ctx, p, raw, f, kind, false)
}
func execute(ctx context.Context, p Plan, raw []byte, f admission.Facts, kind quota.Kind, initialize bool, checks ...func() (time.Time, error)) (r Result) {
	r = Result{Phase: "input", Outcome: "invalid-input"}
	if !issuance.Supported() {
		r.Outcome = "unsupported-platform"
		return r
	}
	if ctx == nil || !p.valid() {
		return r
	}
	if ctx.Err() != nil {
		r.Outcome = "canceled"
		return r
	}
	if len(checks) > 0 {
		defer func() {
			if r.Response == nil {
				return
			}
			if _, err := checks[0](); err != nil {
				clear(r.Response)
				r.Response = nil
				r.Phase = "authority"
				r.Outcome = "authority-unavailable"
			}
		}()
	}
	r.Phase = "open-admission"
	ledger, err := quota.Open(p.AdmissionRoot, p.AdmissionBinding)
	if err != nil {
		r.Outcome = category(err)
		return r
	}
	defer r.closeOwner(2, "close-admission", ledger.Close)
	r.Phase = "open-keys"
	store, err := issuance.Open(ctx, p.KeyRoot, p.KeyBinding)
	if err != nil {
		r.Outcome = category(err)
		return r
	}
	defer r.closeOwner(1, "close-keys", store.Close)
	r.Phase = "open-results"
	if initialize {
		err = issuance.InitializeResults(ctx, p.ResultRoot, store, p.AdmissionBinding)
		r.Outcome = "initialized-results"
		if err != nil {
			r.Outcome = category(err)
		}
		return r
	}
	results, err := issuance.OpenResults(ctx, p.ResultRoot, store, p.AdmissionBinding)
	if err != nil {
		r.Outcome = category(err)
		return r
	}
	defer r.closeOwner(0, "close-results", results.Close)
	return issueWithOwners(ctx, ledger, results, raw, f, kind, checks...)
}

// One debit/sign/result path is shared by finite offline and retained live use.
// All external observations occur outside the owners' transaction locks.
func issueWithOwners(ctx context.Context, ledger *quota.Ledger, results issuance.ResultStore, raw []byte, f admission.Facts, kind quota.Kind, checks ...func() (time.Time, error)) (r Result) {
	recheck := func() bool {
		if len(checks) == 0 {
			return true
		}
		now, err := checks[0]()
		if err != nil {
			r.Phase = "authority"
			r.Outcome = "authority-unavailable"
			clear(r.Response)
			r.Response = nil
			return false
		}
		f.Now = now.UTC().Truncate(time.Second)
		return true
	}
	if !recheck() {
		return r
	}
	r.Phase = "debit"
	debit := ledger.DebitVerified
	if len(checks) != 0 {
		debit = func(ctx context.Context, raw []byte, facts admission.Facts, kind quota.Kind) (admission.Outcome, quota.DebitConfirmation) {
			return ledger.DebitObserved(ctx, raw, facts, kind, checks[0])
		}
	}
	outcome, confirmation := debit(ctx, raw, f, kind)
	if outcome != quota.Debited && outcome != quota.AlreadyDebited {
		r.Outcome = string(outcome)
		return r
	}
	if !recheck() {
		return r
	}
	r.Phase = "issue"
	response, replay, err := results.Issue(ctx, confirmation, f.Now)
	if err != nil {
		r.Outcome = category(err)
		return r
	}
	r.Outcome = "issued-offline"
	if replay {
		r.Outcome = "already-issued"
	}
	r.Response = response
	if !recheck() {
		return r
	}
	return r
}
