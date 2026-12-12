package network

import (
	"fmt"
	"github.com/dianabuilds/ardents-network/tests/epochfixture/assignment"
	"testing"
	"time"
)

// ObservedEpoch holds signed public inputs and their original fixture observation.
type ObservedEpoch struct {
	Epoch   Epoch
	Profile []byte
	At      time.Time
}

// The Endpoint closes at the first observation. Only the two Source histories
// advance during its 48 hours offline. No elapsed-time wait or changed system clock.
func IdleAdmissionHistory(t testing.TB, spec *ClosedSpec) []ObservedEpoch {
	t.Helper()
	// Keep each signed member's family stable through the historical chain.
	// Each serving Source must recognize its own original materialization.
	domains := []string{"initiator", "introduction", "rendezvous", "responder"}
	names := [5]string{"", "initiator", "rendezvous", "responder", "introduction"}
	for i := range spec.Nodes {
		node := &spec.Nodes[i]
		node.Family = ""
		for j := 0; j < 65536; j++ {
			family := fmt.Sprintf("admission-%d-%d", i, j)
			matched := true
			for n := uint64(1); n <= 4; n++ {
				selected, err := assignment.Select(spec.NetworkID, n, spec.Seed, family, domains)
				if err != nil {
					t.Fatal(err)
				}
				if selected != names[node.RoleDomain] {
					matched = false
					break
				}
			}
			if matched {
				node.Family = family
				break
			}
		}
		if node.Family == "" {
			t.Fatal("stable fixture role family unavailable")
		}
	}
	now := spec.NotBefore
	first := now.Add(-48 * time.Hour)
	periods := [][2]time.Time{{first, first.Add(30 * time.Minute)}, {first.Add(29 * time.Minute), first.Add(24 * time.Hour)}, {first.Add(24*time.Hour - time.Minute), now}}
	var history []ObservedEpoch
	var prev [32]byte
	for i, p := range periods {
		h := *spec
		h.Number = uint64(i + 1)
		h.Previous = prev
		h.NotBefore, h.NotAfter = p[0], p[1]
		h.Nodes = append([]ClosedNode(nil), spec.Nodes...)
		for j := range h.Nodes {
			h.Nodes[j].ValidFrom, h.Nodes[j].ValidUntil = p[0], p[1]
		}
		// Generate independent historical public keys, never overlapping the live inventory.
		h.Keys = nil
		signed, err := BuildClosed(h)
		if err != nil {
			t.Fatal(err)
		}
		// Only the genesis profile was installed before the idle interval.
		if i != 0 {
			signed.Profile = nil
		}
		history = append(history, ObservedEpoch{Epoch: signed.Epoch, Profile: signed.Profile, At: p[0].Add(time.Second)})
		prev = signed.Epoch.Digest
	}
	spec.Number, spec.Previous = uint64(len(history)+1), prev
	return history
}
