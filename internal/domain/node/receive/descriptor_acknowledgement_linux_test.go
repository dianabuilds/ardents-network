//go:build linux

package receive_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/reachability"
	descriptorstore "github.com/dianabuilds/ardents-network/internal/domain/reachability/store"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	"github.com/dianabuilds/ardents-network/tests/descriptorfixture"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
)

// descriptorACKGate pauses the genuine receiving resolution handler at one
// observed boundary. It blocks admission or authority observation; it never
// supplies an ACK, a Store result or successful Network behavior.
type descriptorACKGate struct {
	point string

	paused  atomic.Bool
	entered chan struct{}
	resume  chan struct{}
	open    sync.Once
}

func newDescriptorACKGate(point string) *descriptorACKGate {
	return &descriptorACKGate{point: point, entered: make(chan struct{}), resume: make(chan struct{})}
}

func (g *descriptorACKGate) pause(point string) {
	if point != g.point {
		return
	}
	if g.paused.CompareAndSwap(false, true) {
		close(g.entered)
	}
	<-g.resume
}

func (g *descriptorACKGate) release() { g.open.Do(func() { close(g.resume) }) }

// descriptorACKSource is one genuine Descriptor Publish source: signed State,
// offline-issued Stock, the five receiving roles with real spend and Hosting
// owners, a separately owned Store, and the original Source scope and handle.
type descriptorACKSource struct {
	facts     admission.AuthorityFacts
	store     *descriptorstore.Store
	storeRoot string
	// budget owns the resolution Receiver's work reservation. The reservation
	// belongs to that accepting Receiver until its connection physically joins.
	budget        *hosting.Budget
	holderBudget  *hosting.Budget
	receiving     context.Context
	stopReceiving context.CancelFunc
	operation     context.Context
	stopOperation context.CancelFunc
	servers       []*receiver.Receiver
	scope         *prefix.SourceScope
	gate          *descriptorACKGate
	spends        atomic.Int32
	deadline      time.Time
}

// openDescriptorACKSource publishes the original cold Source and retains it
// through a SourceScope, exactly as a qualified Publication operation does.
func openDescriptorACKSource(t *testing.T, carrier transport.CarrierProfile, pause string) *descriptorACKSource {
	t.Helper()
	fixture, authority, _, reservations, certificates := openRouteReceivingFixture(t, carrier, 1, false, false,
		func(spec *networkfixture.ClosedSpec, reservations map[[32]byte]func(), certificates map[[32]byte]tls.Certificate) {
			processfixture.AddDescriptorFixtureNodes(t, spec, reservations, certificates, string(carrier), carrier == transport.ClosedCarrierTCP)
		})
	current := fixture.State.CurrentRuntime
	facts, now, err := authority.ObserveFacts()
	if err != nil {
		t.Fatal(err)
	}
	holder := descriptorRouteStock(t, fixture, authority, facts, now)
	s := &descriptorACKSource{facts: facts, gate: newDescriptorACKGate(pause)}
	s.receiving, s.stopReceiving = context.WithCancel(t.Context())
	t.Cleanup(s.stopReceiving)
	s.operation, s.stopOperation = context.WithCancel(t.Context())
	t.Cleanup(s.stopOperation)
	t.Cleanup(func() { s.gate.release() })
	storeRoot := t.TempDir()
	s.storeRoot = storeRoot
	s.store, err = descriptorstore.Open(descriptorstore.Config{Root: storeRoot, Network: facts.NetworkID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.store.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, id := range [][32]byte{{12}, {13}, {14}, {15}, {17}} {
		view, err := current()
		if err != nil {
			t.Fatal(err)
		}
		member, err := view.Member(id, view.ObservedAt())
		if err != nil {
			t.Fatal(err)
		}
		duty, err := view.RetainDuty(id, view.ObservedAt())
		if err != nil {
			t.Fatal(err)
		}
		binding := receiving.Receiver{NetworkID: facts.NetworkID, StateGeneration: facts.StateGeneration, StateDigest: facts.StateDigest, ProfileDigest: facts.Digest, NodeID: id, DutyGeneration: 9}
		owner, err := receiving.Open(t.TempDir(), binding, func() (receiving.Observation, error) { return authority.Receiver(binding, member.NotAfter()) })
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := owner.Close(); err != nil {
				t.Error(err)
			}
		})
		budget := openReceivingFixtureBudget(t)
		config := receiver.ReceiverConfig{Authority: role.Authority{Current: current, Duty: duty, Profile: view.Profile().ProfileBinding}, Certificate: certificates[id]}
		if id == [32]byte{17} {
			config.DescriptorStore = s.store
			s.budget = budget
			if pause == "after-commit" {
				config.Authority.Current = func() (network.RuntimeView, error) {
					// Observe only the actual committed record. This callback
					// blocks authority observation; it supplies no ACK.
					entries, err := os.ReadDir(filepath.Join(storeRoot, "records"))
					if err != nil {
						return network.RuntimeView{}, err
					}
					if len(entries) == 1 && len(entries[0].Name()) == 64 {
						s.gate.pause("after-commit")
					}
					return current()
				}
			}
		}
		config.Admit = func(ctx context.Context, channel receiver.Channel, raw []byte) (receiving.Grant, error) {
			class, err := role.AdmissionClass(channel.Hello.Purpose)
			if err != nil {
				return receiving.Grant{}, err
			}
			grant, err := owner.Accept(ctx, class, raw, channel.Hello.Deadline, func() (func() error, error) {
				release, err := reserveReceivingFixtureWork(ctx, budget, channel.Hello.Deadline)
				if err != nil {
					return nil, err
				}
				return channel.HoldReservation(release)
			})
			if err == nil && class == admission.ControlClass {
				s.spends.Add(1)
				s.gate.pause("after-spend")
			}
			return grant, err
		}
		reservations[id]()
		serverContext := t.Context()
		if id == [32]byte{17} {
			serverContext = s.receiving
		}
		server, err := receiver.Listen(serverContext, config)
		if err != nil {
			t.Fatal(err)
		}
		s.servers = append(s.servers, server)
		t.Cleanup(func() {
			if err := server.Close(); err != nil {
				if !descriptorRetirementOnly(err, false, false) {
					t.Error("receiving join", err)
				}
			}
		})
	}

	root := t.TempDir()
	s.deadline = time.Now().Add(30 * time.Second).UTC().Truncate(time.Second)
	plan := funding.Plan{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"), HostingRoot: processfixture.ProcessBudget(t), Domain: 1, Deadline: s.deadline, Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
	selected, err := selection.Open(t.Context(), selection.Config{EntryRoot: plan.EntryRoot, InteriorRoot: plan.InteriorRoot, Domain: plan.Domain, Current: authority.Current})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := selected.Close(); err != nil {
			t.Error(err)
		}
	})
	s.holderBudget, err = plan.OpenBudget()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.holderBudget.Close(); err != nil {
			t.Error(err)
		}
	})
	caller, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	config, err := funding.PreparePrefix(caller, plan, selected, s.holderBudget, funding.Observe(authority.Current, authority.Witness, authority.Presentation), holder)
	if err != nil {
		t.Fatal(err)
	}
	physical, err := prefix.Open(caller, config)
	if err != nil {
		t.Fatal(errors.Join(err, config.Release()))
	}
	s.scope, err = prefix.NewSourceScope(caller, physical, nil)
	if err != nil {
		t.Fatal(errors.Join(err, physical.Close()))
	}
	t.Cleanup(func() { _ = s.scope.Close() })
	return s
}

// descriptorACKProof signs an independent private Descriptor for the signed
// Introduction duty. Equal inputs at one revision produce the same Publication;
// another recipient key is different signed content at that same revision.
func descriptorACKProof(t *testing.T, facts admission.AuthorityFacts, profile [32]byte, recipient byte, at time.Time) ([]byte, [32]byte) {
	t.Helper()
	end := at.Add(60 * time.Second)
	if facts.NotAfter.Before(end) {
		end = facts.NotAfter
	}
	return descriptorfixture.Signed(descriptorfixture.Input{AuthorityMarker: 0x71, InstanceMarker: 0x72, Network: facts.NetworkID, Profile: profile,
		Introduction: [32]byte{18}, Slot: [32]byte{0x73}, RecipientKey: [32]byte{recipient}, ValidFrom: at, PublicationEnd: end, RecipientEnd: end, Capabilities: 3})
}

// publish performs one actual Descriptor Publish through a fresh original
// Source handle. A refused acquisition is returned, never masked by teardown.
func (s *descriptorACKSource) publish(raw []byte) error {
	handle, err := s.scope.Acquire(s.operation)
	if err != nil {
		return err
	}
	defer handle.Close()
	end := time.Now().Add(admission.ControlClass.Lifetime()).UTC().Truncate(time.Second)
	if s.deadline.Before(end) {
		end = s.deadline
	}
	return handle.PublishDescriptor(s.operation, end, raw, nil)
}

func (s *descriptorACKSource) publishAsync(raw []byte) <-chan error {
	done := make(chan error, 1)
	go func() { done <- s.publish(raw) }()
	return done
}

// held observes the resolution Receiver's own reservation without releasing it.
func (s *descriptorACKSource) held(t *testing.T) uint64 {
	t.Helper()
	observation, err := s.budget.Observe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return observation.ReservedBytes
}

// awaitReturned joins the accepting Receiver: its reservation returns only
// after that connection physically joins, which can follow the client result.
func (s *descriptorACKSource) awaitReturned(t *testing.T) {
	t.Helper()
	for start := time.Now(); s.held(t) != 0; time.Sleep(5 * time.Millisecond) {
		if time.Since(start) > 5*time.Second {
			t.Fatal("accepting Receiver retained its Hosting reservation after join")
		}
	}
}

// stored reads the record independently of the live Store owner. A v3 record
// is a two-byte envelope header followed by the exact signed Descriptor; a
// nil expectation requires that no record exists.
func (s *descriptorACKSource) stored(t *testing.T, target [32]byte, signed []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.storeRoot, "records", hex.EncodeToString(target[:])))
	if signed == nil {
		if !errors.Is(err, os.ErrNotExist) {
			t.Error("refused Descriptor left a stored record", len(raw), err)
		}
		return
	}
	if err != nil || !bytes.HasSuffix(raw, signed) || len(raw) != len(signed)+2 {
		t.Errorf("stored record is not the exact signed Descriptor: %d bytes, want 2+%d (%v)", len(raw), len(signed), err)
	}
}

// requireLookup verifies the retained floor through the live Store and again
// through an independent retained opening after the physical Close.
func (s *descriptorACKSource) requireLookup(t *testing.T, target [32]byte, want []byte, outcome reachability.Outcome) {
	t.Helper()
	got, live, err := s.store.Lookup(target, s.facts.Digest, time.Now())
	if err != nil || live != outcome || !bytes.Equal(got, want) {
		t.Fatalf("live Store differs: outcome=%s err=%v bytes=%d/%d", live, err, len(got), len(want))
	}
	if err := s.store.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := descriptorstore.OpenRetained(descriptorstore.Config{Root: s.storeRoot, Network: s.facts.NetworkID})
	if err != nil {
		t.Fatal(err)
	}
	got, retained, lookupErr := restored.Lookup(target, s.facts.Digest, time.Now())
	closeErr := restored.Close()
	if lookupErr != nil || closeErr != nil || retained != outcome || !bytes.Equal(got, want) {
		t.Fatalf("retained Store differs: outcome=%s lookup=%v close=%v bytes=%d/%d", retained, lookupErr, closeErr, len(got), len(want))
	}
}

// close joins the original Source before its receiving roles and both Hosting
// owners. A cancelled reception may retain that cancellation in its results;
// every other leaf is a failure of this scenario's own cleanup.
func (s *descriptorACKSource) close(t *testing.T) {
	t.Helper()
	s.gate.release()
	joined := s.scope.Close()
	if repeated := s.scope.Close(); joined == nil && repeated != nil || repeated != nil && !errors.Is(repeated, joined) {
		t.Error("Source scope changed its retained retirement result", joined, repeated)
	}
	if joined != nil && !descriptorRetirementOnly(joined, false, false) {
		t.Error("holder join", joined)
	}
	if observation, err := s.holderBudget.Observe(t.Context()); err != nil || observation.ReservedBytes != 0 {
		t.Error("Source scope retained its Hosting reservation after join", observation.ReservedBytes, err)
	}
	for _, server := range s.servers {
		terminal := server.Close()
		if repeated := server.Close(); terminal == nil && repeated != nil || terminal != nil && !errors.Is(repeated, terminal) {
			t.Error("receiver changed retained retirement result", terminal, repeated)
		}
		if terminal != nil && !descriptorRetirementOnly(terminal, false, false) {
			t.Error("receiving join", terminal)
		}
	}
	s.awaitReturned(t)
}

func descriptorACKMark(err error) bool {
	var acknowledged *prefix.DescriptorAcknowledgedFailure
	return errors.As(err, &acknowledged)
}

// A matching successful Store RESULT succeeds only after the joined exchange;
// the exact signed bytes survive the live Store, physical Close and a fresh
// retained opening, and the accepting Receiver returns its own reservation.
func TestRouteDescriptorSourceACKAcceptedBothCarriers(t *testing.T) {
	for _, carrier := range receivingFixtureCarriers {
		t.Run(string(carrier), func(t *testing.T) {
			s := openDescriptorACKSource(t, carrier, "after-commit")
			raw, target := descriptorACKProof(t, s.facts, s.facts.Digest, 0x74, time.Now().UTC().Truncate(time.Second))
			done := s.publishAsync(raw)
			select {
			case <-s.gate.entered:
			case err := <-done:
				t.Fatal("actual Store commit boundary not reached", err)
			}
			// The committed record precedes the RESULT; the holder has no ACK yet.
			s.stored(t, target, raw)
			if held := s.held(t); held == 0 || s.spends.Load() != 1 {
				t.Fatal("resolution Receiver held no reservation or spent no Control", held, s.spends.Load())
			}
			s.gate.release()
			if err := <-done; err != nil {
				t.Fatal("acknowledged Descriptor Publish", err)
			}
			s.requireLookup(t, target, raw, reachability.Accepted)
			s.close(t)
		})
	}
}

// No typed acknowledgement exists before a matching successful RESULT is
// decoded: a refused exchange, a commit whose RESULT never arrived and genuine
// matching negative RESULTs all return without that mark.
func TestRouteDescriptorSourceACKRequiresDecodedSuccessBothCarriers(t *testing.T) {
	for _, scenario := range []string{"refused-before-decode", "commit-without-result", "negative-result", "negative-after-accepted"} {
		t.Run(scenario, func(t *testing.T) {
			pause := map[string]string{"refused-before-decode": "after-spend", "commit-without-result": "after-commit"}[scenario]
			for _, carrier := range receivingFixtureCarriers {
				t.Run(string(carrier), func(t *testing.T) {
					s := openDescriptorACKSource(t, carrier, pause)
					at := time.Now().UTC().Truncate(time.Second)
					raw, target := descriptorACKProof(t, s.facts, s.facts.Digest, 0x74, at)
					// looked is what a fresh Lookup must retain; onDisk is the
					// exact signed record that must remain, nil for none.
					var looked, onDisk []byte
					outcome, refused, spent := reachability.Stale, uint8(1), int32(1)
					switch scenario {
					case "commit-without-result":
						looked, onDisk, outcome = raw, raw, reachability.Accepted
					case "negative-result":
						// A genuine proof signed for another profile fails verification.
						raw, target = descriptorACKProof(t, s.facts, [32]byte{9}, 0x74, at)
					case "negative-after-accepted":
						if err := s.publish(raw); err != nil {
							t.Fatal("first Descriptor Publish", err)
						}
						// The same Publication and revision with different signed
						// content is a real conflict; the first record stays on disk.
						onDisk, outcome, refused, spent = raw, reachability.Conflicting, 3, 2
						raw, target = descriptorACKProof(t, s.facts, s.facts.Digest, 0x75, at)
					}
					done := s.publishAsync(raw)
					if pause != "" {
						select {
						case <-s.gate.entered:
						case err := <-done:
							t.Fatal("actual Descriptor boundary not reached", pause, err)
						}
						held := s.held(t)
						s.stopReceiving()
						if still := s.held(t); still != held {
							t.Error("retirement returned Hosting before the original observer joined", still, held)
						}
						s.gate.release()
					}
					err := <-done
					var mark prefix.DescriptorRefusal
					switch {
					case pause != "" && err == nil:
						t.Error("refused exchange returned success")
					case pause != "" && descriptorACKMark(err):
						t.Error("undecoded RESULT was marked as acknowledged", err)
					case pause == "" && (!errors.As(err, &mark) || mark.Status != refused || descriptorACKMark(err)):
						t.Error("negative RESULT was not an unacknowledged typed refusal", err)
					}
					if s.spends.Load() != spent {
						t.Error("Control spend differs", s.spends.Load(), spent)
					}
					s.requireLookup(t, target, looked, outcome)
					s.stored(t, target, onDisk)
					s.close(t)
				})
			}
		})
	}
}
