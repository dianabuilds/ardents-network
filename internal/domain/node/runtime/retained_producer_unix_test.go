//go:build linux || darwin

package runtime

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

func TestRetainedNodeProducerRequiresCompleteParticipation(t *testing.T) {
	for _, condition := range []string{"consistent", "lagging-current", "staging"} {
		t.Run(condition, func(t *testing.T) {
			parent, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(parent, "participation")
			end := time.Now().Add(time.Hour)
			member := network.Member{NodeID: [32]byte{1}, FamilyID: [32]byte{2}, Assignment: "rendezvous", ValidUntil: end, AssignmentNotAfter: end}
			authority := role.Authority{Duty: network.RetainedDuty{Epoch: network.EpochFacts{ValidUntil: end}}}
			first := nodeLifetime{ctx: t.Context(), participationRoot: root, authority: authority}
			if err := first.openProducer(false, member); err != nil {
				t.Fatal(err)
			}
			if err := first.producer.Live(); err != nil {
				t.Fatal(err)
			}
			current := filepath.Join(root, "current")
			live, err := os.ReadFile(current)
			if err != nil {
				t.Fatal(err)
			}
			if err := first.producer.Close(t.Context()); err != nil {
				t.Fatal(err)
			}

			switch condition {
			case "lagging-current":
				err = os.WriteFile(current, live, 0600)
			case "staging":
				err = os.WriteFile(filepath.Join(root, ".current-partial"), live, 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			before := participationFiles(t, root)
			next := nodeLifetime{ctx: t.Context(), participationRoot: root, authority: authority}
			err = next.openProducer(true, member)
			if condition == "consistent" {
				if err != nil {
					t.Fatal(err)
				}
				if err := next.producer.Live(); err != nil {
					t.Fatal(err)
				}
				if err := next.producer.Close(t.Context()); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || next.producer != nil {
				t.Error("retained start registered a producer on incomplete history")
			}
			if !reflect.DeepEqual(before, participationFiles(t, root)) {
				t.Fatal("retained start changed participation files")
			}
		})
	}
}

func participationFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string, len(entries))
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(root, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = string(raw)
	}
	return files
}
