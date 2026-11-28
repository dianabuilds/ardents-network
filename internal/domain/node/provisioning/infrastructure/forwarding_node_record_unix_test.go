//go:build linux || darwin

package infrastructure

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestForwardingRecordPreparationKeepsIdentityKeyAndPurposeSeparate(t *testing.T) {
	now := time.Date(2026, 10, 27, 8, 0, 0, 0, time.UTC)
	args := []string{"--network-id", strings.Repeat("01", 32), "--node-id", strings.Repeat("02", 32), "--node-key", strings.Repeat("03", 32), "--family", "declared-family", "--endpoint", "127.0.0.1:9401", "--valid-from", now.Add(-10 * time.Minute).Format(time.RFC3339), "--valid-until", now.Add(time.Hour).Format(time.RFC3339), "--capacity", "1", "--output", "/var/lib/provision/record"}
	p, path, err := nodeRecordArguments(forwardingProvisioningRole, args, now)
	if err != nil || path != "/var/lib/provision/record" || p.Node == p.PublicKey {
		t.Fatal("public identity declaration refused or collapsed", err)
	}
	prepared, err := p.prepare(forwardingProvisioningRole, now)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	_, reopened, err := decodeNodeRecordPlan(forwardingProvisioningRole, raw, now)
	if err != nil || !bytes.Equal(prepared, reopened) {
		t.Fatal("canonical public declaration changed", err)
	}
	for _, example := range []struct {
		role   nodeProvisioningRole
		schema string
	}{
		{joinProvisioningRole, "ardents-join-node-record-plan-v1"},
		{descriptorProvisioningRole, "ardents-descriptor-node-record-plan-v1"},
	} {
		if _, _, err := decodeNodeRecordPlan(example.role, raw, now); err == nil {
			t.Fatalf("%s admitted a Forwarding declaration", example.role)
		}
		other, _, err := nodeRecordArguments(example.role, args, now)
		if err != nil || other.Schema != example.schema {
			t.Fatalf("%s declaration has schema %q: %v", example.role, other.Schema, err)
		}
		otherBody, err := other.prepare(example.role, now)
		if err != nil || !bytes.Equal(prepared, otherBody) {
			t.Fatalf("%s changed the canonical Record bytes: %v", example.role, err)
		}
	}
	for _, change := range []struct {
		index int
		value string
	}{{1, strings.Repeat("00", 32)}, {3, "bad"}, {5, strings.Repeat("AA", 32)}, {9, "example.invalid:9401"}, {9, "127.0.0.1:443"}, {9, "127.0.0.1:09401"}, {13, now.Add(8 * 24 * time.Hour).Format(time.RFC3339)}, {15, "0"}, {15, "1025"}, {17, "relative"}} {
		candidate := append([]string(nil), args...)
		candidate[change.index] = change.value
		if _, _, err := nodeRecordArguments(forwardingProvisioningRole, candidate, now); err == nil {
			t.Fatal("invalid/off-purpose declaration accepted", change)
		}
	}
	for _, candidate := range [][]string{args[:16], append(append([]string(nil), args...), "--carrier", "quic"), append(append([]string(nil), args...), "--node-id", p.Node)} {
		if _, _, err := nodeRecordArguments(forwardingProvisioningRole, candidate, now); err == nil {
			t.Fatal("missing, duplicate or invalid Carrier declaration accepted")
		}
	}
	for _, clock := range []time.Time{now.Add(6 * time.Minute), now.Add(-2 * time.Minute)} {
		if _, _, err := decodeNodeRecordPlan(forwardingProvisioningRole, raw, clock); err == nil {
			t.Fatal("stale/future frozen reference accepted", clock)
		}
	}
	for _, candidate := range [][]byte{raw[:len(raw)-1], append(bytes.Clone(raw), '\n'), bytes.Replace(raw, []byte(`"schema":`), []byte(`"extra":true,"schema":`), 1), bytes.Replace(raw, []byte("ardents-forwarding-node-record-plan-v1"), []byte("ardents-source-initial-network-plan-v1"), 1)} {
		if _, _, err := decodeNodeRecordPlan(forwardingProvisioningRole, candidate, now); err == nil {
			t.Fatal("noncanonical or wrong-purpose plan accepted")
		}
	}
}

// The Node Record plan selects one Carrier of the closed release. An absent
// Carrier keeps the exact bytes of every earlier plan. The selected profile is
// bound into the unsigned Record, and the frozen plan reopens to the same
// Record. The native Linux chain test verifies the signed bytes with Network.
func TestNodeRecordPlanSelectsEachCarrier(t *testing.T) {
	const tcp, quic = "ardents-carrier-tcp-tls-v2", "ardents-carrier-quic-v2"
	now := time.Date(2026, 10, 27, 8, 0, 0, 0, time.UTC)
	base := []string{"--network-id", strings.Repeat("01", 32), "--node-id", strings.Repeat("02", 32), "--node-key", strings.Repeat("03", 32), "--family", "declared-family", "--endpoint", "127.0.0.1:9401", "--valid-from", now.Add(-10 * time.Minute).Format(time.RFC3339), "--valid-until", now.Add(time.Hour).Format(time.RFC3339), "--capacity", "1", "--output", "/var/lib/provision/record"}
	for _, test := range []struct {
		flags   []string
		carrier string
		other   string
		stored  string
	}{
		{carrier: tcp, other: quic, stored: ""},
		{flags: []string{"--carrier", quic}, carrier: quic, other: tcp, stored: quic},
	} {
		plan, _, err := nodeRecordArguments(forwardingProvisioningRole, append(append([]string(nil), base...), test.flags...), now)
		if err != nil || plan.Carrier != test.stored {
			t.Fatal("Carrier selection was not kept", test.carrier, plan.Carrier, err)
		}
		message, err := plan.prepare(forwardingProvisioningRole, now)
		if err != nil || !bytes.Contains(message, []byte(test.carrier)) || bytes.Contains(message, []byte(test.other)) {
			t.Fatal("unsigned Record does not carry exactly the selected Carrier", test.carrier, err)
		}
		raw, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		reopened, again, err := decodeNodeRecordPlan(forwardingProvisioningRole, append(raw, '\n'), now)
		if err != nil || reopened.Carrier != test.stored || !bytes.Equal(message, again) {
			t.Fatal("frozen plan changed the Record", test.carrier, err)
		}
		if bytes.Contains(raw, []byte(`"carrier"`)) != (test.stored != "") {
			t.Fatal("default plan gained a Carrier field or the selection lost it", string(raw))
		}
	}
	for _, candidate := range [][]string{{"--carrier", "ardents-carrier-quic-v1"}, {"--carrier", "ardents-carrier-tcp-tls-v1"}, {"--carrier", ""}, {"--carrier", "quic"}, {"--carrier", quic + " "}, {"--carrier", quic, "--carrier", tcp}} {
		if plan, _, err := nodeRecordArguments(forwardingProvisioningRole, append(append([]string(nil), base...), candidate...), now); err == nil {
			t.Fatal("unselected Carrier declaration accepted", candidate, plan.Carrier)
		}
	}
}
