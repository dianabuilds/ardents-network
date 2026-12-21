//go:build connection_limits

package wire

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// This oracle spells every ADR-0143 D7 Connection literal and canonical byte
// independently of production constants. It grants no authority or readiness.
func TestLimitedEditionV4CanonicalOracle(t *testing.T) {
	const (
		prefix         = "ardents-service-connection-v4\x00"
		profile        = "ardents-service-connection-profile-v4"
		exporterLabel  = "EXPORTER-ardents-service-connection-v4"
		serviceDomain  = "ardents-service-context-v4\x00"
		attachDomain   = "ardents-attachment-context-v4\x00"
		nonceDomain    = "ardents-service-connection-nonce-v4\x00"
		continuityDom  = "ardents-service-connection-continuity-v4\x00"
		keyDomain      = "ardents-service-connection-continuity-key-v4\x00"
		exporterDomain = "ardents-service-connection-exporter-v4\x00"
		commitDomain   = "ardents-service-connection-continuity-commitment-v4\x00"
	)
	if connectionPrefix != prefix || version != uint16(4) || Profile != profile || ExporterLabel != exporterLabel {
		t.Fatalf("v4 edition identity differs: %q %d %q %q", connectionPrefix, version, Profile, ExporterLabel)
	}
	if serviceContextDomain != serviceDomain || attachmentContextDomain != attachDomain ||
		continuityNonceDomain != nonceDomain || continuityMACDomain != continuityDom ||
		continuityKeyDomain != keyDomain || continuityExporterDomain != exporterDomain ||
		continuityCommitmentDomain != commitDomain {
		t.Fatal("v4 transcript domain differs from the independent literal")
	}
	for name, value := range map[string]string{
		"prefix": prefix, "profile": profile, "exporter label": exporterLabel,
		"service context": serviceDomain, "attachment context": attachDomain,
		"nonce": nonceDomain, "continuity": continuityDom, "key": keyDomain,
		"exporter": exporterDomain, "commitment": commitDomain,
	} {
		wantNUL := name != "profile" && name != "exporter label"
		if strings.HasSuffix(value, "\x00") != wantNUL ||
			strings.Contains(strings.TrimSuffix(value, "\x00"), "\x00") {
			t.Fatalf("%s NUL placement differs from D7: %q", name, value)
		}
	}

	envelope := func(kind byte, payload []byte) []byte {
		body := []byte{0, 4, kind, byte(len(profile))}
		body = append(body, profile...)
		body = append(body, payload...)
		wire := binary.BigEndian.AppendUint16([]byte(prefix), uint16(len(body)))
		return append(wire, body...)
	}
	challenge := Challenge{Network: [32]byte{1}, Target: [32]byte{2}, InstanceGeneration: 3,
		Context: [32]byte{4}, Nonce: [32]byte{5}}
	challengePayload := append(append([]byte(nil), challenge.Network[:]...), challenge.Target[:]...)
	challengePayload = binary.BigEndian.AppendUint64(challengePayload, 3)
	challengePayload = append(challengePayload, challenge.Context[:]...)
	challengePayload = append(challengePayload, challenge.Nonce[:]...)
	proof := Proof{ChallengeDigest: sha256.Sum256(envelope(1, challengePayload)), Signature: [64]byte{6}}
	proofPayload := append(append([]byte(nil), proof.ChallengeDigest[:]...), proof.Signature[:]...)

	key, context, exporter := [32]byte{7}, [32]byte{8}, [32]byte{9}
	nonceMAC := hmac.New(sha256.New, key[:])
	nonceMAC.Write([]byte(nonceDomain))
	nonceMAC.Write([]byte{byte(RoleInitiator)})
	nonceMAC.Write(binary.BigEndian.AppendUint64(nil, 4))
	nonceMAC.Write(exporter[:])
	continuityTranscript := []byte{byte(RoleInitiator)}
	for _, value := range []uint64{4, 5, 6, 7} {
		continuityTranscript = binary.BigEndian.AppendUint64(continuityTranscript, value)
	}
	continuityTranscript = append(continuityTranscript, nonceMAC.Sum(nil)...)
	continuityTranscript = append(continuityTranscript, context[:]...)
	continuityTranscript = append(continuityTranscript, exporter[:]...)
	continuityMAC := hmac.New(sha256.New, key[:])
	continuityMAC.Write([]byte(continuityDom))
	continuityMAC.Write(continuityTranscript)
	continuity := Continuity{Role: RoleInitiator, AttachmentGeneration: 4, SendBase: 5, SendEnd: 6, ReceiveNext: 7,
		Context: context, ExporterCommitment: exporter}
	copy(continuity.Nonce[:], nonceMAC.Sum(nil))
	copy(continuity.MAC[:], continuityMAC.Sum(nil))
	expectedContinuity, err := NewContinuity(key, RoleInitiator, 4, 5, 6, 7, context, exporter)
	if err != nil || expectedContinuity != continuity {
		t.Fatalf("independent v4 continuity differs: %v", err)
	}
	if err := VerifyContinuity(key, continuity, RoleInitiator, 4, context, exporter); err != nil {
		t.Fatal(err)
	}

	data := Data{AttachmentGeneration: 7, Offset: 8, Payload: []byte{9, 10}}
	dataPayload := binary.BigEndian.AppendUint64(nil, 7)
	dataPayload = binary.BigEndian.AppendUint64(dataPayload, 8)
	dataPayload = append(dataPayload, 0, 2, 9, 10)
	ordinaryAck := &Acknowledgement{AttachmentGeneration: 7, Offset: 300, Limit: 700}
	ordinaryPayload := binary.BigEndian.AppendUint64(nil, 7)
	ordinaryPayload = binary.BigEndian.AppendUint64(ordinaryPayload, 300)
	ordinaryPayload = binary.BigEndian.AppendUint64(ordinaryPayload, 700)
	receipt := &Acknowledgement{AttachmentGeneration: 7, Offset: 10, Terminal: true}
	confirmation := &Acknowledgement{AttachmentGeneration: 7, Offset: 10, Terminal: true, TerminalConfirmation: true}
	terminal := &Terminal{AttachmentGeneration: 7, Offset: 10}
	receiptPayload := append(append(binary.BigEndian.AppendUint64(nil, 7), binary.BigEndian.AppendUint64(nil, 10)...), 1)
	confirmationPayload := append(append(binary.BigEndian.AppendUint64(nil, 7), binary.BigEndian.AppendUint64(nil, 10)...), 2)
	terminalPayload := append(binary.BigEndian.AppendUint64(nil, 7), binary.BigEndian.AppendUint64(nil, 10)...)

	cases := []struct {
		name   string
		record Record
		wire   []byte
	}{
		{"challenge", Record{Challenge: &challenge}, envelope(1, challengePayload)},
		{"proof", Record{Proof: &proof}, envelope(2, proofPayload)},
		{"continuity", Record{Continuity: &continuity}, envelope(3, append(continuityTranscript, continuityMAC.Sum(nil)...))},
		{"data", Record{Data: &data}, envelope(4, dataPayload)},
		{"ordinary-ack-24", Record{Acknowledgement: ordinaryAck}, envelope(5, ordinaryPayload)},
		{"receipt-17", Record{Acknowledgement: receipt}, envelope(5, receiptPayload)},
		{"confirmation-17", Record{Acknowledgement: confirmation}, envelope(5, confirmationPayload)},
		{"terminal", Record{Terminal: terminal}, envelope(6, terminalPayload)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var encoded bytes.Buffer
			if err := Write(&encoded, tc.record); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(encoded.Bytes(), tc.wire) {
				t.Fatalf("canonical bytes differ:\n%x\n%x", encoded.Bytes(), tc.wire)
			}
			if len(tc.wire) != len(prefix)+2+4+len(profile)+len(tc.wire[len(prefix)+2+4+len(profile):]) {
				t.Fatal("independent envelope length differs")
			}
			decoded, err := Read(bytes.NewReader(tc.wire))
			if err != nil || !reflect.DeepEqual(decoded, tc.record) {
				t.Fatalf("decoded=%+v error=%v", decoded, err)
			}
			var replay bytes.Buffer
			if err := Write(&replay, decoded); err != nil || !bytes.Equal(replay.Bytes(), tc.wire) {
				t.Fatal("decode/re-encode changed canonical bytes", err)
			}
		})
	}
	if len(ordinaryPayload) != 24 {
		t.Fatalf("ordinary ACK payload = %d, want 24", len(ordinaryPayload))
	}
	if len(receiptPayload) != 17 || len(confirmationPayload) != 17 {
		t.Fatal("Terminal forms are not 17 bytes")
	}

	// The exporter derivation and identity transcripts use the v4 domains.
	material := make([]byte, 32)
	for i := range material {
		material[i] = byte(i)
	}
	mac := hmac.New(sha256.New, material)
	mac.Write([]byte(keyDomain))
	var wantKey [32]byte
	copy(wantKey[:], mac.Sum(nil))
	wantExporter := sha256.Sum256(append([]byte(exporterDomain), wantKey[:]...))
	wantCommitment := sha256.Sum256(append([]byte(commitDomain), wantKey[:]...))
	gotKey, gotExporter, err := DeriveExporterSecrets(material)
	if err != nil || gotKey != wantKey || gotExporter != wantExporter || ContinuityCommitment(gotKey) != wantCommitment {
		t.Fatalf("v4 exporter/key/commitment domains differ: %v", err)
	}
	identity := LogicalIdentity{Network: [32]byte{1}, Target: [32]byte{2}, Instance: [32]byte{3}, InstanceGeneration: 4,
		Publication: [32]byte{5}, Profile: [32]byte{6}, ConnectionNonce: [32]byte{7}, InitiatorBinding: [32]byte{8},
		WorkSafetyNotAfter: 9, WorkSafetyMaximum: 10, NoNewRecoveryAfter: 8}
	plaintext := [32]byte{11}
	logical, attachment, err := Contexts(identity, plaintext, 2)
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 283)
	copy(raw, serviceDomain)
	copy(raw[27:59], identity.Network[:])
	copy(raw[59:91], identity.Target[:])
	copy(raw[91:123], identity.Instance[:])
	binary.BigEndian.PutUint64(raw[123:131], identity.InstanceGeneration)
	for i, field := range [][32]byte{identity.Publication, identity.Profile, identity.ConnectionNonce, identity.InitiatorBinding} {
		copy(raw[131+32*i:163+32*i], field[:])
	}
	for i, bound := range []int64{identity.WorkSafetyNotAfter, identity.WorkSafetyMaximum, identity.NoNewRecoveryAfter} {
		binary.BigEndian.PutUint64(raw[259+8*i:267+8*i], uint64(bound))
	}
	if logical != sha256.Sum256(append(raw, []byte("ardents-application-byte-stream-v1\x00")...)) {
		t.Fatal("v4 logical transcript differs")
	}
	attachmentRaw := make([]byte, 102)
	copy(attachmentRaw, attachDomain)
	copy(attachmentRaw[30:62], logical[:])
	copy(attachmentRaw[62:94], plaintext[:])
	binary.BigEndian.PutUint64(attachmentRaw[94:102], 2)
	if attachment != sha256.Sum256(attachmentRaw) {
		t.Fatal("v4 Attachment transcript differs")
	}

	// Serving v3 grammar and every wrong Connection edition are complete
	// contradictions before Application effects.
	v3Envelope := func(kind byte, payload []byte) []byte {
		body := []byte{0, 3, kind, 37}
		body = append(body, "ardents-service-connection-profile-v3"...)
		body = append(body, payload...)
		wire := binary.BigEndian.AppendUint16([]byte("ardents-service-connection-v3\x00"), uint16(len(body)))
		return append(wire, body...)
	}
	oldOrdinary := append(binary.BigEndian.AppendUint64(nil, 7), binary.BigEndian.AppendUint64(nil, 10)...)
	for _, old := range [][]byte{
		v3Envelope(1, challengePayload),
		v3Envelope(3, append(continuityTranscript, continuityMAC.Sum(nil)...)),
		v3Envelope(4, dataPayload),
		v3Envelope(5, oldOrdinary),
		v3Envelope(6, terminalPayload),
	} {
		if _, err := Read(bytes.NewReader(old)); !errors.Is(err, ErrInvalidRecord) {
			t.Fatalf("old v3 grammar accepted or misclassified: %v", err)
		}
	}
	for _, malformed := range [][]byte{
		envelope(5, append(ordinaryPayload[:16], 3)),
		envelope(5, oldOrdinary),
		envelope(5, append(ordinaryPayload, 0)),
		envelope(5, append(binary.BigEndian.AppendUint64(nil, 0), ordinaryPayload[8:]...)),
	} {
		if _, err := Read(bytes.NewReader(malformed)); !errors.Is(err, ErrInvalidRecord) {
			t.Fatalf("wrong ACK length/generation accepted: %v", err)
		}
	}
	if err := Write(new(bytes.Buffer), Record{Acknowledgement: &Acknowledgement{
		AttachmentGeneration: 7, Offset: 10, Limit: 20, Terminal: true,
	}}); err == nil {
		t.Fatal("terminal receipt carrying a limit was encoded")
	}
	// The public-key fixture only checks the independent canonical Challenge
	// digest; it grants no Instance authority.
	private := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	defer clear(private)
	var public [32]byte
	copy(public[:], private.Public().(ed25519.PublicKey))
	proofFixture := Proof{ChallengeDigest: sha256.Sum256(envelope(1, challengePayload))}
	copy(proofFixture.Signature[:], ed25519.Sign(private, proofFixture.ChallengeDigest[:]))
	if err := verifyInstanceProof(public, challenge, proofFixture); err != nil {
		t.Fatal(err)
	}
}
