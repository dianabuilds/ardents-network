//go:build linux

package networksigning

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/node/provisioning/networkdraft"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	provisionfixture "github.com/dianabuilds/ardents-network/tests/networkfixture"
)

func TestNetworkSigningIndependentRecordAndBinding(t *testing.T) {
	p, key, _, reference := provisionfixture.RecordSigningPlan(t)
	from, _ := networkdraft.ParseTime(p["valid_from"].(string))
	until, _ := networkdraft.ParseTime(p["valid_until"].(string))
	admit := func(raw, prepared []byte, pin string) *networkSigning {
		t.Helper()
		s, err := admitNetworkSigning("sign-initial-node-record", raw, prepared, pin)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	// Each selected Carrier is signed from the independent fixture transcript.
	// The prepared message and the pin come from that transcript, not from the
	// declaration under test.
	var raw, message []byte
	var digest [32]byte
	var s *networkSigning
	for _, carrier := range []string{"ardents-carrier-tcp-tls-v2", "ardents-carrier-quic-v2"} {
		plan := provisionfixture.RecordPlan(key.Public().(ed25519.PublicKey))
		plan["carrier"] = carrier
		declaration := provisionfixture.SigningDeclaration(t, "node-record", plan, reference)
		f, err := networkfixture.BuildRecord(networkfixture.RecordSpec{NetworkID: [32]byte{1}, NodeID: [32]byte{2}, Generation: 1, ValidFrom: from, ValidUntil: until, Family: "family-one", Endpoint: "127.0.0.1:4401", Carrier: carrier, Capability: 2, Capacity: 3, PrivateKey: key})
		if err != nil {
			t.Fatal(carrier, err)
		}
		prepared := f.Raw[:len(f.Raw)-ed25519.SignatureSize]
		sum := sha256.Sum256(prepared)
		signed, err := admitNetworkSigning("sign-initial-node-record", declaration, prepared, hex.EncodeToString(sum[:]))
		if err != nil {
			t.Fatal("selected Carrier binding refused", carrier, err)
		}
		outputs, signErr := signed.sign(key, reference)
		if signErr != nil || len(outputs) != 1 || outputs[0].name != "node-record.bin" || !bytes.Equal(outputs[0].raw, f.Raw) {
			t.Fatal("independent signature transcript mismatch", carrier, signErr)
		}
		if carrier == "ardents-carrier-tcp-tls-v2" {
			raw, message, digest, s = declaration, prepared, sum, signed
		}
	}
	for _, fault := range []string{"prepared", "pin", "mixed", "duplicate", "trailing", "wrong-purpose", "fraction", "unknown", "other-carrier"} {
		t.Run(fault, func(t *testing.T) {
			r, prepared, pin := bytes.Clone(raw), bytes.Clone(message), hex.EncodeToString(digest[:])
			switch fault {
			case "prepared":
				prepared[0] ^= 1
			case "pin":
				pin = provisionfixture.PlanIdentifier(99)
			case "mixed":
				r = bytes.Replace(r, []byte(`"record":`), []byte(`"epoch":{},"record":`), 1)
			case "duplicate":
				r = bytes.Replace(r, []byte(`"schema":`), []byte(`"schema":"duplicate","schema":`), 1)
			case "trailing":
				r = append(r, []byte(" null")...)
			case "wrong-purpose":
				r = provisionfixture.SigningDeclaration(t, "epoch", p, reference)
			case "fraction":
				r = bytes.Replace(r, []byte("05:30:00Z"), []byte("05:30:00.1Z"), 1)
			case "unknown":
				r = bytes.Replace(r, []byte(`"record":`), []byte(`"private":true,"record":`), 1)
			case "other-carrier":
				// The other selected Carrier is valid, but it is not the Record
				// whose prepared message and pin are presented.
				r = bytes.ReplaceAll(r, []byte("ardents-carrier-tcp-tls-v2"), []byte("ardents-carrier-quic-v2"))
			}
			if _, err := admitNetworkSigning("sign-initial-node-record", r, prepared, pin); err == nil {
				t.Fatal("invalid binding accepted")
			}
			if _, err := admit(raw, message, hex.EncodeToString(digest[:])).sign(key, reference); err != nil {
				t.Fatal("healthy control", err)
			}
		})
	}
	wrong := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{72}, 32))
	if _, err := s.sign(wrong, reference); err == nil {
		t.Fatal("foreign key signed")
	}
	for _, now := range []time.Time{reference.Add(-time.Minute - time.Nanosecond), reference.Add(5*time.Minute + time.Nanosecond), from.Add(-time.Nanosecond), until} {
		if _, err := s.sign(key, now); err == nil {
			t.Fatal("invalid actual time signed", now)
		}
	}
	for _, change := range []struct{ from, until, ref time.Time }{
		{from, until, from.Add(-time.Second)}, {from, until, until}, {from, from.Add(7*24*time.Hour + time.Second), reference},
	} {
		q := *s
		q.from, q.until, q.reference = change.from, change.until, change.ref
		if q.checkTime(reference) == nil {
			t.Fatal("invalid interval accepted")
		}
	}
}

func TestNetworkSigningPrivateEncoding(t *testing.T) {
	_, key, _, _ := provisionfixture.RecordSigningPlan(t)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(der)
	raw := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	defer clear(raw)
	parsed, err := parseNetworkSigningKey(raw)
	if err != nil || !bytes.Equal(parsed, key) {
		t.Fatal("valid key", err)
	}
	clear(parsed)
	for _, bad := range [][]byte{nil, append(bytes.Clone(raw), ' '), append([]byte("prefix\n"), raw...), append(bytes.Clone(raw), raw...), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte{1, 2}}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: append(bytes.Clone(der), 0)})} {
		got, err := parseNetworkSigningKey(bad)
		clear(got)
		clear(bad)
		if err == nil {
			t.Fatal("malformed key accepted")
		}
	}
}

func TestNetworkSigningIndependentEpochOrdering(t *testing.T) {
	plan, stateKey, inputs, f, reference := provisionfixture.EpochPlan(t)
	defer clear(stateKey)
	_, message, err := networkdraft.Prepare("prepare-initial-epoch", provisionfixture.PlanJSON(t, plan))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(message)
	s, err := admitNetworkSigning("sign-initial-epoch", provisionfixture.SigningDeclaration(t, "epoch", plan, reference), message, hex.EncodeToString(digest[:]))
	if err != nil {
		t.Fatal(err)
	}
	outputs, err := s.sign(stateKey, reference)
	if err != nil || len(outputs) != 5 || outputs[0].name != "epoch.bin" || !bytes.Equal(outputs[0].raw, f.Raw) {
		t.Fatal("independent Epoch transcript", err)
	}
	for i := range inputs {
		if outputs[1+i].name != fmt.Sprintf("input-%02d.bin", i) || !bytes.Equal(outputs[1+i].raw, inputs[i]) || outputs[3+i].name != fmt.Sprintf("material-%02d.bin", i) || !bytes.Equal(outputs[3+i].raw, f.Materials[i]) {
			t.Fatal("Source input/accepted View order differs", i)
		}
	}
}
