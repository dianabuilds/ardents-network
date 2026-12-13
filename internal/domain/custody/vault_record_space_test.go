package custody

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fillRecordDirectory(t *testing.T, directory string, count int) {
	t.Helper()
	for i := range count {
		if err := os.WriteFile(recordPath(directory, fmt.Sprintf("%032x", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecordSpaceSharedLastSlot(t *testing.T) {
	f := newServiceVaultFixture(t)
	v := f.vault
	floor, err := os.ReadFile(v.floors)
	if err != nil {
		t.Fatal(err)
	}
	fillRecordDirectory(t, v.quarantine, 1023)
	op := f.request(f.now, f.now.Add(time.Hour), f.created.RecordID)
	issue := func() (Receipt, error) {
		return v.Execute(t.Context(), op, &sequenceSecrets{values: [][]byte{f.password}})
	}
	if receipt, err := issue(); !errors.Is(err, ErrInvalid) || len(receipt.ServiceResponse) != 0 || receipt.RecordID != "" {
		t.Fatalf("full Vault returned a result or wrong error: %v", err)
	}
	after, err := os.ReadFile(v.floors)
	if err != nil || !bytes.Equal(floor, after) {
		t.Fatalf("refusal changed history: %v", err)
	}
	entries, err := os.ReadDir(v.records)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(recordPath(v.records, f.created.RecordID)) {
		t.Fatalf("unexpected publication or temporary: %v %v", entries, err)
	}
	if err := os.Remove(recordPath(v.quarantine, fmt.Sprintf("%032x", 0))); err != nil {
		t.Fatal(err)
	}
	if receipt, err := issue(); err != nil || len(receipt.ServiceResponse) == 0 || receipt.Authority.Generation != f.created.Authority.Generation+1 {
		t.Fatalf("last slot: %v", err)
	}
}

func TestRecordSpaceStopsBeforeQuarantine(t *testing.T) {
	v, err := Open(VaultConfig{Root: testVaultPath(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	// A closed second root makes even an attempted listing observable.
	if err := v.storage.directory(v.quarantine).root.Close(); err != nil {
		t.Fatal(err)
	}
	if err := v.reserveRecordSpace(1); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("control: %v", err)
	}
	fillRecordDirectory(t, v.records, 1024)
	if err := v.reserveRecordSpace(1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("record limit reached quarantine: %v", err)
	}
}

func TestRecordSpaceSharedBytesAndInvalidEntries(t *testing.T) {
	v, err := Open(VaultConfig{Root: testVaultPath(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	const id = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	for _, dir := range []string{v.records, v.quarantine} {
		if err := os.WriteFile(recordPath(dir, id), []byte("ab"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.reserveRecordSpace(1<<30 - 4); err != nil {
		t.Fatal(err)
	}
	if err := v.reserveRecordSpace(1<<30 - 3); !errors.Is(err, ErrInvalid) {
		t.Fatalf("one byte over: %v", err)
	}
	bad := filepath.Join(v.quarantine, "unexpected")
	if err := os.WriteFile(bad, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := v.reserveRecordSpace(1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid name: %v", err)
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(recordPath(v.quarantine, "cccccccccccccccccccccccccccccccc"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := v.reserveRecordSpace(1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("directory: %v", err)
	}
	if err := v.storage.directory(v.quarantine).root.Close(); err != nil {
		t.Fatal(err)
	}
	if err := v.reserveRecordSpace(1<<30 - 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("byte limit reached quarantine: %v", err)
	}
}
