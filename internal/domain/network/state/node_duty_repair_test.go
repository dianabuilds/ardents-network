//go:build !windows

package state

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/durable"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/journal"
)

// These tests exercise the shared domain repair against signed State and real
// participation roots. The public Linux entrypoints additionally require the
// original systemd manager and an empty per-unit cgroup; these tests do not
// manufacture that native proof.
var nodeDutyRepairRoles = []struct {
	name    string
	display string
	role    nodeDutyRepairRole
}{
	{"forwarding", "Forwarding", forwardingRepairRole},
	{"introduction", "Introduction", introductionRepairRole},
	{"join", "JOIN", joinRepairRole},
	{"descriptor", "Descriptor", descriptorRepairRole},
}

func nodeDutyRepairFixture(t *testing.T, assignment string) *State {
	t.Helper()
	s, decision := newControlCommitFixture(t, false)
	public, err := hex.DecodeString("c2f38d34dafe402561da5a0a278e8a3255e0fc9c2e58c0209966a589fd07b631")
	if err != nil {
		t.Fatal(err)
	}
	s.config.authorities = map[[32]byte]ed25519.PublicKey{sha256.Sum256(public): public}
	s.config.threshold = 1
	now := s.config.clock()
	facts := duty.NodeParticipation{Identity: decision.Snapshot.NodeID, Family: decision.Snapshot.DeclaredFamily,
		Assignment: assignment, EpochUntil: now.Add(time.Hour), RecordUntil: now.Add(time.Hour)}
	producer, err := duty.OpenNodeProducer(t.Context(), duty.Config{Root: s.config.localRoles, Clock: s.config.clock, Create: true}, facts)
	if err != nil {
		t.Fatal(err)
	}
	if err := producer.Live(); err != nil {
		t.Fatal(err)
	}
	// Release physical State custody after abrupt invocation loss. The original
	// participation fence remains until the repair explicitly removes it.
	if err := s.storage.Close(); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestNodeDutyRepairRetainsLeasesAndHistories(t *testing.T) {
	for _, entry := range nodeDutyRepairRoles {
		t.Run(entry.name, func(t *testing.T) {
			s := nodeDutyRepairFixture(t, entry.name)
			before := repairHistoryBytes(t, s.config.root, s.config.localRoles)
			r, err := openNodeDutyRepair(t.Context(), s.config, entry.role)
			if err != nil {
				t.Fatal(err)
			}
			if r.producer == [32]byte{} {
				t.Fatal("repair discovered no producer")
			}
			if other, err := openNodeDutyRepair(t.Context(), s.config, entry.role); err == nil {
				_ = other.close()
				t.Fatal("concurrent repair obtained State lease")
			}
			if after := repairHistoryBytes(t, s.config.root, s.config.localRoles); !reflect.DeepEqual(before, after) {
				t.Fatal("repair admission changed history")
			}
			if err := r.close(); err != nil {
				t.Fatal(err)
			}
			if after := repairHistoryBytes(t, s.config.root, s.config.localRoles); !reflect.DeepEqual(before, after) {
				t.Fatal("closed inspection changed history")
			}
			// This domain effect follows independent semantic admission; it is
			// not evidence of public/native recovery qualification.
			r, err = openNodeDutyRepair(t.Context(), s.config, entry.role)
			if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(r.roles.Remove(r.producer), r.close()); err != nil {
				t.Fatal(err)
			}
			for path, raw := range repairHistoryBytes(t, s.config.root) {
				if !bytes.Equal(raw, before[path]) {
					t.Fatal("repair changed signed State or floors", path)
				}
			}
			now := s.config.clock()
			facts := duty.NodeParticipation{Identity: s.current.Snapshot.NodeID, Family: s.current.Snapshot.DeclaredFamily,
				Assignment: entry.name, EpochUntil: now.Add(time.Hour), RecordUntil: now.Add(time.Hour)}
			fresh, err := duty.OpenNodeProducer(t.Context(), duty.Config{Root: s.config.localRoles, Clock: s.config.clock}, facts)
			if err != nil {
				t.Fatal("new independent node-duty claim refused after domain removal", err)
			}
			if err := fresh.Live(); err != nil {
				t.Fatal(err)
			}
			if again, err := duty.OpenNodeProducer(t.Context(), duty.Config{Root: s.config.localRoles, Clock: s.config.clock}, facts); err == nil {
				_ = again.Close(t.Context())
				t.Fatal("second invocation adopted repaired producer")
			}
			if err := fresh.Close(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNodeDutyRepairRefusalsPreserveOriginalBytes(t *testing.T) {
	// The full set combines the original per-role refusal inventories with
	// the expired-clock case from the cross-role equivalence test. The staging
	// of an interrupted State transaction is not a refusal: the repair reader
	// reads below it.
	for _, failure := range []string{
		"clean", "other-producer", "mismatched-duty", "missing-participation-pointer",
		"participation-stage", "participation-fifo", "floor-mismatch",
		"active-cycle", "pending", "exposure-history", "conflict", "corrupt-signed-generation", "expired", "clock",
	} {
		t.Run(failure, func(t *testing.T) {
			var messages []string
			for _, entry := range nodeDutyRepairRoles {
				t.Run(entry.name, func(t *testing.T) {
					s := nodeDutyRepairFixture(t, entry.name)
					corruptNodeDutyRepairHistory(t, s, failure)
					before := repairHistoryBytes(t, s.config.root, s.config.localRoles)
					r, err := openNodeDutyRepair(t.Context(), s.config, entry.role)
					if err == nil {
						_ = r.close()
						t.Fatal("unsafe repair admitted")
					}
					if failure == "active-cycle" || failure == "pending" {
						for _, any := range nodeDutyRepairRoles {
							if errors.Is(err, any.role.unavailable) {
								t.Fatal("explicit-recovery refusal carries a role sentinel", err)
							}
						}
					} else if comparableNodeDutyRefusal(failure) {
						if !errors.Is(err, entry.role.unavailable) {
							t.Fatal("refusal lost the role sentinel", err)
						}
						for _, sibling := range nodeDutyRepairRoles {
							if sibling.name != entry.name && errors.Is(err, sibling.role.unavailable) {
								t.Fatal("refusal carries a sibling role sentinel", sibling.name)
							}
						}
					}
					if after := repairHistoryBytes(t, s.config.root, s.config.localRoles); !reflect.DeepEqual(before, after) {
						t.Fatal("refusal changed retained bytes")
					}
					if comparableNodeDutyRefusal(failure) {
						messages = append(messages, strings.ReplaceAll(err.Error(), "retained "+entry.display+" producer", "retained ROLE producer"))
					}
				})
			}
			for i := 1; i < len(messages); i++ {
				if messages[i] != messages[0] {
					t.Fatalf("refusal grammar diverged for %s: %q vs %q", nodeDutyRepairRoles[i].name, messages[i], messages[0])
				}
			}
		})
	}
}

func comparableNodeDutyRefusal(failure string) bool {
	switch failure {
	case "clean", "other-producer", "mismatched-duty", "active-cycle", "pending", "exposure-history", "expired", "clock":
		return true
	default:
		return false
	}
}

// The repair reader reads below the staging that an interrupted State
// transaction left. Repair is admitted, discovers its producer and touches no
// State byte before, during or after its one participation commit. The next
// writable opening of the role removes that staging; repair never does.
func TestNodeDutyRepairAdmitsInterruptedStateStaging(t *testing.T) {
	for _, leftover := range interruptedStateStaging {
		for _, entry := range nodeDutyRepairRoles {
			t.Run(leftover.Name+"/"+entry.name, func(t *testing.T) {
				s := nodeDutyRepairFixture(t, entry.name)
				clean := repairHistoryBytes(t, s.config.root)
				if err := leftover.Plant(s.config.root); err != nil {
					t.Fatal(err)
				}
				before := repairHistoryBytes(t, s.config.root, s.config.localRoles)
				r, err := openNodeDutyRepair(t.Context(), s.config, entry.role)
				if err != nil {
					t.Fatalf("repair refused the staging of an interrupted State transaction: %v", err)
				}
				if r.producer == [32]byte{} {
					t.Fatal("repair discovered no producer below interrupted staging")
				}
				if after := repairHistoryBytes(t, s.config.root, s.config.localRoles); !reflect.DeepEqual(before, after) {
					t.Fatal("repair admission changed history")
				}
				if err := r.close(); err != nil {
					t.Fatal(err)
				}
				if after := repairHistoryBytes(t, s.config.root, s.config.localRoles); !reflect.DeepEqual(before, after) {
					t.Fatal("closed repair changed history")
				}
				r, err = openNodeDutyRepair(t.Context(), s.config, entry.role)
				if err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(r.roles.Remove(r.producer), r.close()); err != nil {
					t.Fatal(err)
				}
				for path, raw := range repairHistoryBytes(t, s.config.root) {
					if !bytes.Equal(raw, before[path]) {
						t.Fatal("repair changed signed State, floors or staging", path)
					}
				}
				role, err := durable.OpenRetained(s.config.root, storageLimits())
				if err != nil {
					t.Fatalf("writable opening below the same staging: %v", err)
				}
				if err := role.Close(); err != nil {
					t.Fatal(err)
				}
				if after := repairHistoryBytes(t, s.config.root); !reflect.DeepEqual(clean, after) {
					t.Fatal("writable opening changed history below the staging it removed")
				}
			})
		}
	}
}

func corruptNodeDutyRepairHistory(t *testing.T, s *State, failure string) {
	t.Helper()
	switch failure {
	case "clean", "other-producer", "mismatched-duty":
		roles, err := duty.OpenOperation(t.Context(), duty.Config{Root: s.config.localRoles, Clock: s.config.clock})
		if err != nil {
			t.Fatal(err)
		}
		producer, obligation, err := roles.CheckNodeProducer()
		if err != nil {
			t.Fatal(err)
		}
		var change error
		switch failure {
		case "clean":
			change = roles.Remove(producer)
		case "other-producer":
			value := obligation
			value.Identity, value.Family = [32]byte{72}, [32]byte{74}
			change = roles.Claim([32]byte{72}, []duty.Duty{value})
		case "mismatched-duty":
			value := obligation
			value.Identity[0] ^= 1
			change = roles.Replace(producer, []duty.Duty{value})
		}
		if err := errors.Join(change, roles.Close()); err != nil {
			t.Fatal(err)
		}
	case "participation-fifo":
		marker := filepath.Join(s.config.localRoles, ".ardents-local-roles-v1")
		raw, err := os.ReadFile(marker)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(marker, 0600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(marker); _ = os.WriteFile(marker, raw, 0600) })
	case "missing-participation-pointer":
		if err := os.Remove(filepath.Join(s.config.localRoles, "current")); err != nil {
			t.Fatal(err)
		}
	case "participation-stage":
		if err := os.WriteFile(filepath.Join(s.config.localRoles, ".stage-recovery"), []byte("unresolved"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "corrupt-signed-generation":
		if err := os.WriteFile(filepath.Join(s.config.root, "generations", s.current.Snapshot.Generation, "epoch.bin"), []byte("invalid signed bytes"), 0600); err != nil {
			t.Fatal(err)
		}
	case "clock":
		s.config.observe = nil
	case "expired":
		expired := s.current.Snapshot.ValidUntil.Add(time.Second)
		s.config.clock = func() time.Time { return expired }
		s.config.observe = func() time.Time { return expired }
	case "floor-mismatch", "active-cycle", "pending", "exposure-history", "conflict":
		storage, err := openTestDurableRoot(s.config.root)
		if err != nil {
			t.Fatal(err)
		}
		record := s.distribution
		switch failure {
		case "floor-mismatch":
			record.EpochFloor++
		case "active-cycle":
			record.CycleActive = true
		case "pending":
			record.PendingDigest = s.current.Header.Digest
		case "exposure-history":
			record.History = [][32]byte{{91}}
		case "conflict":
			record.Conflicting = true
		}
		raw := journal.Encode(record)
		if err := errors.Join(storage.CommitControl(journal.Digest(raw), raw), storage.Close()); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown repair refusal case %q", failure)
	}
}

func TestNodeDutyRepairLeaseAndCancellationRefusals(t *testing.T) {
	for _, entry := range nodeDutyRepairRoles {
		t.Run(entry.name, func(t *testing.T) {
			for _, held := range []string{"state", "participation", "cancellation"} {
				t.Run(held, func(t *testing.T) {
					// The fixture pins both authority observations. Its monotonic
					// anchor must share that clock during the real lease probes.
					synctest.Test(t, func(t *testing.T) {
						s := nodeDutyRepairFixture(t, entry.name)
						ctx, cancel := context.WithCancel(t.Context())
						defer cancel()
						var closeHeld func() error
						switch held {
						case "state":
							owner, err := durable.OpenRetainedReader(s.config.root, storageLimits())
							if err != nil {
								t.Fatal(err)
							}
							closeHeld = owner.Close
						case "participation":
							owner, err := duty.OpenRetainedOperation(ctx, duty.Config{Root: s.config.localRoles, Clock: s.config.clock})
							if err != nil {
								t.Fatal(err)
							}
							closeHeld = owner.Close
						case "cancellation":
							cancel()
						}
						before := repairHistoryBytes(t, s.config.root, s.config.localRoles)
						r, err := openNodeDutyRepair(ctx, s.config, entry.role)
						if err == nil {
							_ = r.close()
							t.Fatal("unavailable original admitted")
						}
						if held == "cancellation" && (!errors.Is(err, context.Canceled) || !errors.Is(err, entry.role.unavailable)) {
							t.Fatal("original cancellation or role refusal lost", err)
						}
						if closeHeld != nil {
							if err := closeHeld(); err != nil {
								t.Fatal(err)
							}
						}
						if after := repairHistoryBytes(t, s.config.root, s.config.localRoles); !reflect.DeepEqual(before, after) {
							t.Fatal("refusal changed bytes")
						}
						r, err = openNodeDutyRepair(t.Context(), s.config, entry.role)
						if err != nil {
							t.Fatal("refusal leaked original leases", err)
						}
						if err := r.close(); err != nil {
							t.Fatal(err)
						}
					})
				})
			}
		})
	}
}

// The runtime claims a member's NodeID and FamilyID, which need not match the
// Epoch's primary snapshot identity. Repair must bind the accepted member.
func TestIntroductionRepairBindsNonPrimaryMember(t *testing.T) {
	s, decision := newControlCommitFixture(t, false)
	public, err := hex.DecodeString("c2f38d34dafe402561da5a0a278e8a3255e0fc9c2e58c0209966a589fd07b631")
	if err != nil {
		t.Fatal(err)
	}
	s.config.authorities = map[[32]byte]ed25519.PublicKey{sha256.Sum256(public): public}
	s.config.threshold = 1
	var memberID, memberFamily [32]byte
	for _, candidate := range decision.Candidates {
		if candidate.NodeID != decision.Snapshot.NodeID {
			memberID, memberFamily = candidate.NodeID, candidate.FamilyID
			break
		}
	}
	if memberID == [32]byte{} {
		t.Fatal("fixture has no non-primary accepted member")
	}
	now := s.config.clock()
	facts := duty.NodeParticipation{Identity: memberID, FamilyID: memberFamily,
		Assignment: "introduction", EpochUntil: now.Add(time.Hour), RecordUntil: now.Add(time.Hour)}
	producer, err := duty.OpenNodeProducer(t.Context(), duty.Config{Root: s.config.localRoles, Clock: s.config.clock, Create: true}, facts)
	if err != nil {
		t.Fatal(err)
	}
	if err := producer.Live(); err != nil {
		t.Fatal(err)
	}
	if err := s.storage.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := openNodeDutyRepair(t.Context(), s.config, introductionRepairRole)
	if err != nil {
		t.Fatal("repair refused a genuine non-primary member fence", err)
	}
	if r.producer == [32]byte{} {
		t.Fatal("repair discovered no producer for the non-primary member")
	}
	if err := errors.Join(r.roles.Remove(r.producer), r.close()); err != nil {
		t.Fatal(err)
	}
}
