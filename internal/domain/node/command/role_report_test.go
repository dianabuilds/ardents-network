package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	noderuntime "github.com/dianabuilds/ardents-network/internal/domain/node/runtime"
)

func TestForwardingStartupReportsNetworkCleanupFailure(t *testing.T) {
	var out bytes.Buffer
	if code := startupRefusal(&out, forwardingOperation, errors.New("private startup error"), errors.New("private cleanup error")); code != 1 {
		t.Fatal("startup refusal returned wrong result", code)
	}
	var event map[string]string
	if err := json.Unmarshal(out.Bytes(), &event); err != nil || event["outcome"] != "startup-unavailable" || event["cleanup_owner"] != "network" {
		t.Fatal("cleanup failure not retained in public diagnostic", event, err)
	}
	if bytes.Contains(out.Bytes(), []byte("private")) {
		t.Fatal("diagnostic disclosed private error text")
	}
}

func TestReportCompletionPreservesFirstCleanupOwner(t *testing.T) {
	stateFailure := errors.New("private State release error")
	for _, test := range []struct {
		name        string
		result      noderuntime.InvocationCompletion
		wantOwner   string
		wantOutcome string
		wantCode    int
	}{
		{"Hosting then State", noderuntime.InvocationCompletion{
			Outcome: "failed", FirstOwner: "hosting", CleanupOwner: "hosting", AuthorityReleaseError: stateFailure,
		}, "hosting", "failed", 1},
		{"Route then State", noderuntime.InvocationCompletion{
			Outcome: "failed", FirstOwner: "route", CleanupOwner: "route", AuthorityReleaseError: stateFailure,
		}, "route", "failed", 1},
		{"Hosting only", noderuntime.InvocationCompletion{
			Outcome: "failed", FirstOwner: "hosting", CleanupOwner: "hosting",
		}, "hosting", "failed", 1},
		{"State only", noderuntime.InvocationCompletion{
			Outcome: "canceled", AuthorityReleaseError: stateFailure,
		}, "network", "failed", 1},
		{"clean cancellation", noderuntime.InvocationCompletion{Outcome: "canceled"}, "", "canceled", 130},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			code := reportCompletion(&out, forwardingOperation, test.result, func() *noderuntime.FailureDiagnostic { return nil })
			var event map[string]string
			if err := json.Unmarshal(out.Bytes(), &event); err != nil {
				t.Fatalf("decode joined event %q: %v", out.String(), err)
			}
			if code != test.wantCode || event["operation"] != forwardingOperation || event["phase"] != "joined" ||
				event["outcome"] != test.wantOutcome || event["cleanup_owner"] != test.wantOwner || event["first_owner"] != test.result.FirstOwner {
				t.Fatalf("report = %s, exit %d; want joined %s, first owner %q, cleanup owner %q, exit %d",
					out.Bytes(), code, test.wantOutcome, test.result.FirstOwner, test.wantOwner, test.wantCode)
			}
			if bytes.Contains(out.Bytes(), []byte(stateFailure.Error())) {
				t.Fatal("diagnostic disclosed private State error text")
			}
		})
	}
}

func TestForwardingWaitExpiryKeepsJoinedOutcome(t *testing.T) {
	var out bytes.Buffer
	firstFailure := func() *noderuntime.FailureDiagnostic { return nil }
	reportWaitExpired(context.Background(), &out, forwardingOperation, firstFailure)
	var event map[string]string
	if err := json.Unmarshal(out.Bytes(), &event); err != nil || event["phase"] != "retiring" || event["outcome"] != "completion-unavailable" {
		t.Fatalf("invalid wait expiry report: %v, %v", event, err)
	}

	out.Reset()
	result := noderuntime.InvocationCompletion{Outcome: "canceled", TimedOut: true}
	if code := reportCompletion(&out, forwardingOperation, result, firstFailure); code != 1 || out.Len() != 0 {
		t.Fatalf("timed-out Forwarding projected another report: %d, %q", code, out.String())
	}
	if code := reportCompletion(&out, "node.join", result, firstFailure); code != 1 || !bytes.Contains(out.Bytes(), []byte(`"phase":"joined"`)) {
		t.Fatalf("timed-out JOIN lost the joined report: %d, %q", code, out.String())
	}
}
