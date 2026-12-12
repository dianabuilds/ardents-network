//go:build linux && endpoint_release_signing_native

package endpointinstalled_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/release"
)

// TestEndpointReleaseNativeSigning uses temporary fixture keys, never operational
// authority. It exercises the real producers and verifies their emitted bytes
// through a separate Release history; it does not establish initial provenance.
func TestEndpointReleaseNativeSigning(t *testing.T) {
	parent := os.Getenv("ARDENTS_RELEASE_NATIVE_ROOT")
	if os.Geteuid() != 0 || !filepath.IsAbs(parent) || filepath.Clean(parent) != parent {
		t.Fatal("invalid environment: root and a trusted absolute ARDENTS_RELEASE_NATIVE_ROOT are required")
	}
	root, err := os.MkdirTemp(parent, "endpoint-release-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	repository, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	build := func(name, source string) string {
		t.Helper()
		output := filepath.Join(root, name)
		cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-w", "-o", output, source)
		cmd.Dir = repository
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64")
		if body, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", source, err, body)
		}
		return output
	}
	keygen := build("keygen", "./scripts/prepare-qualification-release-keys.go")
	signer := build("signer", "./scripts/sign-qualification-release.go")
	program := build("ardents-linux-amd64", "./cmd/ardents-next")
	worker := build("ardents-text-linux-amd64", "./internal/application/filetransfer/worker")
	lifetime := build("ardents-worker-lifetime-linux-amd64", "./cmd/ardents-worker-lifetime")
	keys := filepath.Join(root, "keys")
	run := func(binary string, args ...string) ([]byte, error) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Dir = repository
		return cmd.CombinedOutput()
	}
	if output, err := run(keygen, keys); err != nil {
		t.Fatalf("key producer: %v\n%s", err, output)
	}
	resources := map[string][]byte{}
	for _, entry := range []struct{ name, path string }{
		{"ardents-linux-amd64", program}, {"ardents-text-linux-amd64", worker},
		{"ardents-text-reader@.service", ""}, {"ardents-text-publisher@.service", ""},
		{"ardents-text-reader.socket", ""}, {"ardents-text-publisher.socket", ""},
		{"ardents-worker-lifetime-linux-amd64", lifetime}, {"ardents-reader-lifetime@.service", ""}, {"ardents-publisher-lifetime@.service", ""}, {"ardents-worker-lifetime.conf", ""}, {"50-ardents-text.rules", ""}, {"ardents-text.conf", ""}, {"ardents-endpoint.service", ""},
	} {
		path := entry.path
		if path == "" {
			path = filepath.Join(repository, "packaging", "document-worker", entry.name)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		resources[entry.name] = body
		if entry.name != "ardents-linux-amd64" && entry.name != "ardents-text-linux-amd64" {
			if err := os.WriteFile(filepath.Join(root, entry.name), body, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	digest := func(body []byte) string { sum := sha256.Sum256(body); return hex.EncodeToString(sum[:]) }
	files := map[string]string{}
	for name, body := range resources {
		files[name] = digest(body)
	}
	descriptor, err := json.Marshal(struct {
		Schema   string            `json:"schema"`
		Platform string            `json:"platform"`
		Identity string            `json:"release_identity"`
		Version  int               `json:"release_version"`
		Files    map[string]string `json:"files"`
	}{"ardents-protected-endpoint-artifact-v2", "linux-amd64", "fixture-release", 1, files})
	if err != nil {
		t.Fatal(err)
	}
	descriptor = append(descriptor, '\n')
	descriptorPath := filepath.Join(root, "protected-endpoint.json")
	if err := os.WriteFile(descriptorPath, descriptor, 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	custom := func(body []byte) map[string]any {
		attestations := []map[string]string{}
		for _, id := range []string{"fixture-builder-1", "fixture-builder-2"} {
			attestations = append(attestations, map[string]string{"builder_identity": id, "build_identity": "fixture-build", "source_revision": "fixture-source", "build_input_commitment": "fixture-inputs", "target_sha256": digest(body)})
		}
		return map[string]any{"schema_version": 1, "profile": "ardents-h3-release-v1", "platform": "linux-amd64", "architecture": "amd64", "environment": "alpha", "network": "fixture-network", "release_identity": "fixture-release", "release_version": 1, "source_revision": "fixture-source", "build_input_commitment": "fixture-inputs", "build_identity": "fixture-build", "dependency_identity": "fixture-deps", "sbom_identity": "fixture-sbom", "attestation_policy": "two-builder", "qualification": "qualified", "build_state": "current", "protocol_phase": "announced", "build_safety_no_new_work_after": now.Add(20 * time.Minute), "build_safety_terminate_after": now.Add(40 * time.Minute), "builder_attestations": attestations}
	}
	plan := map[string]any{"schema": "ardents-qualification-release-signing-plan-v1", "network": "fixture-network", "reference_time": now, "expires": now.Add(10 * time.Minute), "endpoint": program, "descriptor": descriptorPath, "resource_root": root, "endpoint_custom": custom(resources["ardents-linux-amd64"]), "generation_custom": custom(descriptor)}
	planBytes, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	planPath := filepath.Join(root, "plan.json")
	if err := os.WriteFile(planPath, planBytes, 0600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(root, "signed")
	receipt, err := run(signer, planPath, keys, output)
	if err != nil {
		t.Fatalf("real signing: %v\n%s", err, receipt)
	}
	var report struct {
		Schema    string   `json:"schema"`
		Root      string   `json:"root_sha256"`
		Targets   []string `json:"targets"`
		Installed bool     `json:"installed_qualification"`
	}
	if err := json.Unmarshal(receipt, &report); err != nil || report.Schema != "ardents-qualification-release-signing-receipt-v1" || report.Installed {
		t.Fatalf("invalid receipt: %s: %v", receipt, err)
	}
	if len(report.Targets) != 2 || report.Targets[0] != "ardents/linux-amd64/endpoint" || report.Targets[1] != "ardents/linux-amd64/protected-endpoint" {
		t.Fatalf("unexpected signed target receipt: %v", report.Targets)
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(output, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	rootBytes := read("1.root.json")
	if report.Root != digest(rootBytes) {
		t.Fatal("receipt root differs from emitted bytes")
	}
	metadata := map[string][]byte{}
	for _, name := range []string{"timestamp.json", "1.snapshot.json", "1.targets.json"} {
		metadata["https://release.invalid/metadata/"+name] = read(name)
	}
	for _, target := range []struct {
		path string
		body []byte
	}{{"ardents/linux-amd64/endpoint", resources["ardents-linux-amd64"]}, {"ardents/linux-amd64/protected-endpoint", descriptor}} {
		verifier, err := release.Open(filepath.Join(root, fmt.Sprintf("separate-history-%x", sha256.Sum256([]byte(target.path)))))
		if err != nil {
			t.Fatal(err)
		}
		input := release.Inputs{RootBytes: rootBytes, Files: metadata, TargetPath: target.path, Artifact: target.body, Local: release.LocalEnvironment{Environment: "alpha", Network: "fixture-network", Platform: "linux-amd64", Architecture: "amd64", RefTime: now}}
		decision := verifier.Evaluate(t.Context(), input)
		if _, ok := decision.Authorization(); !ok || decision.Outcome != release.OutcomeReleaseAccepted {
			t.Fatalf("emitted %s refused: %s %v", target.path, decision.Outcome, decision.Err())
		}
		input.Artifact = bytes.Clone(target.body)
		input.Artifact[0] ^= 1
		if refused := verifier.Evaluate(t.Context(), input); refused.Outcome != release.OutcomeReleaseInvalid {
			t.Fatalf("substituted %s outcome %s", target.path, refused.Outcome)
		}
		if err := verifier.Close(); err != nil {
			t.Fatal(err)
		}
	}
	refuse := func(name, want string, candidate map[string]any) {
		t.Helper()
		body, err := json.Marshal(candidate)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, name+"-plan.json")
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(root, name+"-output")
		result, err := run(signer, path, keys, out)
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || string(result) != want+"\n" {
			t.Fatalf("%s refusal: %v: %q, want %q", name, err, result, want)
		}
		if _, err := os.Lstat(out); !os.IsNotExist(err) {
			t.Fatalf("%s refusal produced output: %v", name, err)
		}
	}
	unknown := make(map[string]any, len(plan)+1)
	for key, value := range plan {
		unknown[key] = value
	}
	unknown["unknown"] = true
	refuse("unknown-field", "release plan is invalid", unknown)
	foreign := make(map[string]any, len(plan))
	for key, value := range plan {
		foreign[key] = value
	}
	foreignCustom := custom(descriptor)
	foreignCustom["release_identity"] = "foreign-release"
	foreign["generation_custom"] = foreignCustom
	refuse("foreign-identity", "release target identities do not agree", foreign)
	missing := filepath.Join(root, "ardents-text-reader.socket")
	if err := os.Rename(missing, missing+".held"); err != nil {
		t.Fatal(err)
	}
	refuse("partial-resource", "release input open refused", plan)
	if err := os.Rename(missing+".held", missing); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ardents-text.conf"), []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	refuse("changed-resource", "enrollment program or generation binding differs", plan)
}
