//go:build !connection_limits

package connection

import (
	"crypto/sha256"
	"strings"
	"testing"
)

// Independent edition oracle for the serving v3 labels.
const (
	testServiceContextDomain       = "ardents-service-context-v3\x00"
	testAttachmentContextDomain    = "ardents-attachment-context-v3\x00"
	testInitiatorBindingDomain     = "ardents-initiator-binding-v3\x00"
	testContinuityKeyDomain        = "ardents-service-connection-continuity-key-v3\x00"
	testContinuityExporterDomain   = "ardents-service-connection-exporter-v3\x00"
	testContinuityCommitmentDomain = "ardents-service-connection-continuity-commitment-v3\x00"
	testExporterLabel              = "EXPORTER-ardents-service-connection-v3"
	testConnectionPrefix           = "ardents-service-connection-v3\x00"
)

func TestInitiatorBindingDomainV3Oracle(t *testing.T) {
	const domain = "ardents-initiator-binding-v3\x00"
	if testInitiatorBindingDomain != domain || initiatorBindingDomain != testInitiatorBindingDomain ||
		!strings.HasSuffix(initiatorBindingDomain, "\x00") ||
		strings.Contains(initiatorBindingDomain[:len(initiatorBindingDomain)-1], "\x00") {
		t.Fatalf("v3 initiator binding domain differs: %q", initiatorBindingDomain)
	}
	salt, localContext := [32]byte{7, 8, 9}, [32]byte{10, 11, 12}
	wantTranscript := append([]byte(testInitiatorBindingDomain), salt[:]...)
	wantTranscript = append(wantTranscript, localContext[:]...)
	want := sha256.Sum256(wantTranscript)
	if got := deriveInitiatorBinding(salt, localContext); got != want {
		t.Fatal("v3 initiator binding transcript differs from the independent literal")
	}
}
