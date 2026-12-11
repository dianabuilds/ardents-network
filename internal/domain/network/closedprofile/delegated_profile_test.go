package closedprofile

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"testing"
	"time"
)

// Independent transcripts check both signatures. Offline custody and the
// State signer have independent pins and neither signature can replace the other.
func TestDelegatedProfileRequiresOfflineDutyCertificateAndCurrentState(t *testing.T) {
	now := time.Date(2027, 4, 17, 13, 14, 15, 0, time.UTC)
	state := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32))
	offline := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{2}, 32))
	pub := func(k ed25519.PrivateKey) [32]byte { return [32]byte(k.Public().(ed25519.PublicKey)) }
	input := Input{NetworkID: [32]byte{3}, StateGeneration: [32]byte{4}, EpochDigest: [32]byte{5}, Epoch: 9, IssuerNodeID: [32]byte{6}, IssuanceAuthorityKey: pub(offline), PermissionSignerKey: [32]byte{7}, ScheduleSignerKey: [32]byte{8}, NotBefore: now, NotAfter: now.Add(30 * time.Minute)}
	input.Nodes = []NodeInput{{NodeID: input.IssuerNodeID, RecordDigest: [32]byte{12}, RoleDomain: 2, Subrole: 6, DutyGeneration: 5}, {NodeID: [32]byte{9}, RecordDigest: [32]byte{13}, RoleDomain: 2, Subrole: 7, DutyGeneration: 6}}
	for class := byte(1); class <= 3; class++ {
		input.TokenKeys = append(input.TokenKeys, TokenKeyInput{WindowStart: now, Class: class, SPKI: testClosedProfileSPKI(t)})
	}
	scope := append([]byte("ARDAPS01"), input.NetworkID[:]...)
	scope = append(scope, input.IssuerNodeID[:]...)
	scope = binary.BigEndian.AppendUint64(scope, 5)
	scope = append(scope, input.PermissionSignerKey[:]...)
	input.PermissionDelegation = append(bytes.Clone(scope), ed25519.Sign(offline, append([]byte("ardents-short-permission-delegation-v1\x00"), scope...))...)
	body, err := Prepare(input)
	if err != nil {
		t.Fatal(err)
	}
	if string(body[:8]) != "ARDCPR04" || binary.BigEndian.Uint16(body[8:10]) != 4 {
		t.Fatal("delegated version missing")
	}
	signed := func(key ed25519.PrivateKey, domain string) []byte {
		return append(bytes.Clone(body), ed25519.Sign(key, append([]byte(domain), body...))...)
	}
	context := Context{NetworkID: input.NetworkID, StateGeneration: input.StateGeneration, EpochDigest: input.EpochDigest, Epoch: input.Epoch, Authority: state.Public().(ed25519.PublicKey), Now: now.Add(time.Second)}
	record := signed(state, "ardents-closed-profile-v4\x00")
	view, err := Verify(record, context)
	if err != nil || view.AuthorizationNodeID != input.Nodes[1].NodeID || view.PermissionSignerKey != input.PermissionSignerKey || view.ScheduleSignerKey != input.ScheduleSignerKey {
		t.Fatal("dedicated duty and keys", err)
	}
	if _, err := Verify(signed(state, "ardents-closed-profile-v3\x00"), context); err == nil {
		t.Fatal("old signature purpose admitted")
	}
	if _, err := Verify(signed(offline, "ardents-closed-profile-v4\x00"), context); err == nil {
		t.Fatal("offline admission signature admitted as State")
	}
	context.Now = input.NotAfter
	if _, err := Verify(record, context); err == nil {
		t.Fatal("expired State admitted")
	}
	for name, change := range map[string]func(*Input){
		"different-network":   func(i *Input) { i.NetworkID[2]++ },
		"different-duty":      func(i *Input) { i.Nodes[0].DutyGeneration++ },
		"different-grant-key": func(i *Input) { i.PermissionSignerKey[1]++ },
		"swapped-key-purposes": func(i *Input) {
			i.PermissionSignerKey, i.ScheduleSignerKey = i.ScheduleSignerKey, i.PermissionSignerKey
		},
		"damaged-certificate": func(i *Input) { i.PermissionDelegation[len(i.PermissionDelegation)-1] ^= 1 },
		"missing-certificate": func(i *Input) { i.PermissionDelegation = nil },
		"missing-destination": func(i *Input) { i.Nodes = i.Nodes[:1] },
		"second-destination":  func(i *Input) { extra := i.Nodes[1]; extra.NodeID[0]++; i.Nodes = append(i.Nodes, extra) },
		"schedule-key-reuse":  func(i *Input) { i.ScheduleSignerKey = i.PermissionSignerKey },
		"incomplete-classes":  func(i *Input) { i.TokenKeys = i.TokenKeys[:2] },
		"wrong-cohort":        func(i *Input) { i.TokenKeys[1].WindowStart = i.NotBefore.Add(time.Second) },
	} {
		t.Run(name, func(t *testing.T) {
			copy := input
			copy.PermissionDelegation = bytes.Clone(input.PermissionDelegation)
			copy.Nodes = append([]NodeInput(nil), input.Nodes...)
			copy.TokenKeys = append([]TokenKeyInput(nil), input.TokenKeys...)
			change(&copy)
			if _, err := Prepare(copy); err == nil {
				t.Fatal("prepared invalid mandate")
			}
		})
	}
}
