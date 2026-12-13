package admission

import (
	"slices"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
)

func TestAuthorityKeepsDistinctNetworkBindings(t *testing.T) {
	notBefore := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	profile := network.ProfileFacts{
		Network:              [32]byte{1},
		Generation:           [32]byte{2},
		EpochDigest:          [32]byte{3},
		Digest:               [32]byte{4},
		Epoch:                7,
		NotBefore:            notBefore,
		NotAfter:             notBefore.Add(time.Hour),
		IssuanceAuthorityKey: [32]byte{5},
		IssuerNodeID:         [32]byte{6},
		IssuerDutyGeneration: 9,
	}
	authority := FactsFromNetworkProfile(profile)
	if authority.NetworkID != profile.Network || authority.StateGeneration != profile.Generation ||
		authority.StateDigest != profile.EpochDigest || authority.Digest != profile.Digest {
		t.Fatal("Admission received a different Network, State or profile binding")
	}
	if authority.IssuanceAuthorityKey != profile.IssuanceAuthorityKey || authority.IssuerNodeID != profile.IssuerNodeID {
		t.Fatal("Admission received a different permission authority or Issuer identity")
	}
	if authority.IssuerDutyGeneration != profile.IssuerDutyGeneration || authority.Epoch != profile.Epoch ||
		!authority.NotBefore.Equal(profile.NotBefore) || !authority.NotAfter.Equal(profile.NotAfter) {
		t.Fatal("Admission received a different Issuer duty, epoch or validity interval")
	}
}

func TestAuthorityRetainsPublicTokenKeysAfterSourceChanges(t *testing.T) {
	hour := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	controlKey := network.TokenKey{WindowStart: hour, Class: uint8(ControlClass)}
	forwardingKey := network.TokenKey{WindowStart: hour.Add(time.Hour), Class: uint8(ForwardClass)}
	// Mark both ends of each opaque encoding to detect truncation or reordering.
	controlKey.SPKI[0], controlKey.SPKI[len(controlKey.SPKI)-1] = 1, 2
	forwardingKey.SPKI[0], forwardingKey.SPKI[len(forwardingKey.SPKI)-1] = 3, 4
	keys := []network.TokenKey{controlKey, forwardingKey}

	original := slices.Clone(keys)
	authority := FactsFromNetworkProfile(network.ProfileFacts{TokenKeys: keys})
	if !slices.Equal(keys, original) {
		t.Fatal("Admission projection changed the original Network keys")
	}
	authority.TokenKeys[0].SPKI[0] ^= 0xff
	if !slices.Equal(keys, original) {
		t.Fatal("changing projected keys changed the original Network keys")
	}
	authority.TokenKeys[0].SPKI[0] ^= 0xff
	clear(keys)

	if int(authority.TokenKeyCount) != len(original) ||
		authority.TokenKeys[0] != TokenKey(controlKey) ||
		authority.TokenKeys[1] != TokenKey(forwardingKey) {
		t.Fatal("Admission lost or reordered the original public token keys")
	}
}

func TestOversizedNetworkInventoryCannotBecomeAdmissionFacts(t *testing.T) {
	keys := make([]network.TokenKey, 18)
	for i := range keys {
		keys[i] = network.TokenKey{Class: uint8(i%3 + 1), WindowStart: time.Unix(int64(i/3)*3600, 0).UTC(), SPKI: [346]byte{byte(i + 1)}}
	}
	orig := append([]network.TokenKey(nil), keys...)
	result := FactsFromNetworkProfile(network.ProfileFacts{TokenKeys: keys})
	if result.TokenKeyCount != 18 {
		t.Fatal("complete ordered inventory refused")
	}
	for i, key := range orig {
		if keys[i] != key || result.TokenKeys[i] != TokenKey(key) {
			t.Fatal("mapping changed source order or key", i)
		}
	}
	result.TokenKeys[0].SPKI[0] ^= 1
	if keys[0] != orig[0] {
		t.Fatal("projection aliases the source")
	}
	over := append(keys, network.TokenKey{Class: 1})
	if got := FactsFromNetworkProfile(network.ProfileFacts{TokenKeys: over}); got != (AuthorityFacts{}) || got.ValidateAt(time.Unix(1, 0)) == nil {
		t.Fatal("over-capacity inventory yielded authority")
	}
}

func TestHourlyAuthorityRefusesDelegatedProfile(t *testing.T) {
	profile := network.ProfileFacts{Network: [32]byte{1}, IssuanceAuthorityKey: [32]byte{2}, TokenKeys: []network.TokenKey{{Class: 1}}}
	if FactsFromNetworkProfile(profile).NetworkID != profile.Network {
		t.Fatal("missing original profile")
	}
	profile.PermissionSignerKey = [32]byte{3}
	if FactsFromNetworkProfile(profile) != (AuthorityFacts{}) {
		t.Fatal("delegated signer accepted for hourly allocation")
	}
}

func TestIssuerProjectionRequiresDistinctDelegatedRoles(t *testing.T) {
	p := network.ProfileFacts{Network: [32]byte{1}, IssuerNodeID: [32]byte{2}, PermissionSignerKey: [32]byte{3}, ScheduleSignerKey: [32]byte{4}, AuthorizationNodeID: [32]byte{5}, IssuanceAuthorityKey: [32]byte{6}}
	for mask := 0; mask < 7; mask++ {
		candidate := p
		if mask&1 == 0 {
			candidate.PermissionSignerKey = [32]byte{}
		}
		if mask&2 == 0 {
			candidate.ScheduleSignerKey = [32]byte{}
		}
		if mask&4 == 0 {
			candidate.AuthorizationNodeID = [32]byte{}
		}
		got := IssuerFactsFromNetworkProfile(candidate)
		if mask == 0 {
			if got.NetworkID != p.Network || got != FactsFromNetworkProfile(candidate) {
				t.Fatal("ordinary issuance differs from hourly authority")
			}
		} else if got != (AuthorityFacts{}) || FactsFromNetworkProfile(candidate) != (AuthorityFacts{}) {
			t.Fatalf("accepted incomplete delegation %03b", mask)
		}
	}
	if facts := IssuerFactsFromNetworkProfile(p); facts.NetworkID != p.Network || facts.PermissionSignerKey != p.PermissionSignerKey {
		t.Fatal("lost Issuer signer pin")
	}
	if FactsFromNetworkProfile(p) != (AuthorityFacts{}) {
		t.Fatal("delegated facts reached hourly holders")
	}
	p.ScheduleSignerKey = p.PermissionSignerKey
	if IssuerFactsFromNetworkProfile(p) != (AuthorityFacts{}) {
		t.Fatal("schedule signed by Permission key")
	}
}
