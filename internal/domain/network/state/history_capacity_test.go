package state_test

import (
	"crypto/ed25519"
	"strings"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
)

// Build signed links with one variable-length rejected input. Its bytes are
// committed by the Epoch and count against the response even when rejected.
func TestSignedHistoryCapacity(t *testing.T) {
	genesis := newFixture(t)
	now := time.Unix(genesis.now, 0).UTC()
	header, err := epoch.Inspect(genesis.epoch)
	if err != nil {
		t.Fatal(err)
	}
	policy := epoch.Policy{NetworkID: genesis.networkID, Authorities: map[[32]byte]ed25519.PublicKey{genesis.authorityID: genesis.authorityPublic}, Threshold: 1, Now: now, Profile: header.Profile}
	for _, tc := range []struct {
		name               string
		tip                uint64
		size, extra, links int
	}{
		{"exact", 34, 32764, -8, 32},
		{"one-over", 34, 32764, -7, 31},
		{"32KiB", 34, 32768, 0, 31},
		{"height", 64, 8192, 0, 62},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := genesis
			value.inputs = append([][]byte(nil), genesis.inputs...)
			previous := epoch.Snapshot{Epoch: 1, Digest: genesis.epochDigest}
			var ancestry []source.Bundle
			for n := uint64(2); n <= tc.tip+1; n++ {
				size := tc.size
				if n == 2 {
					size += tc.extra
				}
				build := func() fixture {
					return buildFixtureEpoch(t, value, n, previous.Digest, [32]byte{byte(n)}, now.Add(-time.Second), now.Add(time.Hour))
				}
				value = build()
				bundle := source.Bundle{Epoch: value.epoch, Inputs: value.inputs, Materials: value.materializations}
				raw, err := source.EncodeBundle(bundle)
				if err != nil {
					t.Fatal(err)
				}
				value.inputs = append([][]byte(nil), value.inputs...)
				value.inputs[3] = make([]byte, len(value.inputs[3])+size-len(raw))
				value = build()
				bundle = source.Bundle{Epoch: value.epoch, Inputs: value.inputs, Materials: value.materializations}
				if raw, err := source.EncodeBundle(bundle); err != nil || len(raw) != size {
					t.Fatalf("E%d size %d: %v", n, len(raw), err)
				}
				policy.Previous = &previous
				decision, err := epoch.Verify(policy, value.epoch, value.inputs, value.materializations, true)
				if n == 65 {
					if err == nil || !strings.Contains(err.Error(), "chain bound") {
						t.Fatalf("E65: %v", err)
					}
					break
				}
				if err != nil {
					t.Fatalf("E%d: %v", n, err)
				}
				previous = decision.Snapshot
				if n < tc.tip {
					ancestry = append(ancestry, bundle)
				}
				if n == tc.tip && n != 64 {
					break
				}
			}
			var payload source.HistoryPayload
			for i := len(ancestry) - 1; i >= 0; i-- {
				if err := payload.Append(ancestry[i]); err != nil {
					break
				}
			}
			decoded, err := source.DecodeHistory(payload)
			if err != nil || len(decoded) != tc.links {
				t.Fatalf("%d links, %d bytes: %v", len(decoded), len(payload), err)
			}
			if tc.name == "exact" && len(payload) != 1<<20 {
				t.Fatal(len(payload))
			}
			t.Logf("%d signed links in %d bytes", len(decoded), len(payload))
		})
	}
}
