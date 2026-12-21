package architecture

import (
	"go/build"
	"os"
	"path"
	"strings"
	"testing"
)

// The shared channel has no native mechanism. Check actual Go file selection,
// including tests: a passing suite must not silently omit an inherited OS file.
func TestSuccessorRouteChannelRunsSameSourcesOnWindowsAndLinux(t *testing.T) {
	checkJoinProfiles(t, "channel", []string{"join_capacity_serving.go", "edition_serving.go"},
		"classified_open.go", "classified_setup.go", "edition_limits.go", "edition_limits_test.go",
		"join_capacity.go", "join_capacity_test.go", "join_feedback.go",
		"join_limits.go", "limited_join.go", "limited_join_test.go", "limited_output.go", "limited_nested.go", "limited_nested_test.go",
		"limited_refill.go", "limited_refill_test.go",
		"join_frame.go", "join_frame_test.go", "join_relay.go", "join_relay_test.go", "relay_input.go",
		"nested_account.go", "nested_join.go", "nested_join_test.go", "nested_siblings.go", "nested_siblings_test.go",
		"nested_stock_sibling_test.go", "paid_operation_limits_test.go")
}

// All shared sources must be present on every target in both profiles.
// Only the exact isolated files and their serving counterparts can differ.
func checkJoinProfiles(t *testing.T, pkg string, servings []string, isolated ...string) {
	t.Helper()
	directory := path.Join(repositoryRoot(t), "internal/domain/route", pkg)
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	exclusive := make(map[string]bool)
	for _, name := range servings {
		exclusive[name] = false
	}
	for _, name := range isolated {
		exclusive[name] = true
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		limited, specific := exclusive[name]
		delete(exclusive, name)
		for _, target := range []string{"windows", "linux", "darwin"} {
			for _, tagged := range []bool{false, true} {
				profile := build.Default
				profile.GOOS, profile.GOARCH, profile.CgoEnabled = target, "amd64", false
				if tagged {
					profile.BuildTags = []string{"join_limits"}
				}
				selected, err := profile.MatchFile(directory, name)
				if err != nil {
					t.Fatal(err)
				}
				if selected != (!specific || tagged == limited) {
					t.Errorf("%s/%s on %s join_limits=%t selected=%t", pkg, name, target, tagged, selected)
				}
			}
		}
	}
	for name := range exclusive {
		t.Errorf("missing %s/%s", pkg, name)
	}
}

func TestSuccessorRouteRoleRulesRunOnWindowsAndLinux(t *testing.T) {
	directory := path.Join(repositoryRoot(t), "internal/domain/route/role")
	for _, filename := range []string{"authority.go", "authority_test.go", "presentation.go", "presentation_test.go", "doc.go"} {
		for _, target := range []string{"windows", "linux"} {
			profile := build.Default
			profile.GOOS, profile.GOARCH, profile.CgoEnabled = target, "amd64", false
			selected, err := profile.MatchFile(directory, filename)
			if err != nil {
				t.Fatal(err)
			}
			if !selected {
				t.Errorf("portable role rule %s excluded on %s", filename, target)
			}
		}
	}
}

// Prefix consumes retained facts and actual portable adapters. Durable roots
// belong to selection/Admission, not to its physical generation or borrowers.
func TestSuccessorRoutePrefixRunsSameSourcesOnWindowsAndLinux(t *testing.T) {
	checkJoinProfiles(t, "prefix", []string{"join_opening_serving.go"}, "join_opening_limits.go", "join_opening_limits_test.go", "edition_limits_test.go")
}

// Receiving pairing/relay opens no durable root and owns no native mechanism.
func TestSuccessorRouteReceivingJoinRunsOnWindowsAndLinux(t *testing.T) {
	checkJoinProfiles(t, "ardp", []string{"window_serving.go", "window_serving_test.go"}, "join_initial.go", "join_limits.go",
		"window_limits.go", "window_limits_test.go")
	checkJoinProfiles(t, "join/pairing", []string{"result_serving.go"}, "result_limits.go", "result_limits_test.go", "nested_limits_test.go",
		"nested_pair_transfer_test.go", "relay_limits.go", "relay_limits_test.go", "relay_limits_retirement_test.go",
		"refill_limits.go", "refill_limits_test.go", "refill_retirement_test.go")
	directory := path.Join(repositoryRoot(t), "internal/domain/route/join/pairing")
	for _, filename := range []string{"pair.go", "relay.go", "pair_test.go", "relay_test.go", "relay_eof_test.go", "doc.go"} {
		for _, target := range []string{"windows", "linux"} {
			profile := build.Default
			profile.GOOS, profile.GOARCH, profile.CgoEnabled = target, "amd64", false
			selected, err := profile.MatchFile(directory, filename)
			if err != nil {
				t.Fatal(err)
			}
			if !selected {
				t.Errorf("portable receiving JOIN source %s excluded on %s", filename, target)
			}
		}
	}
}

// Holder exchange and inner/lower retirement use ordered I/O and exact
// borrowed generations. Native Context selection is a separate owner.
func TestSuccessorRouteHolderJoinRunsOnWindowsAndLinux(t *testing.T) {
	directory := path.Join(repositoryRoot(t), "internal/domain/route/join")
	for _, filename := range []string{"acquisition.go", "acquisition_test.go", "client.go", "stream.go", "stream_test.go"} {
		for _, target := range []string{"windows", "linux"} {
			profile := build.Default
			profile.GOOS, profile.GOARCH, profile.CgoEnabled = target, "amd64", false
			selected, err := profile.MatchFile(directory, filename)
			if err != nil {
				t.Fatal(err)
			}
			if !selected {
				t.Errorf("portable holder JOIN source %s excluded on %s", filename, target)
			}
		}
	}
}

// Directed-pair pool owns no native root or receiving Grant. Its actual
// physical retirement tests must execute on both platforms.
func TestSuccessorRouteReceiverPoolRunsOnWindowsAndLinux(t *testing.T) {
	directory := path.Join(repositoryRoot(t), "internal/domain/route/receiver")
	for _, filename := range []string{"carrier_pool.go", "carrier_pool_test.go", "physical_fixture_test.go"} {
		for _, target := range []string{"windows", "linux"} {
			profile := build.Default
			profile.GOOS, profile.GOARCH, profile.CgoEnabled = target, "amd64", false
			selected, err := profile.MatchFile(directory, filename)
			if err != nil {
				t.Fatal(err)
			}
			if !selected {
				t.Errorf("portable pool source %s excluded on %s", filename, target)
			}
		}
	}
}

// Holder registration consumes a retained Prefix, not a native storage owner.
func TestSuccessorRouteRegistrationRunsOnWindowsAndLinux(t *testing.T) {
	directory := path.Join(repositoryRoot(t), "internal/domain/route/introduction")
	for _, filename := range []string{"registration.go", "registration_test.go"} {
		for _, target := range []string{"windows", "linux"} {
			profile := build.Default
			profile.GOOS, profile.GOARCH, profile.CgoEnabled = target, "amd64", false
			selected, err := profile.MatchFile(directory, filename)
			if err != nil {
				t.Fatal(err)
			}
			if !selected {
				t.Errorf("portable registration source %s excluded on %s", filename, target)
			}
		}
	}
}

// Durable selection owns native root leases, but retained authority checks,
// store behavior and recipient choices must execute, including their tests, on
// both platforms. The physical lease-corruption and foreign-uid controls stay
// native (installation_cleanup_linux_test.go, closed_set_open_cleanup_linux_test.go,
// root_hardening_linux_test.go, root_lease_identity_unix_test.go).
func TestSuccessorRouteSelectionRulesRunOnWindowsAndLinux(t *testing.T) {
	directory := path.Join(repositoryRoot(t), "internal/domain/route/selection")
	for _, filename := range []string{"leg.go", "leg_test.go", "entry_set.go", "entry_set_test.go", "introduction_recipient.go", "rendezvous.go", "rendezvous_test.go", "closed_sets_test.go", "closed_adjacent_domains_test.go", "generation_store_test.go", "interior_store_test.go", "interior_refusal_test.go", "installation_test.go", "installation_history_test.go", "selection_owner_test.go"} {
		for _, target := range []string{"windows", "linux"} {
			profile := build.Default
			profile.GOOS, profile.GOARCH, profile.CgoEnabled = target, "amd64", false
			selected, err := profile.MatchFile(directory, filename)
			if err != nil {
				t.Fatal(err)
			}
			if !selected {
				t.Errorf("portable selection rule %s excluded on %s", filename, target)
			}
		}
	}
}

func TestSuccessorRouteIntroductionSnapshotRunsOnWindowsAndLinux(t *testing.T) {
	directory := path.Join(repositoryRoot(t), "internal/domain/route/introduction")
	for _, filename := range []string{"slot_snapshot.go", "slot_snapshot_test.go", "slot_history.go", "slot_history_test.go", "registry.go", "receiving.go", "receiving_test.go"} {
		for _, target := range []string{"windows", "linux"} {
			profile := build.Default
			profile.GOOS, profile.GOARCH, profile.CgoEnabled = target, "amd64", false
			selected, err := profile.MatchFile(directory, filename)
			if err != nil {
				t.Fatal(err)
			}
			if !selected {
				t.Errorf("portable Introduction snapshot %s excluded on %s", filename, target)
			}
		}
	}
}
