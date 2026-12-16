package selection

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
)

// These supplied-fact storage units establish no authenticated intake or Route.
func TestInstallationFirstPreparationAndRetainedOpening(t *testing.T) {
	view := installationView(t, 1)
	root := ownedRootFixture(t)
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	config := InstallationConfig{EntryRoot: root, Current: func() (network.RuntimeView, error) { return view, nil }}
	if owner, err := OpenRetainedInstallation(config); err == nil {
		_ = owner.Close()
		t.Fatal("empty retained root initialized")
	}
	if err := InitializeInstallation(config); err != nil {
		t.Fatal(err)
	}
	owner, err := OpenRetainedInstallation(config)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := selectEntryPair(owner.entries, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	before := entryHistoryFiles(t, root)
	if err := InitializeInstallation(config); err == nil {
		t.Fatal("initial preparation adopted history")
	}
	if !maps.Equal(before, entryHistoryFiles(t, root)) {
		t.Fatal("repeat initialization changed history")
	}
	owner, err = OpenRetainedInstallation(config)
	if err != nil {
		t.Fatal(err)
	}
	if retained, err := selectEntryPair(owner.entries, 3); err != nil || retained != selected {
		t.Fatal("retained opening changed selection", err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRetainedInstallationRefusesForeignNetworkBeforePointerRecovery(t *testing.T) {
	for _, pointer := range []string{"missing", "behind"} {
		t.Run(pointer, func(t *testing.T) {
			view := installationView(t, 1)
			root := ownedRootFixture(t)
			config := InstallationConfig{EntryRoot: root, Current: func() (network.RuntimeView, error) { return view, nil }}
			if err := InitializeInstallation(config); err != nil {
				t.Fatal(err)
			}
			owner, err := OpenRetainedInstallation(config)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close()
			selected, err := selectEntryPair(owner.entries, 3)
			if err != nil {
				t.Fatal(err)
			}
			previous := owner.entries.state.Previous
			if previous == "" {
				t.Fatal("fixture did not create an earlier generation")
			}
			if err := owner.Close(); err != nil {
				t.Fatal(err)
			}
			current := filepath.Join(root, "current")
			expectedCurrent, err := os.ReadFile(current)
			if err != nil {
				t.Fatal(err)
			}
			watermark, err := os.ReadFile(filepath.Join(root, "watermark"))
			if err != nil {
				t.Fatal(err)
			}
			if pointer == "missing" {
				err = os.Remove(current)
			} else {
				err = os.WriteFile(current, []byte(previous+"\n"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			before := entryHistoryFiles(t, root)
			view = installationView(t, 2)
			if foreign, err := OpenRetainedInstallation(config); err == nil {
				_ = foreign.Close()
				t.Fatal("accepted foreign Network history")
			}
			if !maps.Equal(before, entryHistoryFiles(t, root)) {
				t.Fatal("foreign Network refusal changed Entry history")
			}
			view = installationView(t, 1)
			owner, err = OpenRetainedInstallation(config)
			if err != nil {
				t.Fatalf("original Network could not recover pointer: %v", err)
			}
			defer owner.Close()
			recoveredCurrent, err := os.ReadFile(current)
			if err != nil {
				t.Fatal(err)
			}
			recoveredWatermark, err := os.ReadFile(filepath.Join(root, "watermark"))
			if err != nil {
				t.Fatal(err)
			}
			if string(recoveredCurrent) != string(expectedCurrent) || string(recoveredWatermark) != string(watermark) {
				t.Fatal("recovery did not restore the original pointer and preserve the floor")
			}
			if got, err := selectEntryPair(owner.entries, 3); err != nil || got != selected {
				t.Fatalf("recovery changed the retained pair: %v", err)
			}
			if err := owner.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Exercise the two Reader openings that can repair a retained pointer. The
// observer supplies a stable view and cancels only the caller being opened.
func TestCanceledOpeningPreservesMissingSelectionPointer(t *testing.T) {
	for _, target := range []string{"entry", "interior"} {
		t.Run(target, func(t *testing.T) {
			view := installationView(t, 1)
			entry, interior := ownedRootFixture(t), ownedRootFixture(t)
			setup, cancel := context.WithCancel(t.Context())
			defer cancel()
			var cancelAtObservation bool
			config := InstallationConfig{EntryRoot: entry, Current: func() (network.RuntimeView, error) {
				if cancelAtObservation {
					cancel()
				}
				return view, nil
			}}
			role := RoleConfig{InteriorRoot: interior, Domain: 3}
			if err := InitializeInstallation(config, role); err != nil {
				t.Fatal(err)
			}
			root := entry
			var shared *Installation
			if target == "interior" {
				root = interior
				var err error
				shared, err = OpenRetainedInstallation(config)
				if err != nil {
					t.Fatal(err)
				}
				defer shared.Close()
			}
			open := func(ctx context.Context) error {
				if shared != nil {
					owner, err := shared.BorrowContext(ctx, role)
					return errors.Join(err, owner.Close())
				}
				owner, err := OpenInstallationContext(ctx, config)
				return errors.Join(err, owner.Close())
			}
			original := entryHistoryFiles(t, root)
			if err := os.Remove(filepath.Join(root, "current")); err != nil {
				t.Fatal(err)
			}
			missing := entryHistoryFiles(t, root)
			cancelAtObservation = true
			if err := open(setup); !errors.Is(err, context.Canceled) || !maps.Equal(missing, entryHistoryFiles(t, root)) {
				t.Fatal("canceled opening changed retained history or lost cancellation", err)
			}
			cancelAtObservation = false
			if err := open(t.Context()); err != nil || !maps.Equal(original, entryHistoryFiles(t, root)) {
				t.Fatal("independent opening did not recover exactly the original pointer", err)
			}
		})
	}
}

func entryHistoryFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string)
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(root, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = string(raw)
	}
	return files
}

func TestRetainedInstallationRefusesLostHistoryWithoutMutation(t *testing.T) {
	for _, lost := range []string{"root", "contents", "lease", "marker", "watermark"} {
		t.Run(lost, func(t *testing.T) {
			view := installationView(t, 1)
			root := ownedRootFixture(t)
			config := InstallationConfig{EntryRoot: root, Current: func() (network.RuntimeView, error) { return view, nil }}
			if err := InitializeInstallation(config); err != nil {
				t.Fatal(err)
			}
			original, err := os.Stat(root)
			if err != nil {
				t.Fatal(err)
			}
			switch lost {
			case "root":
				err = os.RemoveAll(root)
			case "contents":
				for name := range entryHistoryFiles(t, root) {
					if err := os.Remove(filepath.Join(root, name)); err != nil {
						t.Fatal(err)
					}
				}
			case "lease":
				err = os.Remove(filepath.Join(root, rootLockName))
			case "marker":
				err = os.Remove(filepath.Join(root, closedSetMarker))
			case "watermark":
				err = os.Remove(filepath.Join(root, "watermark"))
			}
			if err != nil {
				t.Fatal(err)
			}
			before := entryHistoryFiles(t, root)
			if owner, err := OpenRetainedInstallation(config); err == nil {
				_ = owner.Close()
				t.Fatal("lost history accepted")
			}
			if !maps.Equal(before, entryHistoryFiles(t, root)) {
				t.Fatal("refusal modified history")
			}
			current, err := os.Stat(root)
			if lost == "root" {
				if !os.IsNotExist(err) {
					t.Fatal("refusal recreated root", err)
				}
			} else if err != nil || !os.SameFile(original, current) {
				t.Fatal("refusal replaced original root", err)
			}
		})
	}
}

func TestRetainedEntryContentsLossCannotResampleBeforeExpiry(t *testing.T) {
	config, view := closedEntryFixture(t)
	owner, err := openClosedSets(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := selectEntryPair(owner, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	var remaining []ClosedSetMember
	for _, candidate := range view.Candidates {
		if candidate.NodeID != selected[0].NodeID && candidate.NodeID != selected[1].NodeID {
			remaining = append(remaining, candidate)
		}
	}
	view.Candidates = remaining
	openRetained := func() (*ClosedSets, error) {
		return openClosedSetsMode(t.Context(), config, closedSetRetained, acquireRetainedRootLease)
	}
	owner, err = openRetained()
	if err != nil {
		t.Fatal(err)
	}
	if retained, err := selectEntryPair(owner, 1); err != nil || retained != selected {
		t.Fatal("ordinary retained reopen resampled", err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	for name := range entryHistoryFiles(t, config.Root) {
		if err := os.Remove(filepath.Join(config.Root, name)); err != nil {
			t.Fatal(err)
		}
	}
	if owner, err := openRetained(); err == nil {
		_ = owner.Close()
		t.Fatal("erased history permitted another draw")
	}
	if len(entryHistoryFiles(t, config.Root)) != 0 {
		t.Fatal("refusal recreated selection history")
	}
}

func TestRetainedInstallationCannotRecreateRoleHistory(t *testing.T) {
	for _, lost := range []string{"root", "contents", "lease"} {
		t.Run(lost, func(t *testing.T) {
			view := installationView(t, 1)
			root := ownedRootFixture(t)
			entry, interior := filepath.Join(root, "entry"), filepath.Join(root, "interior")
			for _, path := range []string{entry, interior} {
				if err := inspectRoot(path); err != nil {
					t.Fatal(err)
				}
			}
			config := InstallationConfig{EntryRoot: entry, Current: func() (network.RuntimeView, error) { return view, nil }}
			role := RoleConfig{InteriorRoot: interior, Domain: 3}
			if err := InitializeInstallation(config, role); err != nil {
				t.Fatal(err)
			}
			owner, err := OpenRetainedInstallation(config)
			if err != nil {
				t.Fatal(err)
			}
			borrower, err := owner.Borrow(role)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := borrower.SelectContext(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := borrower.Close(); err != nil {
				t.Fatal(err)
			}
			if err := owner.Close(); err != nil {
				t.Fatal(err)
			}
			switch lost {
			case "root":
				err = os.RemoveAll(interior)
			case "contents":
				for name := range entryHistoryFiles(t, interior) {
					if err := os.Remove(filepath.Join(interior, name)); err != nil {
						t.Fatal(err)
					}
				}
			case "lease":
				err = os.Remove(filepath.Join(interior, rootLockName))
			}
			if err != nil {
				t.Fatal(err)
			}
			before := entryHistoryFiles(t, interior)
			owner, err = OpenRetainedInstallation(config)
			if err != nil {
				t.Fatal("Entry history was not lost", err)
			}
			if borrower, err := owner.Borrow(role); err == nil {
				_ = borrower.Close()
				t.Fatal("lost role history accepted")
			}
			if err := owner.Close(); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(before, entryHistoryFiles(t, interior)) {
				t.Fatal("refusal recreated role history")
			}
		})
	}
}
