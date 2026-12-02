//go:build linux && network_signing_native

package endpoint

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSourcePreparationNativeCommittedPublicInputs(t *testing.T) {
	p, _, output := sourcePreparationArguments(t)
	parent := t.TempDir()
	files := []any{p["client_certificate"], p["client_root"]}
	for _, member := range p["sources"].([]map[string]any) {
		files = append(files, member["certificate"], member["root"])
	}
	for _, file := range files {
		entry := file.(map[string]any)
		path := entry["path"].(string)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(parent, filepath.Base(path))
		if err := os.WriteFile(target, raw, 0600); err != nil {
			t.Fatal(err)
		}
		entry["path"] = target
	}
	plan := filepath.Join(parent, "plan.json")
	writeSourcePreparationPlan(t, plan, p)
	if _, err := PrepareSourceTrust(t.Context(), plan, output, nil); err != nil {
		t.Fatal(err)
	}
	certificate := p["client_certificate"].(map[string]any)["path"].(string)
	original, err := os.ReadFile(certificate)
	if err != nil {
		t.Fatal(err)
	}
	published, err := os.ReadFile(filepath.Join(output, "client-certificate.pem"))
	if err != nil || !bytes.Equal(published, original) {
		t.Fatal("published certificate differs", err)
	}
	changedPlan := output + "-changed-plan"
	swapPlan := func(phase string, _ *os.File) {
		if phase != "inputs-read" {
			return
		}
		if err := os.Rename(plan, plan+".original"); err != nil {
			t.Fatal(err)
		}
		writeSourcePreparationPlan(t, plan, p)
	}
	if receipt, err := PrepareSourceTrust(t.Context(), plan, changedPlan, swapPlan); err == nil || receipt != nil {
		t.Fatal("replacement plan with identical bytes authorized publication")
	}
	if _, err := os.Lstat(changedPlan); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("replacement plan produced output", err)
	}
	if err := os.WriteFile(certificate, []byte("different"), 0600); err != nil {
		t.Fatal(err)
	}
	refused := output + "-refused"
	if receipt, err := PrepareSourceTrust(t.Context(), plan, refused, nil); !errors.Is(err, errSourceTrustPreparation) || receipt != nil {
		t.Fatal("substituted public input accepted", err)
	}
	if _, err := os.Lstat(refused); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refusal produced output", err)
	}
}
