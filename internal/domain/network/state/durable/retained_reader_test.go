package durable

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The repair reader removes nothing, so it reads the committed history below
// the staging of an interrupted transaction and leaves every byte in place.
// Only a writable opening removes that staging; no full Open is needed.
func TestRetainedReaderReadsBelowInterruptedStagingAndRemovesNothing(t *testing.T) {
	for _, leftover := range interruptedStagingLeftovers {
		t.Run(leftover.name, func(t *testing.T) {
			path, controlName, control, generation := retainedTestHistory(t)
			clean := retainedTreeOf(t, path)
			if _, err := leftover.plant(path); err != nil {
				t.Fatal(err)
			}
			withStaging := retainedTreeOf(t, path)
			reader, err := OpenRetainedReader(path, testLimits())
			if err != nil {
				t.Fatalf("repair reader refused the staging of an interrupted transaction: %v", err)
			}
			if current, generations, err := reader.ReadState(); err != nil || current != generation.Name || len(generations) != 1 {
				t.Fatalf("repair reader State below interrupted staging: current=%q count=%d err=%v", current, len(generations), err)
			}
			if name, raw, err := reader.ReadControl(); err != nil || name != controlName || !bytes.Equal(raw, control) {
				t.Fatalf("repair reader control below interrupted staging: name=%q raw=%q err=%v", name, raw, err)
			}
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			retainedTreeUnchanged(t, path, withStaging)
			retained, err := OpenRetained(path, testLimits())
			if err != nil {
				t.Fatal(err)
			}
			if err := retained.Close(); err != nil {
				t.Fatal(err)
			}
			retainedTreeUnchanged(t, path, clean)
		})
	}
}

// The reader never admits more than a writable opening removes. A staging
// name of another type or outside its own directory, and a committed history
// beyond its bound, are refused as before and the refusal removes nothing.
// writable names what the writable retained opening does with the same entry.
func TestRetainedReaderRefusesWhatNoWritableOpeningRemoves(t *testing.T) {
	for _, uncertain := range []struct {
		name     string
		writable string
		plant    func(root string, generation Generation) error
	}{
		{"generation-staging-file", "refuses",
			func(root string, _ Generation) error {
				return os.WriteFile(filepath.Join(root, "generations", ".stage-not-a-directory"), []byte("interrupted"), 0o600)
			}},
		{"control-generation-staging-file", "removes",
			func(root string, _ Generation) error {
				return os.WriteFile(filepath.Join(root, "distribution", "generations", ".stage-not-a-directory"), []byte("interrupted"), 0o600)
			}},
		{"pointer-staging-directory", "refuses",
			func(root string, _ Generation) error {
				return os.Mkdir(filepath.Join(root, ".current-not-a-file"), 0o700)
			}},
		{"profile-staging-directory", "refuses",
			func(root string, _ Generation) error {
				return os.Mkdir(filepath.Join(root, ".closed-profile-not-a-file"), 0o700)
			}},
		{"control-pointer-staging-directory", "removes",
			func(root string, _ Generation) error {
				return os.Mkdir(filepath.Join(root, "distribution", ".current-not-a-file"), 0o700)
			}},
		{"staging-inside-a-generation", "keeps",
			func(root string, generation Generation) error {
				return os.Mkdir(filepath.Join(root, "generations", generation.Name, ".stage-not-a-location"), 0o700)
			}},
		{"committed-generations-beyond-bound", "refuses",
			func(root string, _ Generation) error {
				owner, err := OpenRetained(root, testLimits())
				if err != nil {
					return err
				}
				for index := range maximumStateGenerations - 1 {
					digest := sha256.Sum256([]byte(fmt.Sprintf("generation %d", index)))
					if err := owner.CommitState(Generation{Name: hex.EncodeToString(digest[:]), Epoch: []byte("epoch")}); err != nil {
						_ = owner.Close()
						return err
					}
				}
				if err := owner.Close(); err != nil {
					return err
				}
				// Construct a historical over-bound inventory without using the
				// current writer, which correctly refuses the 65th generation.
				digest := sha256.Sum256([]byte("historical excess generation"))
				extra := Generation{Name: hex.EncodeToString(digest[:]), Epoch: []byte("epoch")}
				directory := filepath.Join(root, "generations", extra.Name)
				if err := os.Mkdir(directory, 0o700); err != nil {
					return err
				}
				if err := writeStateGeneration(directory, extra); err != nil {
					return err
				}
				return os.Mkdir(filepath.Join(root, "generations", ".stage-interrupted"), 0o700)
			}},
	} {
		t.Run(uncertain.name, func(t *testing.T) {
			path, _, _, generation := retainedTestHistory(t)
			clean := retainedTreeOf(t, path)
			if err := uncertain.plant(path, generation); err != nil {
				t.Fatal(err)
			}
			before := retainedTreeOf(t, path)
			reader, err := OpenRetainedReader(path, testLimits())
			if err == nil {
				_, _, err = reader.ReadState()
				err = errors.Join(err, reader.Close())
			}
			if err == nil {
				t.Fatal("repair reader read below an entry that no writable opening removes")
			}
			retainedTreeUnchanged(t, path, before)
			retained, err := OpenRetained(path, testLimits())
			if err == nil {
				_ = retained.Close()
			}
			switch uncertain.writable {
			case "refuses":
				if err == nil {
					t.Fatal("retained open cleaned an entry it does not own")
				}
				retainedTreeUnchanged(t, path, before)
			case "removes":
				if err != nil {
					t.Fatal(err)
				}
				retainedTreeUnchanged(t, path, clean)
			case "keeps":
				if err != nil {
					t.Fatal(err)
				}
				retainedTreeUnchanged(t, path, before)
			}
		})
	}
}
