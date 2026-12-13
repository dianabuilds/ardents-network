//go:build linux

package endpoint

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/attempts"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
)

func historyPreparationPlan(t *testing.T, role string) (HeadlessPlan, source.Bundle, []byte) {
	t.Helper()
	return historyPlanWithSigner(t, role, false)
}
func historyPlanWithSigner(t *testing.T, role string, delegated bool) (HeadlessPlan, source.Bundle, []byte) {
	t.Helper()
	root := t.TempDir()
	encoded := func(n byte) string { key := [32]byte{n}; return hex.EncodeToString(key[:]) }
	authority := ed25519.NewKeyFromSeed(make([]byte, 32))
	nodeSeed := [32]byte{1}
	nodeKey := ed25519.NewKeyFromSeed(nodeSeed[:])
	facts, _ := participantStockFactsAt(t, time.Now().UTC(), 2)
	spec := networkfixture.ClosedSpec{NetworkID: facts.NetworkID, Seed: [32]byte{7}, IssuanceAuthority: facts.IssuanceAuthorityKey,
		Number: 1, NotBefore: facts.NotBefore, NotAfter: facts.NotAfter, Authority: authority,
		Nodes: []networkfixture.ClosedNode{{RecordSpec: networkfixture.RecordSpec{NodeID: facts.IssuerNodeID, Generation: 1,
			ValidFrom: facts.NotBefore, ValidUntil: facts.NotAfter, Endpoint: "127.0.0.1:4401", Carrier: "ardents-carrier-tcp-tls-v2", Capability: 2, Capacity: 3, PrivateKey: nodeKey}, RoleDomain: 2, Subrole: 6}}}
	for _, key := range facts.TokenKeys[:facts.TokenKeyCount] {
		spec.Keys = append(spec.Keys, networkfixture.ClosedTokenKey{WindowStart: key.WindowStart, Class: key.Class, SPKI: key.SPKI[:]})
	}
	if delegated {
		offline := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{51}, 32))
		scope := admission.PermissionSignerScope{Network: facts.NetworkID, Issuer: facts.IssuerNodeID, Duty: 1, Signer: [32]byte{52}}
		certificate, err := admission.DelegatePermissionSigner(scope, offline)
		if err != nil {
			t.Fatal(err)
		}
		spec.IssuanceAuthority = [32]byte(offline.Public().(ed25519.PublicKey))
		spec.Delegated = &networkfixture.DelegatedAdmission{PermissionSigner: scope.Signer, ScheduleSigner: [32]byte{53}, Certificate: certificate}
		auth := spec.Nodes[0]
		auth.NodeID = [32]byte{54}
		auth.Subrole = 7
		auth.Endpoint = "127.0.0.1:4402"
		auth.PrivateKey = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{55}, 32))
		spec.Nodes = append(spec.Nodes, auth)
		spec.NotBefore = time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
		spec.NotAfter = spec.NotBefore.Add(30 * time.Minute)
		spec.Keys = spec.Keys[:3]
		for i := range spec.Keys {
			spec.Keys[i].WindowStart = spec.NotBefore
		}
		for i := range spec.Nodes {
			spec.Nodes[i].ValidFrom = spec.NotBefore
			spec.Nodes[i].ValidUntil = spec.NotAfter
		}
	}
	signed, err := networkfixture.BuildClosed(spec)
	if err != nil {
		t.Fatal(err)
	}
	public := hex.EncodeToString(authority.Public().(ed25519.PublicKey))
	plan := HeadlessPlan{Schema: "ardents-headless-runtime-v2", Role: role,
		NetworkStateRoot: filepath.Join(root, "state"), LocalRoleStateRoot: filepath.Join(root, "participation"),
		ApplicationTokenRoot: filepath.Join(root, "stock"), TimeConfidenceFile: filepath.Join(root, "clock"),
		EntryStateRoot: filepath.Join(root, "route"),
		NetworkID:      encoded(1), NetworkAuthorities: []string{public}, ClosedProfileAuthority: public, NetworkThreshold: 1}
	for _, path := range []string{plan.NetworkStateRoot, plan.LocalRoleStateRoot, plan.ApplicationTokenRoot, plan.EntryStateRoot} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(plan.TimeConfidenceFile, nil, 0644); err != nil {
		t.Fatal(err)
	}
	return plan, source.Bundle{Epoch: signed.Epoch.Raw, Inputs: signed.Epoch.Inputs, Materials: signed.Epoch.Materials}, signed.Profile
}

type historyEntry struct {
	Mode fs.FileMode
	Data string
}

func historyInventory(t *testing.T, root string) map[string]historyEntry {
	t.Helper()
	inventory := make(map[string]historyEntry)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var raw []byte
		if info.Mode().IsRegular() {
			raw, err = os.ReadFile(path)
			if err != nil {
				return err
			}
		}
		name, err := filepath.Rel(root, path)
		inventory[name] = historyEntry{info.Mode(), string(raw)}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return inventory
}

func TestParticipantInitialHistoriesAreExplicitAndRetained(t *testing.T) {
	for _, role := range []string{"reader", ""} {
		t.Run("role="+role, func(t *testing.T) {
			plan, bundle, profile := historyPreparationPlan(t, role)
			if err := PrepareHistories(t.Context(), plan, bundle, profile); err != nil {
				t.Fatal(err)
			}
			// Genuine signed State reopens with its accepted generation. No
			// Startup, Source transport or runtime success is supplied by this test.
			config, err := plan.Network()
			if err != nil {
				t.Fatal(err)
			}
			network, err := state.OpenRetained(config)
			if err != nil {
				t.Fatal(err)
			}
			if current, err := network.CurrentRuntime(); err != nil || current.Profile().Epoch != 1 {
				t.Fatal("signed preparation lost original State", err)
			}
			entryOwner, err := selection.OpenRetainedInstallation(selection.InstallationConfig{EntryRoot: filepath.Join(plan.EntryStateRoot, "entry"), Current: network.CurrentRuntime})
			if err != nil {
				t.Fatal("first preparation did not initialize genuine Entry owner", err)
			}
			readerRole, err := entryOwner.Borrow(selection.RoleConfig{InteriorRoot: filepath.Join(plan.EntryStateRoot, "reader-interior"), Domain: 1})
			if err != nil {
				t.Fatal("Reader Interior was not explicitly prepared", err)
			}
			if err := readerRole.Close(); err != nil {
				t.Fatal(err)
			}
			if err := entryOwner.Close(); err != nil {
				t.Fatal(err)
			}
			if err := network.Close(); err != nil {
				t.Fatal(err)
			}
			participation, err := duty.Open(duty.Config{Root: plan.LocalRoleStateRoot, Clock: time.Now})
			if err != nil {
				t.Fatal(err)
			}
			if err := participation.Close(); err != nil {
				t.Fatal(err)
			}
			names := []string{"reader"}
			if role == "" {
				names = append(names, "publisher")
			}
			for _, name := range names {
				journal, err := attempts.OpenRetained(filepath.Join(plan.ApplicationTokenRoot, name), config.NetworkID, time.Now)
				if err != nil {
					t.Fatal(err)
				}
				if err := journal.Close(); err != nil {
					t.Fatal(err)
				}
			}
			entries, err := os.ReadDir(plan.ApplicationTokenRoot)
			if err != nil || len(entries) != len(names) {
				t.Fatal("unexpected role histories", entries, err)
			}
			root := filepath.Dir(plan.NetworkStateRoot)
			before := historyInventory(t, root)
			if err := PrepareHistories(t.Context(), plan, bundle, profile); err == nil {
				t.Fatal("completed preparation replayed")
			}
			if !reflect.DeepEqual(before, historyInventory(t, root)) {
				t.Fatal("repeat changed history")
			}
		})
	}
}

func TestUnopenedActivationInputsBoundToPreparedRoles(t *testing.T) {
	for _, role := range []string{"reader", ""} {
		t.Run("role="+role, func(t *testing.T) {
			plan, bundle, profile := historyPreparationPlan(t, role)
			root := filepath.Join(filepath.Dir(plan.NetworkStateRoot), "activation")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			if err := PrepareHistories(t.Context(), plan, bundle, profile, root); err != nil {
				t.Fatal(err)
			}
			roles := []string{"reader"}
			if role == "" {
				roles = append(roles, "publisher")
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 4*len(roles) {
				t.Fatalf("unexpected activation inventory: %d entries, %v", len(entries), err)
			}
			seen := make(map[string]bool)
			for _, name := range roles {
				lock, err := os.Lstat(filepath.Join(root, name+".lock"))
				if err != nil || !lock.Mode().IsRegular() || lock.Mode().Perm() != 0600 {
					t.Fatal("activation lease is not a private regular file", err)
				}
				raw, err := os.ReadFile(filepath.Join(root, name+"-registration.json"))
				if err != nil {
					t.Fatal(err)
				}
				var reg admission.ActivationRegistration
				if err := json.Unmarshal(raw, &reg); err != nil {
					t.Fatal(err)
				}
				if reg.Schema != "ardents-admission-registration-v1" || reg.Role != name || reg.Network != plan.NetworkID ||
					reg.DutyGeneration == 0 || len(reg.Issuer) != 64 {
					t.Fatal("registration differs from the prepared binding")
				}
				for i, slot := range []string{"first", "spare"} {
					path := filepath.Join(root, name+"-"+slot+".seed")
					info, err := os.Lstat(path)
					if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
						t.Fatal("activation input is not private", err)
					}
					seed, err := os.ReadFile(path)
					if err != nil || len(seed) != ed25519.SeedSize {
						t.Fatal("invalid protected input", err)
					}
					key := ed25519.NewKeyFromSeed(seed)
					clear(seed)
					public := hex.EncodeToString(key.Public().(ed25519.PublicKey))
					clear(key)
					if seen[public] || public != reg.PublicKeys[i] {
						t.Fatal("reused or mismatched activation key")
					}
					seen[public] = true
				}
			}
			before := historyInventory(t, root)
			if err := PrepareHistories(t.Context(), plan, bundle, profile, root); err == nil {
				t.Fatal("second preparation accepted")
			}
			if !reflect.DeepEqual(before, historyInventory(t, root)) {
				t.Fatal("activation inputs changed on retry")
			}
		})
	}
}

func TestActivationRegistrationWaitsForBothDurableInputs(t *testing.T) {
	plan, bundle, profile := historyPreparationPlan(t, "reader")
	root := filepath.Join(filepath.Dir(plan.NetworkStateRoot), "activation")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	spare := filepath.Join(root, "reader-spare.seed")
	// Introduce a conflicting entry after the actual vacant-root check.
	// Preparation must preserve it and cannot publish the registration.
	err := prepareHistories(t.Context(), plan, bundle, profile, root, func() {
		if err := os.WriteFile(spare, []byte("existing"), 0600); err != nil {
			t.Fatal(err)
		}
	})
	if !errors.Is(err, os.ErrExist) {
		t.Fatal("expected exclusive spare creation to refuse", err)
	}
	if raw, err := os.ReadFile(spare); err != nil || string(raw) != "existing" {
		t.Fatal("previous spare changed", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "reader-registration.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial role exposed a registration", err)
	}
	first, err := os.Lstat(filepath.Join(root, "reader-first.seed"))
	if err != nil || first.Size() != ed25519.SeedSize {
		t.Fatal("expected a retained partial preparation", err)
	}
	if err := PrepareHistories(t.Context(), plan, bundle, profile, root); err == nil {
		t.Fatal("partial preparation admitted another initialization")
	}
	current, err := os.Lstat(filepath.Join(root, "reader-first.seed"))
	if err != nil || !os.SameFile(first, current) {
		t.Fatal("refusal replaced the first input", err)
	}
}

func TestActivationPreparationRefusesOverlapBeforeStateClaim(t *testing.T) {
	plan, bundle, profile := historyPreparationPlan(t, "reader")
	root := filepath.Join(filepath.Dir(plan.NetworkStateRoot), "activation")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	plan.ReaderPermission.RequestPath = filepath.Join(root, "request")
	if err := PrepareHistories(t.Context(), plan, bundle, profile, root); err == nil {
		t.Fatal("overlapping authorization inputs accepted")
	}
	entries, err := os.ReadDir(plan.NetworkStateRoot)
	if err != nil || len(entries) != 0 {
		t.Fatal("refused preparation changed State", err)
	}
}

func TestParticipantPartialPreparationCannotReplayOrInitializeLostHistory(t *testing.T) {
	plan, bundle, profile := historyPreparationPlan(t, "reader")
	ctx, cancel := context.WithCancel(t.Context())
	err := prepareHistories(ctx, plan, bundle, profile, "", cancel)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("interruption after State claim not retained", err)
	}
	root := filepath.Dir(plan.NetworkStateRoot)
	before := historyInventory(t, root)
	if len(before) <= 4 {
		t.Fatal("partial State claim disappeared")
	}
	if err := PrepareHistories(t.Context(), plan, bundle, profile); err == nil {
		t.Fatal("partial initialization adopted")
	}
	if !reflect.DeepEqual(before, historyInventory(t, root)) {
		t.Fatal("refusal changed partial history")
	}
}

func TestParticipantRetainedStateRefusesErasedAcceptedHistory(t *testing.T) {
	plan, bundle, profile := historyPreparationPlan(t, "reader")
	if err := PrepareHistories(t.Context(), plan, bundle, profile); err != nil {
		t.Fatal(err)
	}
	// Erase only signed State contents while retaining its original root inode. The
	// same constructor selected by Run must refuse rather than prepare again.
	original, err := os.Stat(plan.NetworkStateRoot)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(plan.NetworkStateRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(plan.NetworkStateRoot, entry.Name())); err != nil {
			t.Fatal(err)
		}
	}
	config, err := plan.Network()
	if err != nil {
		t.Fatal(err)
	}
	if owner, err := state.OpenRetained(config); err == nil {
		_ = owner.Close()
		t.Fatal("lost State history initialized")
	}
	current, err := os.Stat(plan.NetworkStateRoot)
	if err != nil || !os.SameFile(original, current) {
		t.Fatal("root inode changed", err)
	}
	entries, err = os.ReadDir(plan.NetworkStateRoot)
	if err != nil || len(entries) != 0 {
		t.Fatal("refusal recreated history", entries, err)
	}
}

func TestParticipantHistoryPreparationRefusesBeforeMutation(t *testing.T) {
	for _, test := range []string{"canceled", "role", "schema", "overlap", "clock-overlap", "foreign", "symlink", "access", "missing"} {
		t.Run(test, func(t *testing.T) {
			plan, bundle, profile := historyPreparationPlan(t, "reader")
			ctx := t.Context()
			switch test {
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "role":
				plan.Role = "publisher"
			case "schema":
				plan.Schema = "ardents-headless-runtime-v1"
			case "overlap":
				plan.LocalRoleStateRoot = filepath.Join(plan.NetworkStateRoot, "child")
			case "clock-overlap":
				plan.TimeConfidenceFile = filepath.Join(plan.ApplicationTokenRoot, "clock")
			case "foreign":
				if err := os.WriteFile(filepath.Join(plan.LocalRoleStateRoot, "foreign"), []byte("retain"), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				original := plan.LocalRoleStateRoot
				plan.LocalRoleStateRoot += "-link"
				if err := os.Symlink(original, plan.LocalRoleStateRoot); err != nil {
					t.Fatal(err)
				}
			case "access":
				if err := os.Chmod(plan.LocalRoleStateRoot, 0755); err != nil {
					t.Fatal(err)
				}
			case "missing":
				if err := os.Remove(plan.LocalRoleStateRoot); err != nil {
					t.Fatal(err)
				}
			}
			root := filepath.Dir(plan.NetworkStateRoot)
			before := historyInventory(t, root)
			if err := PrepareHistories(ctx, plan, bundle, profile); err == nil {
				t.Fatal("invalid initial preparation accepted")
			}
			if !reflect.DeepEqual(before, historyInventory(t, root)) {
				t.Fatal("refusal modified roots")
			}
		})
	}
}

func TestParticipantHistoryPreparationRetainsFailureAndSignedFloor(t *testing.T) {
	for _, changed := range []string{"epoch", "profile"} {
		t.Run(changed, func(t *testing.T) {
			plan, bundle, profile := historyPreparationPlan(t, "reader")
			originalBundle := bundle
			originalProfile := append([]byte(nil), profile...)
			if changed == "epoch" {
				bundle.Epoch = append([]byte(nil), bundle.Epoch...)
				bundle.Epoch[len(bundle.Epoch)-1] ^= 1
			} else {
				profile[len(profile)-1] ^= 1
			}
			if err := PrepareHistories(t.Context(), plan, bundle, profile); err == nil {
				t.Fatal("altered signature accepted")
			}
			for _, path := range []string{plan.LocalRoleStateRoot, plan.ApplicationTokenRoot, plan.EntryStateRoot} {
				entries, err := os.ReadDir(path)
				if err != nil || len(entries) != 0 {
					t.Fatal("unauthenticated preparation created later history", entries, err)
				}
			}
			if changed == "profile" {
				config, err := plan.Network()
				if err != nil {
					t.Fatal(err)
				}
				owner, err := state.OpenRetained(config)
				if err != nil {
					t.Fatal("failed profile erased accepted Epoch", err)
				}
				if current, err := owner.Current(); err != nil || current.Epoch != 1 {
					t.Fatal("Epoch floor lost", current, err)
				}
				if _, err := owner.CurrentRuntime(); err == nil {
					t.Fatal("invalid profile supplied runtime authority")
				}
				if err := owner.Close(); err != nil {
					t.Fatal(err)
				}
			}
			root := filepath.Dir(plan.NetworkStateRoot)
			before := historyInventory(t, root)
			if err := PrepareHistories(t.Context(), plan, originalBundle, originalProfile); err == nil {
				t.Fatal("failed preparation replayed")
			}
			if !reflect.DeepEqual(before, historyInventory(t, root)) {
				t.Fatal("retry changed retained failure prefix")
			}
		})
	}
}

func TestParticipantFundingRefusesErasedEntryWithoutReinitializing(t *testing.T) {
	plan, bundle, profile := historyPreparationPlan(t, "reader")
	if err := PrepareHistories(t.Context(), plan, bundle, profile); err != nil {
		t.Fatal(err)
	}
	config, err := plan.Network()
	if err != nil {
		t.Fatal(err)
	}
	network, err := state.OpenRetained(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := network.Close(); err != nil {
			t.Error(err)
		}
	}()
	entryRoot := filepath.Join(plan.EntryStateRoot, "entry")
	entries, err := os.ReadDir(entryRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err := os.Remove(filepath.Join(entryRoot, entry.Name())); err != nil {
			t.Fatal(err)
		}
	}
	authority := funding.Observe(network.CurrentRuntime, network.CurrentRuntimeWitness, funding.PresentationGuard(network.CurrentRuntime))
	parents, err := funding.OpenParents(funding.Plan{EntryRoot: entryRoot}, authority)
	if err == nil {
		_ = parents.Close()
		t.Fatal("lost Entry history accepted by participant funding")
	}
	entries, err = os.ReadDir(entryRoot)
	if err != nil || len(entries) != 0 {
		t.Fatal("participant funding recreated lost Entry history", entries, err)
	}
}

func TestDelegatedProfilePreparesFreshEndpointBeforeRegistration(t *testing.T) {
	plan, bundle, profile := historyPlanWithSigner(t, "", true)
	activation := filepath.Join(filepath.Dir(plan.NetworkStateRoot), "activation")
	if err := os.Mkdir(activation, 0700); err != nil {
		t.Fatal(err)
	}
	if err := PrepareHistories(t.Context(), plan, bundle, profile, activation); err != nil {
		t.Fatal(err)
	}
	read := func(role string) []byte {
		raw, err := os.ReadFile(filepath.Join(activation, role+"-registration.json"))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	scope, err := admission.RegisteredInputs(read("reader"), read("publisher"), [32]byte{52})
	if err != nil || scope.Network != [32]byte{1} || scope.Issuer != [32]byte{6} || scope.Duty != 1 {
		t.Fatal("unexpected new Endpoint enrollment", err)
	}
	if err := PrepareHistories(t.Context(), plan, bundle, profile, activation); err == nil {
		t.Fatal("adopted existing preparation")
	}
}
