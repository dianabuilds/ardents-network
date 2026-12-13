package custody

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use synthetic retained Name history so filling the public index needs no
// passwords or key material. The real Authority sorts before these entries.
func retainedNames(n int) []authorityFloor {
	floors := make([]authorityFloor, n)
	for i := range floors {
		floors[i] = floorFromState(authorityState{
			Binding: AuthorityBinding{Environment: [32]byte{2}, Network: [32]byte{3}, Root: [32]byte{4},
				Kind: AuthorityName, IDCommitment: [32]byte{byte(i >> 8), byte(i)}},
			Generation: 1, Watermarks: []Watermark{{Domain: "a"}},
		})
	}
	return floors
}

func floorBytes(t *testing.T, floors []authorityFloor) []byte {
	t.Helper()
	raw, err := marshalCanonical(floorDocument{Profile: "ardents-authority-floor-v1", SchemaVersion: 1, Floors: floors})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestVaultFloorCountBeforeRecordPublication(t *testing.T) {
	f := newAllocationVaultFixture(t)
	v := f.vault
	bundle := filepath.Join(t.TempDir(), "recovery.bundle")
	secret := []byte("different recovery bundle password")
	binding := f.created.Authority.Binding
	if _, err := v.Execute(t.Context(), Operation{Kind: OperationExportRecoveryBundle, RecordID: f.created.RecordID, Expected: binding, Path: bundle}, &sequenceSecrets{values: [][]byte{f.password, secret, secret}}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Execute(t.Context(), Operation{Kind: OperationPurgeVaultRecord, RecordID: f.created.RecordID, Expected: binding}, &sequenceSecrets{values: [][]byte{f.password}, confirm: true}); err != nil {
		t.Fatal(err)
	}
	retained, err := v.readFloors()
	if err != nil || len(retained) != 1 {
		t.Fatalf("purge lost floor: %v", err)
	}
	full := floorBytes(t, append(retained, retainedNames(maximumVaultRecords-1)...))
	if err := writeAtomicPrivate(v.floors, full); err != nil {
		t.Fatal(err)
	}
	create := Operation{Kind: OperationCreateAdmissionAuthority, Binding: binding}
	create.Binding.IDCommitment = [32]byte{}
	restore := Operation{Kind: OperationRestoreRecoveryBundle, Path: bundle, Expected: binding}
	checkRefusal := func(t *testing.T, target *Vault, want []byte, op Operation, input ...[]byte) {
		t.Helper()
		if _, err := target.Execute(t.Context(), op, &sequenceSecrets{values: input}); !errors.Is(err, ErrInvalid) {
			t.Errorf("full index: %v", err)
		}
		if empty, err := target.isEmpty(); err != nil || !empty {
			t.Errorf("record published despite full history: %v", err)
		}
		if got, err := os.ReadFile(target.floors); err != nil || !bytes.Equal(got, want) {
			t.Errorf("history replaced on refusal: %v", err)
		}
	}
	t.Run("create", func(t *testing.T) {
		checkRefusal(t, v, full, create, f.password, f.password)
	})
	t.Run("restore", func(t *testing.T) {
		other, err := Open(VaultConfig{Root: testVaultPath(t)})
		if err != nil {
			t.Fatal(err)
		}
		defer other.Close()
		otherFull := floorBytes(t, retainedNames(maximumVaultRecords))
		if err := writeAtomicPrivate(other.floors, otherFull); err != nil {
			t.Fatal(err)
		}
		checkRefusal(t, other, otherFull, restore, secret, f.password, f.password)
	})
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(VaultConfig{Root: v.root})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	floors, err := reopened.readFloors()
	if err != nil || len(floors) != maximumVaultRecords {
		t.Fatalf("reopen: %d, %v", len(floors), err)
	}
	if err := writeAtomicPrivate(reopened.floors, floorBytes(t, floors[1:])); err != nil {
		t.Fatal(err)
	}
	restored, err := reopened.Execute(t.Context(), restore, &sequenceSecrets{values: [][]byte{secret, f.password, f.password}})
	if err != nil || restored.State != RecordAuthorityLocked {
		t.Fatalf("last slot: %v", err)
	}
	got, err := reopened.readFloors()
	if err != nil || len(got) != maximumVaultRecords {
		t.Fatalf("last slot count: %d, %v", len(got), err)
	}
	if _, err := reopened.Execute(t.Context(), Operation{Kind: OperationPurgeVaultRecord, RecordID: restored.RecordID, Expected: binding}, &sequenceSecrets{values: [][]byte{f.password}, confirm: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Execute(t.Context(), restore, &sequenceSecrets{values: [][]byte{secret, f.password, f.password}}); err != nil {
		t.Fatalf("exact restore at limit: %v", err)
	}
}

// Pad the canonical encoding with valid, sorted watermark domains.
func fillFloorBytes(t *testing.T, floors []authorityFloor, size int) {
	t.Helper()
	for i := 1; i < len(floors); i++ {
		for j := 1; j <= 10; j++ {
			floors[i].Watermarks = append(floors[i].Watermarks, Watermark{Domain: fmt.Sprintf("b%02d", j)})
		}
	}
	left := size - len(floorBytes(t, floors))
	for i := 1; i < len(floors) && left > 0; i++ {
		for j := range floors[i].Watermarks {
			m := &floors[i].Watermarks[j]
			n := min(left, maximumWatermarkDomainBytes-len(m.Domain))
			m.Domain += strings.Repeat("x", n)
			left -= n
		}
	}
	if left != 0 {
		t.Fatalf("cannot pad history by %d bytes", left)
	}
}

func TestVaultFloorBytesBeforeServiceSuccessor(t *testing.T) {
	f := newServiceVaultFixture(t)
	v := f.vault
	original, err := v.readFloors()
	if err != nil {
		t.Fatal(err)
	}

	op := f.request(f.now, f.now.Add(time.Hour), f.created.RecordID)
	// Only the not-after watermark grows, from one decimal digit to ten.
	for _, over := range []int{1, 0} {
		candidate := append([]authorityFloor{original[0]}, retainedNames(maximumVaultRecords-1)...)
		fillFloorBytes(t, candidate, maximumFloorBytes-9+over)
		before := floorBytes(t, candidate)
		if err := writeAtomicPrivate(v.floors, before); err != nil {
			t.Fatal(err)
		}
		_, err := v.Execute(t.Context(), op, &sequenceSecrets{values: [][]byte{f.password}})
		if over == 1 {
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("one byte over: %v", err)
			}
			if records, err := os.ReadDir(v.records); err != nil || len(records) != 1 {
				t.Errorf("successor published before capacity refusal: %v", err)
			}
			if got, err := os.ReadFile(v.floors); err != nil || !bytes.Equal(got, before) {
				t.Errorf("changed history on refusal: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(v.floors); err != nil || len(got) != maximumFloorBytes {
			t.Fatalf("exact byte limit: %d, %v", len(got), err)
		}
	}
}

func TestVaultFloorOrderAndStrictAdvance(t *testing.T) {
	v, err := Open(VaultConfig{Root: testVaultPath(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	var floors []authorityFloor
	var states []authorityState
	for _, kind := range []AuthorityKind{AuthorityAdmission, AuthorityName, AuthorityService} {
		state := authorityState{Binding: AuthorityBinding{Kind: kind, IDCommitment: [32]byte{1}}, Generation: 2, Revision: 1, Watermarks: []Watermark{{Domain: "a", Value: 1}}}
		states = append(states, state)
		floors = append(floors, floorFromState(state))
	}
	for _, invalid := range [][]authorityFloor{{floors[1], floors[0]}, {floors[0], floors[0]}} {
		if err := writeAtomicPrivate(v.floors, floorBytes(t, invalid)); err != nil {
			t.Fatal(err)
		}
		if _, err := v.readFloors(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted out-of-order or duplicate binding: %v", err)
		}
	}
	for i, state := range states {
		partial := append([]authorityFloor(nil), floors[:i]...)
		partial = append(partial, floors[i+1:]...)
		updated, raw, err := encodeFloorAdvance(partial, state)
		if err != nil || !bytes.Equal(raw, floorBytes(t, floors)) {
			t.Fatalf("insert %s: %v", state.Binding.Kind, err)
		}
		if floor, found := floorFor(updated, state.Binding); !found || floor.Kind != state.Binding.Kind {
			t.Fatalf("lookup %s", state.Binding.Kind)
		}
		next := state
		next.Generation++
		next.Revision++
		if _, _, err := encodeFloorAdvance(updated, next); !errors.Is(err, ErrInvalid) {
			t.Fatal("accepted unchanged watermark")
		}
		next.Watermarks = []Watermark{{Domain: "a", Value: 2}}
		expected := append([]authorityFloor(nil), floors...)
		expected[i] = floorFromState(next)
		_, raw, err = encodeFloorAdvance(updated, next)
		if err != nil || !bytes.Equal(raw, floorBytes(t, expected)) {
			t.Fatalf("replace %s: %v", state.Binding.Kind, err)
		}
	}
}

func TestVaultFloorBytesBeforeAdmissionLedger(t *testing.T) {
	f := newAllocationVaultFixture(t)
	v := f.vault
	// The ninth permission changes generation 9 to 10, adding one byte.
	for i := range 8 {
		receipt, err := v.Execute(t.Context(), f.request(t, 1), &sequenceSecrets{values: [][]byte{f.password}})
		if err != nil || receipt.Authority.Generation != uint64(i+2) {
			t.Fatalf("advance %d: %v", i, err)
		}
	}
	floors, err := v.readFloors()
	if err != nil {
		t.Fatal(err)
	}
	floors = append(floors, retainedNames(maximumVaultRecords-1)...)
	fillFloorBytes(t, floors, maximumFloorBytes)
	before := floorBytes(t, floors)
	if err := writeAtomicPrivate(v.floors, before); err != nil {
		t.Fatal(err)
	}
	ledger, err := admissionLedgerPath(v.root, f.created.RecordID)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := v.Execute(t.Context(), f.request(t, 1), &sequenceSecrets{values: [][]byte{f.password}})
	if !errors.Is(err, ErrInvalid) || len(receipt.AdmissionPermission) != 0 {
		t.Fatalf("growth at limit: %v", err)
	}
	for path, want := range map[string][]byte{ledger: previous, v.floors: before} {
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Errorf("refusal changed %s: %v", filepath.Base(path), err)
		}
	}
}

func TestVaultFloorCommitRechecksCapacity(t *testing.T) {
	v, err := Open(VaultConfig{Root: testVaultPath(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	state := authorityState{Binding: AuthorityBinding{Kind: AuthorityName, Environment: [32]byte{1}}, Generation: 1, Watermarks: []Watermark{{Domain: "a"}}}
	if err := checkFloorCapacity(retainedNames(maximumVaultRecords-1), state); err != nil {
		t.Fatal(err)
	}
	// Change the retained history between preflight and the commit decision.
	full := floorBytes(t, retainedNames(maximumVaultRecords))
	if err := writeAtomicPrivate(v.floors, full); err != nil {
		t.Fatal(err)
	}
	_, finish, err := v.begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(v.advanceFloor(state)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("commit at capacity: %v", err)
	}
	if got, err := os.ReadFile(v.floors); err != nil || !bytes.Equal(got, full) {
		t.Errorf("commit replaced full history: %v", err)
	}
}

func BenchmarkFloorLookup(b *testing.B) {
	floors := retainedNames(maximumVaultRecords)
	for _, tc := range []struct {
		name  string
		id    [32]byte
		found bool
	}{
		{"first", [32]byte{}, true}, {"last", [32]byte{3, 255}, true}, {"absent", [32]byte{4}, false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			binding := AuthorityBinding{Environment: [32]byte{2}, Network: [32]byte{3}, Root: [32]byte{4}, Kind: AuthorityName, IDCommitment: tc.id}
			b.ReportAllocs()
			for b.Loop() {
				if _, ok := floorFor(floors, binding); ok != tc.found {
					b.Fatal("wrong lookup")
				}
			}
		})
	}
}
