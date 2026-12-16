package node_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	networkinputs "github.com/dianabuilds/ardents-network/tests/networkfixture"
)

func TestAdmissionStandaloneCommandsIssuePresentReceiveAndReopen(t *testing.T) {
	runAdmissionCycle(t, nil)
}

func runAdmissionCycle(t *testing.T, check func(*testing.T, admission.AuthorityFacts, receiving.Receiver, string, []byte, []byte, []byte)) {
	t.Helper()
	binary := buildNodeCommand(t)
	dir := processfixture.TempDir(t)
	spec, plan, inventory := networkinputs.PrepareNetworkGenesis(t, dir)
	bundle, err := networkfixture.BuildClosed(spec)
	if err != nil {
		t.Fatal(err)
	}
	networkinputs.PrepareIssuer(t, &plan, inventory, spec, bundle.Nodes[0], sha256.Sum256(bundle.Profile))
	clock, stopClock := networkinputs.StartObservedClock(t)
	defer stopClock()
	issuerNetwork := networkinputs.SeedNetworkState(t, spec.NetworkID, spec.IssuanceAuthority, bundle, clock)
	authority, err := funding.OpenAdmissionAuthority("", &issuerNetwork)
	if err != nil {
		t.Fatal(err)
	}
	p, now, observeErr := authority.ObserveFacts()
	if err := errors.Join(observeErr, authority.Close()); err != nil {
		t.Fatal(err)
	}
	start := now.UTC().Truncate(time.Hour)
	profile := processfixture.WriteConfig(t, p)
	holderRoot := t.TempDir()
	holderConfig := map[string]any{"root": holderRoot, "profile": profile, "role": admission.AllocationUser}
	holder, closeHolder := processfixture.OpenConfiguredAdmissionConsole(t, binary, "holder", holderConfig)
	request := holder(processfixture.HolderCommand{Operation: "request", Maxima: [3]uint32{0, 5, 0}})
	if request.Outcome != "completed" {
		t.Fatal(request)
	}
	allocationConfig := map[string]any{"request": request.Request, "journal": []byte{}, "network": p.NetworkID, "authority": p.IssuanceAuthorityKey}
	decision := processfixture.RunAdmissionCommand(t, binary, "allocate", allocationConfig)
	if decision.Outcome != "unsigned-decision" || decision.Repeated || decision.Permission.Signature != [64]byte{} {
		t.Fatal("allocation signed or missing", decision)
	}
	// External Custody boundary: commit and read back the exact proposed public
	// journal before the external authority signs. This is not encrypted Custody.
	journal := filepath.Join(dir, "allocation")
	if err := os.WriteFile(journal, decision.Journal, 0600); err != nil {
		t.Fatal(err)
	}
	retained, err := os.ReadFile(journal)
	if err != nil || !bytes.Equal(retained, decision.Journal) {
		t.Fatal(err)
	}
	allocationConfig["journal"] = retained
	repeated := processfixture.RunAdmissionCommand(t, binary, "allocate", allocationConfig)
	if !repeated.Repeated || repeated.Permission != decision.Permission {
		t.Fatal("allocation retry changed")
	}
	permission := decision.Permission
	copy(permission.Signature[:], ed25519.Sign(spec.Authority, admission.PermissionTranscript(permission)))
	signed, err := admission.EncodePermission(permission)
	if err != nil {
		t.Fatal(err)
	}
	if r := holder(processfixture.HolderCommand{Operation: "import", Digest: request.Digest, Payload: signed}); r.Outcome != "completed" {
		t.Fatal(r)
	}
	challenge := token.ClosedTokenContext{NetworkID: p.NetworkID, ProfileDigest: p.Digest, IssuerNodeID: p.IssuerNodeID, ReceiverNodeID: bundle.Nodes[1].NodeID, ReceiverDutyGeneration: bundle.Nodes[1].Generation, Class: 2, WindowStart: start}
	intent := stock.IssuanceIntent{Challenges: []token.ClosedTokenContext{challenge, challenge}, Selection: stock.ExchangeBinding{ID: [32]byte{10}, ProfileDigest: p.Digest}, Bootstrap: true, Deadline: p.NotAfter}
	batch := holder(processfixture.HolderCommand{Operation: "begin", Intent: intent})
	if batch.Outcome != "completed" {
		t.Fatal(batch)
	}
	quotaJournal := filepath.Join(plan.AdmissionRoot, "admission.journal")
	resultJournal := filepath.Join(plan.ResultRoot, "results.journal")
	beforeDebit, err := os.ReadFile(quotaJournal)
	if err != nil {
		t.Fatal(err)
	}
	beforeResult, err := os.ReadFile(resultJournal)
	if err != nil {
		t.Fatal(err)
	}
	issueConfig := map[string]any{"plan": plan, "batch": batch.Request, "kind": quota.Bootstrap}
	for _, detached := range []bool{false, true} {
		if detached {
			issueConfig["profile"] = profile
		}
		cmd := exec.CommandContext(t.Context(), binary, "admission", "issue-current", "--config", processfixture.WriteConfig(t, issueConfig))
		output, err := cmd.Output()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 || len(output) != 0 {
			t.Fatalf("issue without Network (profile=%t): %q, %v", detached, output, err)
		}
	}
	afterDebit, err := os.ReadFile(quotaJournal)
	if err != nil || !bytes.Equal(afterDebit, beforeDebit) {
		t.Fatal("issue without Network changed the quota journal", err)
	}
	afterResult, err := os.ReadFile(resultJournal)
	if err != nil || !bytes.Equal(afterResult, beforeResult) {
		t.Fatal("issue without Network changed the result journal", err)
	}
	delete(issueConfig, "profile")
	issueConfig["network"] = issuerNetwork
	issued := processfixture.RunAdmissionCommand(t, binary, "issue-current", issueConfig)
	retry := processfixture.RunAdmissionCommand(t, binary, "issue-current", issueConfig)
	if issued.Outcome != "issued-offline" || retry.Outcome != "already-issued" || !bytes.Equal(issued.Response, retry.Response) {
		t.Fatal("issuance retry failed", issued.Outcome, retry.Outcome)
	}
	if r := holder(processfixture.HolderCommand{Operation: "complete", Payload: issued.Response}); r.Outcome != "completed" {
		t.Fatal(r)
	}
	presentation := stock.Presentation{NetworkID: p.NetworkID, StateGeneration: p.StateGeneration, StateDigest: p.StateDigest, ProfileDigest: p.Digest, RecipientNodeID: challenge.ReceiverNodeID, RecipientDutyGeneration: challenge.ReceiverDutyGeneration, ChannelNonce: [32]byte{11}, Deadline: p.NotAfter}
	first := holder(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2})
	second := holder(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2})
	if first.Outcome != "completed" || second.Outcome != "completed" {
		t.Fatal(first.Outcome, second.Outcome)
	}
	intent.Challenges = append(intent.Challenges, challenge)
	batch = holder(processfixture.HolderCommand{Operation: "begin", Intent: intent})
	issueConfig["batch"] = batch.Request
	issued = processfixture.RunAdmissionCommand(t, binary, "issue-current", issueConfig)
	if r := holder(processfixture.HolderCommand{Operation: "complete", Payload: issued.Response}); r.Outcome != "completed" {
		t.Fatal(r)
	}
	third := holder(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2})
	if third.Outcome != "completed" {
		t.Fatal(third)
	}
	fourth := holder(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2})
	if fourth.Outcome != "completed" {
		t.Fatal(fourth)
	}
	fifth := holder(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2})
	if fifth.Outcome != "completed" {
		t.Fatal(fifth)
	}

	closeHolder()
	reopened, closeReopened := processfixture.OpenConfiguredAdmissionConsole(t, binary, "holder", holderConfig)
	if r := reopened(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2}); r.Outcome != "refused" {
		t.Fatal("volatile stock revived")
	}
	closeReopened()
	receiver := receiving.Receiver{NetworkID: p.NetworkID, StateGeneration: p.StateGeneration, StateDigest: p.StateDigest, ProfileDigest: p.Digest, NodeID: challenge.ReceiverNodeID, DutyGeneration: challenge.ReceiverDutyGeneration}
	if check != nil {
		check(t, p, receiver, profile, third.Token, fourth.Token, fifth.Token)
	}
	receiverConfig := map[string]any{"root": t.TempDir(), "profile": profile, "receiver": receiver, "not_after": p.NotAfter}
	accept := map[string]any{"operation": "accept", "token": first.Token, "class": 2, "deadline": p.NotAfter}
	wrong := receiver
	wrong.DutyGeneration++
	foreignConfig := map[string]any{"root": t.TempDir(), "profile": profile, "receiver": wrong, "not_after": p.NotAfter}
	foreign, closeForeign := processfixture.OpenConfiguredAdmissionConsole(t, binary, "receiver", foreignConfig)
	if r := foreign(accept); r.Outcome != "refused" {
		t.Fatal("foreign duty accepted")
	}
	closeForeign()
	receive, closeReceive := processfixture.OpenConfiguredAdmissionConsole(t, binary, "receiver", receiverConfig)
	grant := receive(accept)
	if grant.Outcome != "completed" {
		t.Fatal(grant)
	}
	refill := receive(map[string]any{"operation": "refill", "token": second.Token, "remaining": 1})
	if refill.Outcome != "completed" || refill.Deadline != grant.Deadline || refill.Bytes != admission.ForwardClass.ByteLimit()+1 {
		t.Fatal("refill deadline or balance", refill.Outcome, refill.Deadline, refill.Bytes)
	}
	closeReceive()
	receive, closeReceive = processfixture.OpenConfiguredAdmissionConsole(t, binary, "receiver", receiverConfig)
	if r := receive(accept); r.Outcome != "refused" {
		t.Fatal("spend replay after reopen")
	}
	closeReceive()
}
