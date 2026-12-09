//go:build linux || darwin || windows

package store_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/reachability"
	descriptorstore "github.com/dianabuilds/ardents-network/internal/domain/reachability/store"
	"github.com/dianabuilds/ardents-network/tests/descriptorfixture"
)

func TestRetainedStoreMissingHistoryNeverCreatesOrRepairs(t *testing.T) {
	for _, missing := range []string{"root", ".ardents-reachability-store-v3", ".ardents-reachability-store-lock", "records", "stage"} {
		t.Run(missing, func(t *testing.T) {
			parent := t.TempDir()
			root := filepath.Join(parent, "store")
			config := descriptorstore.Config{Root: root, Network: [32]byte{1}}
			if missing == "root" {
				if store, err := descriptorstore.OpenRetained(config); err == nil {
					store.Close()
					t.Fatal("missing root accepted")
				}
				if _, err := os.Lstat(root); !os.IsNotExist(err) {
					t.Fatal("retained opening created root", err)
				}
				return
			}
			store, err := descriptorstore.Open(config)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			if missing == "stage" {
				stage := filepath.Join(root, "records", ".record-stage")
				raw := []byte("original uncertain unpublished write")
				if err := os.WriteFile(stage, raw, 0600); err != nil {
					t.Fatal(err)
				}
				if store, err := descriptorstore.OpenRetained(config); err == nil {
					store.Close()
					t.Fatal("uncertain stage adopted")
				}
				after, err := os.ReadFile(stage)
				if err != nil || !bytes.Equal(raw, after) {
					t.Fatal("retained opening repaired uncertain stage", err)
				}
			} else {
				path := filepath.Join(root, missing)
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if store, err := descriptorstore.OpenRetained(config); err == nil {
					store.Close()
					t.Fatal("missing history accepted")
				}
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatal("retained opening recreated history", err)
				}
			}
		})
	}
}

func TestRetainedStoreReopensOriginalSignedRecord(t *testing.T) {
	raw, target, network, profile, at := descriptorfixture.Fixed(3, 0x11)
	config := descriptorstore.Config{Root: t.TempDir(), Network: network}
	store, err := descriptorstore.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish(raw, profile, at, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	retained, err := descriptorstore.OpenRetained(config)
	if err != nil {
		t.Fatal(err)
	}
	got, outcome, readErr := retained.Lookup(target, profile, at)
	closeErr := retained.Close()
	if readErr != nil || closeErr != nil || outcome != reachability.Accepted || !bytes.Equal(raw, got) {
		t.Fatal("original signed floor differs", outcome, readErr, closeErr)
	}
}

// A first initialization interrupted between creating the marker and finishing
// its write leaves a root that no opening completes. The initializing opening,
// the retained opening and repair refuse with the cause named, the partial
// bytes stay as they are, and a root that already holds records keeps its
// floors. The neighbouring state, no marker above empty records, is recovered.
func TestStoreInterruptedFirstMarkerIsRefusedAndNeverCompleted(t *testing.T) {
	raw, target, network, profile, at := descriptorfixture.Fixed(3, 0x11)
	marker := ".ardents-reachability-store-v3"
	for _, torn := range []struct {
		name string
		raw  []byte
	}{
		{"empty", nil},
		{"partial", []byte("ardents-reach")},
	} {
		t.Run(torn.name, func(t *testing.T) {
			for _, withRecord := range []bool{false, true} {
				config := descriptorstore.Config{Root: t.TempDir(), Network: network}
				store, err := descriptorstore.Open(config)
				if err != nil {
					t.Fatal(err)
				}
				if withRecord {
					if outcome, err := store.Publish(raw, profile, at, func() error { return nil }); err != nil || outcome != reachability.Accepted {
						t.Fatalf("publish before the interruption: %v %v", outcome, err)
					}
				}
				if err := store.Close(); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(config.Root, marker), torn.raw, 0600); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if store, err := descriptorstore.Open(config); err == nil || !strings.Contains(err.Error(), "marker is incomplete from an interrupted first initialization") {
						_ = store.Close()
						t.Fatalf("initializing opening of a root with records=%v: %v", withRecord, err)
					}
				}
				if store, err := descriptorstore.OpenRetained(config); err == nil || !strings.Contains(err.Error(), "marker is incomplete from an interrupted first initialization") {
					_ = store.Close()
					t.Fatalf("retained opening of a root with records=%v: %v", withRecord, err)
				}
				if err := descriptorstore.RepairStage(config); err == nil || !strings.Contains(err.Error(), "marker is incomplete from an interrupted first initialization") {
					t.Fatalf("repair of a root with records=%v: %v", withRecord, err)
				}
				after, err := os.ReadFile(filepath.Join(config.Root, marker))
				if err != nil || !bytes.Equal(after, torn.raw) {
					t.Fatalf("refused marker changed: %q %v", after, err)
				}
				if !withRecord {
					continue
				}
				// The record is intact: restoring the exact marker by its owner's
				// bytes is the only way back, and the floor is still there.
				if err := os.WriteFile(filepath.Join(config.Root, marker), []byte("ardents-reachability-store-v3\n"), 0600); err != nil {
					t.Fatal(err)
				}
				store, openErr := descriptorstore.Open(config)
				if openErr != nil {
					t.Fatal(openErr)
				}
				_, outcome, lookupErr := store.Lookup(target, profile, at)
				if err := errors.Join(lookupErr, store.Close()); err != nil || outcome != reachability.Accepted {
					t.Fatalf("floor lost below a torn marker: %v %v", outcome, err)
				}
			}
		})
	}
	// Control: the neighbouring state of the same initialization, no marker
	// above empty records, is recovered by the initializing opening.
	config := descriptorstore.Config{Root: t.TempDir(), Network: network}
	store, err := descriptorstore.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(config.Root, marker)); err != nil {
		t.Fatal(err)
	}
	store, err = descriptorstore.Open(config)
	if err != nil {
		t.Fatalf("marker-absent root was not recovered: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}
