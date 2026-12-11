//go:build linux || darwin

package admissioncli_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuance"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	nodefixture "github.com/dianabuilds/ardents-network/tests/e2e/node"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
)

func issuanceResultCommandPlan(t *testing.T) (issuancePlan, map[string]any) {
	return issuanceResultCommandPlanWithSigner(t, [32]byte{3})
}

func issuanceResultCommandPlanWithSigner(t *testing.T, signer [32]byte) (issuancePlan, map[string]any) {
	t.Helper()
	p, _ := issuanceCommandPlan(t)
	p.Binding.Signer = signer
	p.Binding.Start = time.Unix(3600, 0).UTC()
	p.Binding.End = time.Unix(7200, 0).UTC()
	if e := issuance.Initialize(t.Context(), p.Root, p.Binding); e != nil {
		t.Fatal(e)
	}
	s, e := issuance.Open(t.Context(), p.Root, p.Binding)
	if e != nil {
		t.Fatal(e)
	}
	v, e := s.Inventory()
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	_, _, b := nodefixture.AdmissionCommandFixture(t, 2, 2, 2, 1)
	b.Keys = v.Keys
	parent := filepath.Dir(p.Root)
	ledgerRoot := filepath.Join(parent, "admission")
	if e = quota.Initialize(ledgerRoot, b); e != nil {
		t.Fatal(e)
	}
	keyBinding := issuanceBindingInput{Network: admissionBindingConfig(b).Network, Issuer: admissionBindingConfig(b).Issuer, Signer: hex.EncodeToString(p.Binding.Signer[:]), Start: p.Binding.Start.Format(time.RFC3339), End: p.Binding.End.Format(time.RFC3339)}
	init := map[string]any{"admission_root": ledgerRoot, "admission_binding": admissionBindingConfig(b), "key_root": p.Root, "key_binding": keyBinding, "result_root": filepath.Join(parent, "results")}
	return p, init
}

func resultCommand(t *testing.T, operation string, plan map[string]any, collector string) (issuanceResult, error) {
	t.Helper()
	args := []string{"issuance", operation, "--config", processfixture.WriteConfig(t, plan)}
	if collector != "" {
		args = append(args, collector)
	}
	command := exec.CommandContext(t.Context(), buildNodeCommand(t), args...)
	var out, log bytes.Buffer
	command.Stdout = &out
	command.Stderr = &log
	err := command.Run()
	var r issuanceResult
	if e := json.Unmarshal(out.Bytes(), &r); e != nil {
		t.Fatal(e, &out, &log)
	}
	if bytes.Contains(log.Bytes(), []byte(plan["key_root"].(string))) {
		t.Fatal("metadata leak")
	}
	assertIssuanceDelivery(t, log.Bytes(), collector, r.Phase)
	return r, err
}
func TestOfflineTokenIssueIsRetiredBeforeConfigAccess(t *testing.T) {
	_, init := issuanceResultCommandPlan(t)
	if r, err := resultCommand(t, "initialize-results", init, ""); err != nil || r.Outcome != "initialized-results" {
		t.Fatal(r, err)
	}
	paths := []string{
		filepath.Join(init["admission_root"].(string), "admission.journal"),
		filepath.Join(init["result_root"].(string), "results.journal"),
	}
	var retained [2][]byte
	for i, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		retained[i] = raw
	}
	for _, config := range []string{filepath.Join(t.TempDir(), "missing"), processfixture.WriteConfig(t, init)} {
		cmd := exec.CommandContext(t.Context(), buildNodeCommand(t), "issuance", "issue", "--config", config)
		raw, err := cmd.Output()
		var exit *exec.ExitError
		var result issuanceResult
		if !errors.As(err, &exit) || exit.ExitCode() != 2 ||
			json.Unmarshal(raw, &result) != nil || result.Operation != "issuance" ||
			result.Phase != "input" || result.Outcome != "invalid-input" {
			t.Fatalf("retired issue command: %s, %v", raw, err)
		}
	}
	for i, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(raw, retained[i]) {
			t.Fatal("retired issue command changed a journal", err)
		}
	}
}

func TestResultInitializationReportsOTLP(t *testing.T) {
	p, init := issuanceResultCommandPlan(t)
	var mu sync.Mutex
	seen := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 32769))
		if err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		seen[r.URL.Path] = raw
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer server.Close()
	r, err := resultCommand(t, "initialize-results", init, server.URL)
	if err != nil || r.Outcome != "initialized-results" {
		t.Fatal(r, err)
	}
	mu.Lock()
	assertIssuanceOTLP(t, seen, p, "issuance.initialize-results", "open-results", "initialized-results")
	mu.Unlock()
	if r, err := resultCommand(t, "initialize-results", init, ""); err == nil || r.Outcome != "storage-unavailable" {
		t.Fatal("repeated initialization", r, err)
	}
}

func TestResultInitializationRefusesMalformedDeclarations(t *testing.T) {
	_, init := issuanceResultCommandPlan(t)
	raw, err := json.Marshal(init)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"outer alias":       strings.Replace(string(raw), `"result_root":`, `"ResultRoot":`, 1),
		"nested key alias":  strings.Replace(string(raw), `"signer":`, `"Signer":`, 1),
		"duplicate root":    strings.Replace(string(raw), `"key_root":`, `"key_root":null,"key_root":`, 1),
		"offline field":     `{"facts":{},` + string(raw[1:]),
		"noncanonical duty": strings.Replace(string(raw), `"duty":"7"`, `"duty":"07"`, 1),
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			if value == string(raw) {
				t.Fatal("mutation did not change declaration")
			}
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), buildNodeCommand(t), "issuance", "initialize-results", "--config", path)
			output, err := cmd.Output()
			var exit *exec.ExitError
			var report issuanceResult
			if !errors.As(err, &exit) || exit.ExitCode() != 2 ||
				json.Unmarshal(output, &report) != nil || report.Outcome != "invalid-input" {
				t.Fatalf("invalid declaration report %q: %v", output, err)
			}
			if _, err := os.Stat(init["result_root"].(string)); !os.IsNotExist(err) {
				t.Fatalf("result root changed: %v", err)
			}
		})
	}
}
