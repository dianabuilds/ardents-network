package infrastructure

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

func TestDescriptorArtifactIndependentBytesAndRoleSeparation(t *testing.T) {
	program, template := []byte("Descriptor program"), []byte("Descriptor unit")
	p, u := sha256.Sum256(program), sha256.Sum256(template)
	want := []byte(fmt.Sprintf("{\"schema\":\"ardents-infrastructure-artifact-v1\",\"platform\":\"linux-amd64\",\"release_identity\":\"one\",\"release_version\":3,\"invocation\":\"descriptor\",\"files\":{\"ardents-descriptor.service\":\"%s\",\"ardents-node-linux-amd64\":\"%s\"}}\n", hex.EncodeToString(u[:]), hex.EncodeToString(p[:])))
	got, err := PrepareRuntimeDescriptor("descriptor", "one", 3, program, template)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("independent Descriptor bytes %q: %v", got, err)
	}
	if _, err := ValidateRuntimeResources("descriptor", want, program, template); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"source", "forwarding", "join"} {
		if _, err := ValidateRuntimeResources(role, want, program, template); err == nil {
			t.Fatal("another invocation accepted Descriptor")
		}
	}
	for _, role := range []string{"source", "forwarding", "join"} {
		foreign, err := PrepareRuntimeDescriptor(role, "one", 3, program, template)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ValidateRuntimeResources("descriptor", foreign, program, template); err == nil {
			t.Fatal("Descriptor accepted another invocation")
		}
	}
	for _, mutation := range []struct{ before, after string }{
		{"\"descriptor\"", "\"issuer\""}, {"ardents-descriptor.service", "ardents-forwarding.service"},
		{"\"release_version\":3", "\"release_version\":0"}, {"\"files\":", "\"extra\":0,\"files\":"},
		{"\"platform\":", "\"platform\":\"linux-amd64\",\"platform\":"},
	} {
		if _, err := ValidateRuntimeResources("descriptor", []byte(strings.Replace(string(want), mutation.before, mutation.after, 1)), program, template); err == nil {
			t.Fatal("foreign or noncanonical Descriptor accepted", mutation)
		}
	}
	for _, raw := range [][]byte{nil, append(bytes.Clone(want), '\n'), bytes.TrimSpace(want), bytes.Repeat([]byte("x"), (16<<10)+1)} {
		if _, err := ValidateRuntimeResources("descriptor", raw, program, template); err == nil {
			t.Fatal("noncanonical Descriptor accepted")
		}
	}
	for _, substituted := range []struct{ program, template []byte }{{[]byte("other"), template}, {program, []byte("other")}, {nil, template}, {program, nil}} {
		if _, err := ValidateRuntimeResources("descriptor", want, substituted.program, substituted.template); err == nil {
			t.Fatal("changed Descriptor resource accepted")
		}
	}
}
