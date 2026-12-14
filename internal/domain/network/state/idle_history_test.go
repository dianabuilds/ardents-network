package state_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
)

func TestRetainedEndpointRefreshAfter48Hours(t *testing.T) {
	for _, scenario := range []string{
		"expiry-first", "expiry-second", "expiry-both", "expiry-adjacent", "expiry-bare", "complete", "temporary-history", "retained-conflict", "missing-guarded-history",
		"current-profile", "missing-current-profile", "conflicting-profiles",
		"deny-history", "deny-tip", "deny-publication", "profile-conflict", "close", "generation", "pending", "conflict", "clock",
	} {
		t.Run(scenario, func(t *testing.T) { exerciseIdleEpochRefresh(t, scenario) })
	}
}

func exerciseIdleEpochRefresh(t *testing.T, scenario string) {
	network, authority := closedIntakeKeys()
	start := time.Date(2027, 4, 15, 3, 17, 0, 0, time.UTC)
	now := start.Add(48 * time.Hour)
	crossing := strings.HasPrefix(scenario, "expiry-")
	if crossing {
		now = start.Add(24 * time.Hour)
	}
	member := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{19}, 32))
	// The two Sources keep the same materialized member through the history.
	makeEpoch := func(n uint64, previous [32]byte, from, until time.Time) closedIntakeEpoch {
		family := "intake-family"
		if scenario == "missing-guarded-history" && n == 2 {
			family = "predecessor-family"
		}
		record := buildTestRecordWithCarrier(t, network, sha256.Sum256(member.Public().(ed25519.PublicKey)), member, family, "127.0.0.1:4700", "ardents-carrier-tcp-tls-v2", 4, 2, from, until)
		inputs := [][]byte{record.bytes}
		built := buildTestEpoch(t, testEpochSpec{networkID: network, number: n, previous: previous, validFrom: from, validUntil: until, inputs: inputs, accepted: []fixtureRecord{record}, assignmentSeed: sha256.Sum256([]byte("closed intake seed")), domains: []string{"rendezvous"}, authorities: []ed25519.PrivateKey{authority}, profile: "ardents-route-v3", version: 3})
		return closedIntakeEpoch{testEpoch: built, inputs: inputs}
	}
	first := makeEpoch(1, [32]byte{}, start.Truncate(time.Hour), start.Add(24*time.Hour))
	middle := makeEpoch(2, first.Digest, start.Add(24*time.Hour-time.Minute), now)
	last := makeEpoch(3, middle.Digest, now.Truncate(time.Hour), now.Add(24*time.Hour))
	height := uint64(3)
	if scenario == "expiry-adjacent" || scenario == "expiry-bare" {
		height = 2
		last = makeEpoch(2, first.Digest, now.Truncate(time.Hour), now.Add(24*time.Hour))
	}
	configAt := func(root string, clock time.Time) state.Config {
		cfg := closedIntakeConfig(root, network, authority, clock)
		cfg.LocalRoleStateRoot = root + "-roles"
		cfg.Now = time.Time{}
		cfg.Clock = advancingVerificationClock(clock)
		cfg.ObserveClock = cfg.Clock
		return cfg
	}
	accept := func(root string, at time.Time, e closedIntakeEpoch) {
		s, err := state.Open(configAt(root, at))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.AcceptEpoch(t.Context(), e.Raw, e.inputs, e.Materials); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	idle := t.TempDir()
	accept(idle, start, first)
	if scenario == "retained-conflict" {
		alternative := makeEpoch(2, first.Digest, start.Add(24*time.Hour-time.Minute), now.Add(time.Minute))
		accept(idle, start, alternative)
	}
	hasProfile := crossing && scenario != "expiry-bare" || scenario == "profile-conflict" || scenario == "deny-publication" || scenario == "current-profile" || scenario == "missing-current-profile" || scenario == "conflicting-profiles"
	var checkReplacement func(*state.State, []byte)
	installProfile := func(root string, at time.Time, raw []byte) {
		s, err := state.Open(configAt(root, at))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if _, err := s.AcceptClosedProfile(raw); err != nil {
			t.Fatal(err)
		}
		if root == idle && scenario == "current-profile" {
			view, err := s.CurrentRuntimeContext(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			original, err := view.RetainDuty(view.IssuerNodeID(), view.ObservedAt())
			if err != nil {
				t.Fatal(err)
			}
			checkReplacement = func(successor *state.State, profile []byte) {
				view, err := successor.CurrentRuntimeContext(t.Context())
				if err != nil || view.Profile().Digest != sha256.Sum256(profile) {
					t.Fatal("current signed profile unavailable", err)
				}
				if view.IssuerNodeID() != original.NodeID || view.MatchDuty(original, view.ObservedAt()) == nil {
					t.Fatal("replacement Epoch must retire the same member's original duty")
				}
			}
		}
	}
	signProfile := func(e closedIntakeEpoch, n uint64, at time.Time) []byte {
		return state.SignIdleIssuerProfileForTest(t, authority, network, e.Digest, sha256.Sum256(member.Public().(ed25519.PublicKey)), sha256.Sum256(e.inputs[0]), n, at)
	}
	var latestProfile []byte
	if hasProfile {
		installProfile(idle, start, signProfile(first, 1, start))
		latestProfile = signProfile(last, height, now)
	}
	config := configAt(idle, now)
	if crossing {
		config = configAt(idle, now.Add(-10*time.Second))
	}
	if scenario == "current-profile" {
		config.PermitWork = func() error { return nil }
	}
	clientRoot := makeTestAuthority(t, 0x51, "shared-client-root")
	client := makeTestLeaf(t, clientRoot, 0x52, "endpoint.test", false)
	addresses := availableAddresses(t, 2)
	var missing []string
	for i, name := range []string{"first-source.test", "second-source.test"} {
		root := t.TempDir()
		accept(root, start, first)
		if height == 3 {
			at := start.Add(24 * time.Hour)
			if crossing {
				at = at.Add(-30 * time.Second)
			}
			accept(root, at, middle)
		}
		accept(root, now, last)
		if hasProfile && scenario != "missing-current-profile" {
			profile := latestProfile
			if scenario == "conflicting-profiles" && i == 1 {
				profile = signProfile(last, height, now)
			}
			installProfile(root, now, profile)
		}
		serverRoot := makeTestAuthority(t, byte(0x53+i*2), name)
		server := makeTestLeaf(t, serverRoot, byte(0x54+i*2), name, true)
		cfg := configAt(root, now)
		cfg.Source.ServeAddress = addresses[i]
		cfg.Source.ServeCertificate = server.certificate
		cfg.Source.ServeClientRootPEM = clientRoot.rootPEM
		cfg.Source.ServeClientKeyDigests = [][32]byte{client.pin}
		s, err := state.Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := s.Close(); err != nil {
				t.Error(err)
			}
		})
		if scenario == "temporary-history" {
			path := filepath.Join(root, "generations", fmt.Sprintf("%x", middle.Digest))
			if err := os.Rename(path, path+"-unavailable"); err != nil {
				t.Fatal(err)
			}
			missing = append(missing, path)
		}
		config.Source.Sources[i] = source.Source{Address: addresses[i], ServerName: name, Identity: sha256.Sum256([]byte(name)), Family: name + "-family", EndpointHandle: name + "-handle", RootPEM: serverRoot.rootPEM, LeafKeyDigest: server.pin}
	}
	config.Source.ClientCertificate = client.certificate
	config.Source.OrderSeed = sha256.Sum256([]byte("source-order"))
	s, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if crossing {
		state.CheckExpiryForTest(t, s, scenario, now, height)
		return
	}
	if _, err := s.AcceptEpoch(t.Context(), middle.Raw, middle.inputs, middle.Materials); err == nil {
		t.Fatal("expired intermediate became live")
	}
	switch scenario {
	case "deny-history", "deny-tip", "deny-publication", "profile-conflict", "close", "generation", "pending", "conflict", "clock":
		state.CheckHistoryPermitForTest(t, s, scenario, middle.Digest, last.Digest)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := state.Open(config)
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		snapshot, err := reopened.Current()
		if err != nil || snapshot.Epoch != 1 || snapshot.Digest != first.Digest {
			t.Fatalf("lost retained Epoch on reopen: %d, %v", snapshot.Epoch, err)
		}
		return
	}
	var current state.Snapshot
	if scenario == "temporary-history" {
		// Keep the original waiting invocation while both actual TLS Sources
		// regain the digest named by the authenticated tip.
		type outcome struct {
			snapshot state.Snapshot
			err      error
		}
		done := make(chan outcome, 1)
		go func() {
			view, err := s.RefreshAtStartup(t.Context())
			done <- outcome{view, err}
		}()
		witness := time.NewTicker(10 * time.Millisecond)
		defer witness.Stop()
		deadline := time.After(90 * time.Second)
		for {
			snapshot, err := s.Current()
			if err != nil {
				t.Fatal(err)
			}
			if !snapshot.NextAutomatic.IsZero() {
				if snapshot.Epoch != 1 || snapshot.Conflicting || snapshot.SourceOutcomes[2] != "not-found" || snapshot.SourceOutcomes[3] != "not-found" {
					t.Fatalf("history wait lost its durable observations: %+v", snapshot.SourceOutcomes)
				}
				break
			}
			select {
			case early := <-done:
				t.Fatalf("startup exited before history returned: %v", early.err)
			case <-deadline:
				t.Fatal("missing durable retry")
			case <-witness.C:
			}
		}
		for _, path := range missing {
			if err := os.Rename(path+"-unavailable", path); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case result := <-done:
			current, err = result.snapshot, result.err
		case <-deadline:
			t.Fatal("original startup did not recover")
		}
	} else if scenario == "retained-conflict" {
		current, err = s.RefreshAtStartup(t.Context())
	} else {
		current, err = s.Refresh(t.Context())
	}
	if scenario != "complete" && scenario != "current-profile" && scenario != "temporary-history" {
		if err == nil {
			t.Fatal("advanced without an unambiguous history")
		}
		snapshot, readErr := s.Current()
		if readErr != nil || snapshot.Epoch != 1 || snapshot.Digest != first.Digest || snapshot.Conflicting != (scenario == "retained-conflict") {
			t.Fatal("lost retained pin or conflict", snapshot.Epoch, snapshot.Conflicting, readErr, err)
		}
		return
	}
	if err != nil || current.Epoch != 3 || current.Digest != last.Digest {
		t.Fatalf("48-hour refresh: epoch %d error %v", current.Epoch, err)
	}
	if scenario == "current-profile" {
		checkReplacement(s, latestProfile)
	} else if _, err := s.CurrentRuntime(); err == nil {
		t.Fatal("history granted runtime without the current signed profile")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	current, err = reopened.Current()
	if err != nil || current.Epoch != 3 || current.Digest != last.Digest {
		t.Fatal("lost verified chain on reopen", err)
	}
	if scenario == "current-profile" {
		view, err := reopened.CurrentRuntime()
		if err != nil || view.Profile().Digest != sha256.Sum256(latestProfile) {
			t.Fatal("lost current profile on reopen", err)
		}
	}
}
