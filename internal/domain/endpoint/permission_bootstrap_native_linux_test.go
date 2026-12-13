//go:build linux && admission_authorization_native

package endpoint

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"

	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/authorization"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuance"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"

	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/session"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"github.com/dianabuilds/ardents-network/internal/domain/route/bootstrap"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	epochfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	"github.com/dianabuilds/ardents-network/tests/networkfixture"
)

func permissionTestKey(t *testing.T) ([32]byte, ed25519.PrivateKey) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(key) })
	return [32]byte(pub), key
}

func writePermissionTestFile(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPermissionSignerThroughBootstrap(t *testing.T) {
	build := processfixture.CommandBuild{Repository: "../../..", Name: "ardents-next"}
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		for _, mode := range []string{"exact-replay", "underfunded", "automatic", "lease", "lease-capacity"} {
			t.Run(string(carrier)+"/"+mode, func(t *testing.T) {
				root := t.TempDir()
				spec, issuerPlan, _ := networkfixture.PrepareNetworkGenesis(t, root)
				reservations := make(map[[32]byte]func())
				certificates := make(map[[32]byte]tls.Certificate)
				processfixture.AddRouteFixtureNodes(t, &spec, reservations, certificates, "127.0.0.1", string(carrier), carrier == transport.ClosedCarrierTCP, 1, false, true)
				if mode == "lease" || mode == "lease-capacity" {
					for i := byte(16); i < 20; i++ {
						processfixture.AddReceivingFixtureNode(t, &spec, reservations, certificates, string(carrier), i, 3, 1+(i-16)/2)
					}
					processfixture.AddReceivingFixtureNode(t, &spec, reservations, certificates, string(carrier), 20, 2, 4)
				}
				authorizer := spec.Nodes[0]
				authorizer.NodeID = [32]byte{54}
				authorizer.RoleDomain = 2
				authorizer.Subrole = 7
				_, authorizer.PrivateKey = permissionTestKey(t)
				certificates[authorizer.NodeID] = processfixture.RoleCertificate(t, authorizer.PrivateKey)
				authorizer.Endpoint, reservations[authorizer.NodeID] = processfixture.ReserveCarrierAddress(t, "127.0.0.1", string(carrier))
				spec.Nodes = append(spec.Nodes, authorizer)
				offline, offlineKey := permissionTestKey(t)
				signer, signerKey := permissionTestKey(t)
				schedule, _ := permissionTestKey(t)
				scope := admission.PermissionSignerScope{Network: spec.NetworkID, Issuer: spec.Nodes[0].NodeID, Duty: spec.Nodes[0].Generation, Signer: signer}
				cert, err := admission.DelegatePermissionSigner(scope, offlineKey)
				if err != nil {
					t.Fatal(err)
				}
				spec.Delegated = &epochfixture.DelegatedAdmission{PermissionSigner: signer, ScheduleSigner: schedule, Certificate: cert}
				spec.IssuanceAuthority = offline
				spec.NotBefore = time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
				spec.NotAfter = spec.NotBefore.Add(30 * time.Minute)
				if mode == "automatic" {
					// Start in the second signed cohort after idle catch-up. Its
					// keys must retain their own issuing interval on every role.
					spec.NotBefore = spec.NotBefore.Add(-30 * time.Minute)
				}
				issuerPlan.KeyRoot = filepath.Join(root, "short-keys")
				issuerPlan.KeyBinding.Start, issuerPlan.KeyBinding.End, issuerPlan.KeyBinding.ShortCohorts = spec.NotBefore, spec.NotAfter, true
				if err := issuance.Initialize(t.Context(), issuerPlan.KeyRoot, issuerPlan.KeyBinding); err != nil {
					t.Fatal(err)
				}
				keys, err := issuance.Open(t.Context(), issuerPlan.KeyRoot, issuerPlan.KeyBinding)
				if err != nil {
					t.Fatal(err)
				}
				inventory, err := keys.Inventory()
				if err = errors.Join(err, keys.Close()); err != nil {
					t.Fatal(err)
				}
				spec.Keys = nil
				for _, k := range inventory.Keys {
					spec.Keys = append(spec.Keys, epochfixture.ClosedTokenKey{WindowStart: time.Unix(int64(k.Window), 0).UTC(), Class: k.Class, SPKI: k.SPKI})
				}
				for i := range spec.Nodes {
					spec.Nodes[i].ValidFrom = spec.NotBefore
					spec.Nodes[i].ValidUntil = spec.NotAfter
				}
				var history []epochfixture.ObservedEpoch
				if mode == "automatic" {
					history = epochfixture.IdleAdmissionHistory(t, &spec)
				}
				signed, err := epochfixture.BuildClosed(spec)
				if err != nil {
					t.Fatal(err)
				}
				clock, stopClock := networkfixture.StartObservedClock(t)
				defer stopClock()
				stateKey := [32]byte(spec.Authority.Public().(ed25519.PublicKey))
				openDeclaration := func() state.AuthorityDeclaration {
					if len(history) == 0 {
						return networkfixture.SeedNetworkState(t, spec.NetworkID, stateKey, signed, clock)
					}
					d := state.AuthorityDeclaration{Root: filepath.Join(t.TempDir(), "network"), NetworkID: spec.NetworkID, Authorities: [][32]byte{stateKey}, Threshold: 1, ProfileAuthority: stateKey, ClockObservationFile: clock}
					cfg, err := d.Config()
					if err != nil {
						t.Fatal(err)
					}
					networkfixture.SeedObservedHistory(t, cfg, append(history, epochfixture.ObservedEpoch{Epoch: signed.Epoch, Profile: signed.Profile, At: spec.NotBefore.Add(time.Second)}))
					return d
				}
				decl := openDeclaration()
				cfg, err := decl.Config()
				if err != nil {
					t.Fatal(err)
				}
				if mode == "automatic" {
					cfg.Root = filepath.Join(t.TempDir(), "endpoint-history")
					cfg.LocalRoleStateRoot = cfg.Root + "-roles"
					networkfixture.SeedObservedHistory(t, cfg, history[:1])
					configureIdleSources(t, &cfg, append(history, epochfixture.ObservedEpoch{Epoch: signed.Epoch, Profile: signed.Profile, At: spec.NotBefore.Add(time.Second)}))
				}
				owner, err := state.OpenRetained(cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer owner.Close()
				if mode == "automatic" {
					if _, err := owner.CurrentRuntime(); err == nil {
						t.Fatal("used expired profile before refreshing")
					}
					now, err := owner.Refresh(t.Context())
					if err != nil || now.Epoch != spec.Number || now.Digest != signed.Epoch.Digest {
						t.Fatal("48-hour Source catchup", now.Epoch, err)
					}
				}
				// Persist the same enrollment and private seed layout used by the real
				// provisioning commands. Only endpoints retain unopened private inputs.
				signerRoot := t.TempDir()
				request, err := scope.Encode()
				if err != nil {
					t.Fatal(err)
				}
				writePermissionTestFile(t, filepath.Join(signerRoot, "delegation-request.bin"), request)
				writePermissionTestFile(t, filepath.Join(signerRoot, "permission-signer.seed"), signerKey.Seed())
				enrollment := filepath.Join(signerRoot, "enrollments")
				if err := os.Mkdir(enrollment, 0700); err != nil {
					t.Fatal(err)
				}
				inputs := t.TempDir()
				if err := os.Chmod(inputs, 0700); err != nil {
					t.Fatal(err)
				}
				dir, err := os.Open(inputs)
				if err != nil {
					t.Fatal(err)
				}
				err = prepareActivationInputs(t.Context(), dir, []string{"reader", "publisher"}, scope)
				if err = errors.Join(err, dir.Close()); err != nil {
					t.Fatal(err)
				}
				var regs [2][]byte
				for i, name := range []string{"reader", "publisher"} {
					raw, err := os.ReadFile(filepath.Join(inputs, name+"-registration.json"))
					if err != nil {
						t.Fatal(err)
					}
					regs[i] = raw
					writePermissionTestFile(t, filepath.Join(enrollment, name+"-registration.json"), raw)
				}
				seed, err := os.ReadFile(filepath.Join(inputs, "reader-first.seed"))
				if err != nil {
					t.Fatal(err)
				}
				oldKey := ed25519.NewKeyFromSeed(seed)
				clear(seed)
				defer clear(oldKey)
				old := [32]byte(oldKey[32:])
				snap, guard, err := authorization.InitialHistory(scope, regs[0], regs[1])
				if err != nil {
					t.Fatal(err)
				}
				for name, raw := range map[string][]byte{"snapshot-0": snap, "current": guard, "lock": []byte("lock")} {
					writePermissionTestFile(t, filepath.Join(enrollment, name), raw)
				}
				view, err := owner.CurrentRuntime()
				if err != nil {
					t.Fatal(err)
				}
				issuerPlan.AdmissionBinding = quota.LedgerBinding{Network: scope.Network, Issuer: scope.Issuer, Authority: offline, Profile: view.ProfileBinding().Digest, Duty: scope.Duty, Start: spec.NotBefore, End: spec.NotAfter, Keys: inventory.Keys, PermissionSigner: scope.Signer}
				copy(issuerPlan.AdmissionBinding.SignerCertificate[:], cert)
				if err := quota.Initialize(issuerPlan.AdmissionRoot, issuerPlan.AdmissionBinding); err != nil {
					t.Fatal(err)
				}
				if opened := issuer.Initialize(t.Context(), issuerPlan); opened.Outcome != "initialized-results" {
					t.Fatal(opened)
				}
				var meters []leaseMeter
				for _, node := range spec.Nodes {
					n := node.NodeID
					serverRoot := t.TempDir()
					if err := os.Mkdir(filepath.Join(serverRoot, "spends"), 0700); err != nil {
						t.Fatal(err)
					}
					certificate := certificates[n]
					crtPath, keyPath := filepath.Join(serverRoot, "role.crt"), filepath.Join(serverRoot, "role.key")
					rawKey, err := x509.MarshalPKCS8PrivateKey(node.PrivateKey)
					if err != nil {
						t.Fatal(err)
					}
					writePermissionTestFile(t, crtPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}))
					writePermissionTestFile(t, keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: rawKey}))
					clear(rawKey)
					capacity := uint64(100)
					if mode == "lease" || mode == "lease-capacity" {
						// Keep enough headroom to detect a leaked third generation
						// separately from failure to reserve the second.
						if mode != "lease-capacity" || n != ([32]byte{20}) {
							capacity = 512
						}
					}
					plan := map[string]any{"network": openDeclaration(), "node_id": n, "certificate": crtPath, "private_key": keyPath, "spend_root": filepath.Join(serverRoot, "spends"), "hosting_root": processfixture.ProcessBudgetWithCapacity(t, capacity), "work": hosting.Traffic{Tx: admission.ForwardClass.ByteLimit(), Rx: admission.ForwardClass.ByteLimit()}, "termination": hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
					if n == scope.Issuer {
						plan["issuer"] = issuerPlan
					}
					if n == authorizer.NodeID {
						plan["permission_signer_root"] = signerRoot
						if mode == "underfunded" {
							plan["work"] = hosting.Traffic{Tx: 1, Rx: 1}
						}
					}
					if (mode == "lease" || mode == "lease-capacity") && n[0] >= 12 && n[0] <= 20 && n == ([32]byte{n[0]}) {
						meters = append(meters, leaseMeter{root: plan["hosting_root"].(string), journal: filepath.Join(serverRoot, "spends", "closed-token-spends"), join: n[0] == 20})
						m := meters[len(meters)-1]
						// StartRouteReceiver registers its joined process cleanup next.
						t.Cleanup(func() {
							held, spends := m.read(t)
							if held != 0 {
								t.Error("provider retained capacity after receiver join", held)
							}
							if m.join && mode == "lease-capacity" && spends != 1 {
								t.Error("unfunded second JOIN must not spend", spends)
							}
						})
					}
					raw, err := json.Marshal(plan)
					if err != nil {
						t.Fatal(err)
					}
					planFile := filepath.Join(serverRoot, "plan.json")
					writePermissionTestFile(t, planFile, raw)
					reservations[n]()
					processfixture.StartRouteReceiver(t, build.Binary(t), planFile)
				}
				install, err := selection.OpenInstallation(selection.InstallationConfig{EntryRoot: filepath.Join(root, "entry"), Current: owner.CurrentRuntime})
				if err != nil {
					t.Fatal(err)
				}
				defer install.Close()
				selected, err := install.Borrow(selection.RoleConfig{InteriorRoot: filepath.Join(root, "interior"), Domain: 1})
				if err != nil {
					t.Fatal(err)
				}
				defer selected.Close()
				leg, err := selected.Select()
				if err != nil {
					t.Fatal(err)
				}
				observe := func() (admission.AuthorityFacts, time.Time, error) {
					v, err := owner.CurrentRuntime()
					if err != nil {
						return admission.AuthorityFacts{}, time.Time{}, err
					}
					return funding.NetworkFacts(v)
				}
				authority := funding.Observe(owner.CurrentRuntime, owner.CurrentRuntimeWitness, funding.PresentationGuard(owner.CurrentRuntime))
				if mode == "lease" || mode == "lease-capacity" {
					checkPaidJoinIntervals(t, inputs, authority, observe, leg, meters, mode == "lease-capacity")
					return
				}
				if mode != "automatic" {
					budget := openReceivingFixtureBudget(t)
					exchange := func(intent authorization.Intent, key ed25519.PrivateKey) ([]byte, error) {
						end := time.Now().Add(bootstrap.Lifetime).UTC().Truncate(time.Second)
						release, err := reserveReceivingFixtureWork(t.Context(), budget, end)
						if err != nil {
							return nil, err
						}
						physical, err := prefix.OpenBootstrap(t.Context(), prefix.BootstrapConfig{Leg: leg, Current: owner.CurrentRuntime, Deadline: end, Release: release})
						if err != nil {
							return nil, err
						}
						raw, err := physical.Permission(t.Context(), end, func(b [32]byte) ([]byte, error) { return intent.Prove(key, b) })
						err = errors.Join(err, physical.Close())
						return raw, err
					}
					session, sessionKey := permissionTestKey(t)
					replacement, _ := permissionTestKey(t)
					intent, err := authorization.NewActivation(scope, old, session, replacement)
					if err != nil {
						t.Fatal(err)
					}
					receipt, err := exchange(intent, oldKey)
					if mode == "underfunded" {
						if err == nil || len(receipt) != 0 {
							t.Fatal("underfunded Bootstrap produced an activation")
						}
						current, readErr := os.ReadFile(filepath.Join(enrollment, "current"))
						if readErr != nil || !bytes.Equal(current, guard) {
							t.Fatal("underfunded Bootstrap changed signer checkpoint", readErr)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					if err := authorization.VerifyActivation(receipt, scope, intent.Commitment(), replacement, session); err != nil {
						t.Fatal(err)
					}
					holder, err := stock.Open(t.TempDir(), admission.AllocationUser, observe)
					if err != nil {
						t.Fatal(err)
					}
					defer holder.Close()
					preparation, err := holder.Prepare(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					defer preparation.Close()
					maxima := [3]uint32{32, 32, 0}
					err = preparation.ObtainPermission(t.Context(), maxima, true, func(ctx context.Context, f admission.AuthorityFacts, pub [32]byte) (admission.Permission, error) {
						grant, err := authorization.NewGrant(scope, session, pub, 1, maxima, true)
						if err != nil {
							return admission.Permission{}, err
						}
						got, err := exchange(grant, sessionKey)
						if err != nil {
							return admission.Permission{}, err
						}
						again, err := exchange(grant, sessionKey)
						if err != nil || !bytes.Equal(got, again) {
							return admission.Permission{}, errors.Join(err, errors.New("different response on exact replay"))
						}
						return grant.CheckGrant(got, scope, f.IssuanceAuthorityKey[:], f.PermissionDelegation[:], time.Now())
					})
					if err != nil {
						t.Fatal(err)
					}

					end := time.Now().Add(bootstrap.Lifetime).UTC().Truncate(time.Second)
					release, err := reserveReceivingFixtureWork(t.Context(), budget, end)
					if err != nil {
						t.Fatal(err)
					}
					physical, err := prefix.OpenBootstrap(t.Context(), prefix.BootstrapConfig{Leg: leg, Current: owner.CurrentRuntime, Deadline: end, Release: release})
					if err != nil {
						t.Fatal(err)
					}
					err = physical.Issue(t.Context(), end, funding.IssuerPreparation(t.Context(), authority, holder, leg, uint8(admission.ForwardClass), [][32]byte{leg.Entry.NodeID, leg.Entry.NodeID}, preparation, nil))
					if err = errors.Join(err, physical.Close()); err != nil {
						t.Fatal("blind issue", err)
					}
					facts, now, err := observe()
					if err != nil {
						t.Fatal(err)
					}
					hello := stock.Presentation{NetworkID: facts.NetworkID, StateGeneration: facts.StateGeneration, StateDigest: facts.StateDigest, ProfileDigest: facts.Digest, RecipientNodeID: leg.Entry.NodeID, RecipientDutyGeneration: leg.Entry.RecordGeneration, Deadline: end, ChannelNonce: [32]byte{7}}
					raw, err := holder.Take(t.Context(), hello, uint8(admission.ForwardClass))
					if err != nil {
						t.Fatal("presentation", err)
					}
					receiver := receiving.Receiver{NetworkID: facts.NetworkID, StateGeneration: facts.StateGeneration, StateDigest: facts.StateDigest, ProfileDigest: facts.Digest, NodeID: leg.Entry.NodeID, DutyGeneration: leg.Entry.RecordGeneration}
					if _, err := receiving.VerifyToken(facts, receiver, admission.ForwardClass, raw, now); err != nil {
						t.Fatal(err)
					}
					// The second token belongs to the same receiving duty. Verify its
					// use as a time-only successor with the actual provider ledger.
					receipts, err := receiving.Open(t.TempDir(), receiver, func() (receiving.Observation, error) {
						v, err := owner.CurrentRuntime()
						if err != nil {
							return receiving.Observation{}, err
						}
						current, at, err := funding.NetworkFacts(v)
						member, memberErr := v.Member(receiver.NodeID, at)
						return receiving.Observation{Profile: current, Receiver: receiver, Now: at, NotAfter: member.NotAfter()}, errors.Join(err, memberErr)
					})
					if err != nil {
						t.Fatal(err)
					}
					defer receipts.Close()
					var predecessor *hosting.Reservation
					initial, err := receipts.Accept(t.Context(), admission.ForwardClass, raw, end, func() (func() error, error) {
						var err error
						predecessor, err = reserveReceivingFixture(t.Context(), budget, end)
						if err != nil {
							return nil, err
						}
						return predecessor.ReleaseJoined, nil
					})
					clear(raw)
					if err != nil {
						t.Fatal(err)
					}
					defer initial.Release()
					nextEnd := end.Add(time.Minute)
					hello.Deadline = nextEnd
					raw, err = holder.Take(t.Context(), hello, uint8(admission.ForwardClass))
					if err != nil {
						t.Fatal("successor presentation", err)
					}
					successor, err := receipts.Renew(t.Context(), initial, 12345, raw, receiving.ForwardRenewal{Until: nextEnd}, func() (func() error, error) {
						staged, err := budget.ReserveSuccessor(t.Context(), predecessor, initial.Allowance().Deadline(), nextEnd)
						if err != nil {
							return nil, err
						}
						return staged.ReleaseJoined, nil
					})
					clear(raw)
					if err != nil {
						t.Fatal("receiving successor", err)
					}
					defer successor.Release()
					if successor.Allowance().Bytes() != 12345 || successor.Allowance().Deadline() != nextEnd {
						t.Fatal("successor changed requested effects")
					}
					if err := errors.Join(initial.Release(), successor.Release()); err != nil {
						t.Fatal(err)
					}
					final, err := budget.Observe(t.Context())
					if err != nil || final.ReservedBytes != 0 {
						t.Fatal("received grants retained provider capacity", final.ReservedBytes, err)
					}
					if _, err := holder.Take(t.Context(), hello, uint8(admission.ForwardClass)); err == nil {
						t.Fatal("stock spent twice")
					}
					return
				}
				{
					session, err := openActivationSession(t.Context(), inputs, "publisher")
					if err != nil {
						t.Fatal(err)
					}
					defer session.close()
					publisher, err := stock.Open(t.TempDir(), admission.AllocationPublisher, observe)
					if err != nil {
						t.Fatal(err)
					}
					defer publisher.Close()
					// Use the same opening and presentation path used by installed Publication.
					lost := make(map[bool][]byte)
					replayed := make(map[bool]bool)
					var warm int
					obtain := func(ctx context.Context, f admission.AuthorityFacts, holder [32]byte, maxima [3]uint32, cold bool, exchange funding.PermissionExchange) (admission.Permission, error) {
						if !cold {
							warm++
							// The first paid grant is replayed. The next two replenish
							// both controls in one batch, then reuse the spare.
							if warm == 2 && maxima != [3]uint32{4, 2, 0} || warm == 3 && maxima != [3]uint32{3, 2, 0} {
								t.Fatalf("paid grant %d requested %v", warm, maxima)
							}
						}
						return session.obtain(ctx, f, holder, maxima, cold, func(ctx context.Context, prove role.PermissionProof) ([]byte, error) {
							raw, err := exchange(ctx, prove)
							if err != nil {
								return raw, err
							}
							if _, err := admission.DecodePermission(raw); err == nil && !replayed[cold] {
								if lost[cold] == nil {
									lost[cold] = bytes.Clone(raw)
									clear(raw)
									return nil, io.ErrUnexpectedEOF
								}
								if !bytes.Equal(lost[cold], raw) {
									return nil, errors.New("different grant after ambiguous reply")
								}
								replayed[cold] = true
							}
							return raw, nil
						})
					}
					plan := funding.Plan{Deadline: time.Now().Add(2 * time.Minute).UTC().Truncate(time.Second), Permission: obtain}
					paid, retained, flow, err := funding.OpenSource(t.Context(), plan, selected, nil, authority, publisher, 2, false, func(err error) {
						if err != nil {
							t.Error(err)
						}
					})
					if err != nil {
						t.Fatal("cold ordinary Source", err)
					}
					if err := flow.PrepareInitialOpening(t.Context(), retained); err != nil {
						t.Fatal("paid successor on retained Source", err)
					}
					if warm != 1 {
						t.Fatalf("expected one paid successor on retained Source, got %d", warm)
					}
					// Each additional opening needs another Forward for each
					// original parent, even when the two legs coincide.
					if err := flow.PrepareInitialOpening(t.Context(), retained, retained); err != nil {
						t.Fatal("paid opening after lost grant reply", err)
					}
					if err := flow.PrepareInitialOpening(t.Context(), retained, retained, retained); err != nil || warm != 3 {
						t.Fatal("paid opening with spare Control", warm, err)
					}
					if err := paid.Close(); err != nil {
						t.Fatal(err)
					}
					if !replayed[true] || !replayed[false] {
						t.Fatal("lost grant reply did not return the same signed decision")
					}
					if !publisher.Status().Accepted || publisher.Status().BootstrapRemaining != 0 {
						t.Fatal("original two bootstrap batches required")
					}
				}
			})
		}
	}
}

func openReceivingFixtureBudget(t *testing.T) *hosting.Budget {
	t.Helper()
	budget, err := hosting.Open(processfixture.ProcessBudget(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := budget.Close(); err != nil {
			t.Error(err)
		}
	})
	return budget
}

func reserveReceivingFixtureWork(ctx context.Context, budget *hosting.Budget, deadline time.Time) (func() error, error) {
	hold, err := reserveReceivingFixture(ctx, budget, deadline)
	if err != nil {
		return nil, err
	}
	return hold.ReleaseJoined, nil
}

func reserveReceivingFixture(ctx context.Context, budget *hosting.Budget, deadline time.Time) (*hosting.Reservation, error) {
	return budget.Reserve(ctx, hosting.ReservationRequest{
		Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10},
		WorkUntil: deadline, HoldUntil: deadline.Add(time.Second),
	})
}

// Each holder obtains one short Permission and one blind batch through
// Bootstrap. No selected Prefix or ready grant is supplied to the receiver.
func checkPaidJoinIntervals(t *testing.T, inputs string, authority funding.Authority, observe func() (admission.AuthorityFacts, time.Time, error), leg selection.Leg, meters []leaseMeter, shortage bool) {
	t.Helper()
	end := time.Now().UTC().Truncate(time.Second).Add(90 * time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), end)
	defer cancel()
	var pair [2]session.Prefix
	var intent session.JoinIntent
	for side, name := range []string{"reader", "publisher"} {
		root := t.TempDir()
		auth, err := openActivationSession(ctx, inputs, name)
		if err != nil {
			t.Fatal(err)
		}
		defer auth.close()
		allocation := admission.AllocationUser
		if side == 1 {
			allocation = admission.AllocationPublisher
		}
		holder, err := stock.Open(t.TempDir(), allocation, observe)
		if err != nil {
			t.Fatal(err)
		}
		defer holder.Close()
		budget := openReceivingFixtureBudget(t)
		open := func() (*prefix.BootstrapPrefix, time.Time, error) {
			expiry := time.Now().UTC().Truncate(time.Second).Add(bootstrap.Lifetime)
			release, err := reserveReceivingFixtureWork(ctx, budget, expiry)
			if err != nil {
				return nil, expiry, err
			}
			p, err := prefix.OpenBootstrap(ctx, prefix.BootstrapConfig{Leg: leg, Current: authority.Current, Deadline: expiry, Release: release})
			return p, expiry, err
		}
		prep, err := holder.Prepare(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer prep.Close()
		var recipients [][32]byte
		for id := byte(12); id <= 20; id++ {
			if side == 0 && id >= 16 && id < 20 {
				continue
			}
			count := 3
			if side == 1 && id < 16 {
				count = 1
			}
			for range count {
				recipients = append(recipients, [32]byte{id})
			}
		}
		need := [3]uint32{2, uint32(len(recipients)), 0}
		err = prep.ObtainPermission(ctx, need, true, func(ctx context.Context, f admission.AuthorityFacts, pub [32]byte) (admission.Permission, error) {
			return auth.obtain(ctx, f, pub, need, true, func(c context.Context, prove role.PermissionProof) ([]byte, error) {
				p, until, err := open()
				if err != nil {
					return nil, err
				}
				reply, err := p.Permission(c, until, prove)
				return reply, errors.Join(err, p.Close())
			})
		})
		if err != nil {
			t.Fatal("permission", name, err)
		}
		p, until, err := open()
		if err != nil {
			t.Fatal(err)
		}
		err = p.Issue(ctx, until, funding.IssuerPreparation(ctx, authority, holder, leg, 2, recipients, prep, nil))
		if err = errors.Join(err, p.Close(), prep.Close()); err != nil {
			t.Fatal("issue", name, err)
		}
		plan := funding.Plan{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"), SourceInteriorRoot: filepath.Join(root, "source"), Domain: uint8(1 + 2*side), Deadline: end, ForwardInterval: 12 * time.Second}
		owner, err := session.OpenJoinContext(ctx, plan, authority, holder)
		if err != nil {
			t.Fatal(err)
		}
		defer owner.Close()
		pair[side], err = owner.Open(ctx)
		if err != nil {
			t.Fatal("open", name, err)
		}
		defer pair[side].Close()
	}
	duty, err := pair[0].Recipient(0)
	if err != nil {
		t.Fatal(err)
	}
	intent.Node, intent.Generation = duty.Node, duty.Generation
	intent.Deadline = time.Now().UTC().Truncate(time.Second).Add(24 * time.Second)
	intent.SetupDeadline = time.Now().UTC().Truncate(time.Second).Add(5 * time.Second)
	if _, err := rand.Read(intent.Secret[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(intent.Context[:]); err != nil {
		t.Fatal(err)
	}
	var streams [2]net.Conn
	done := make(chan error, 1)
	go func() { var err error; streams[0], err = pair[0].Join(ctx, intent); done <- err }()
	streams[1], err = pair[1].Join(ctx, intent)
	err = errors.Join(err, <-done)
	if shortage {
		if err == nil || streams[0] != nil || streams[1] != nil {
			t.Fatal("two JOIN sides fit a single reserve")
		}
		return
	}
	if err != nil {
		t.Fatal("pair", err)
	}
	checkLeaseSpends(t, meters, 0)
	for stage := range 4 {
		if stage > 0 {
			time.Sleep(7 * time.Second)
		}
		// Sample the preceding turn before either peer can fund the next.
		if stage >= 2 {
			checkLeaseSpends(t, meters, uint64(stage-1))
		}
		for side, s := range streams {
			if _, err := s.Write([]byte{byte(stage)}); err != nil {
				t.Fatal("write", stage, side, err)
			}
			var got [1]byte
			if _, err := io.ReadFull(streams[1-side], got[:]); err != nil || got[0] != byte(stage) {
				t.Fatal("read", stage, side, err)
			}
		}
	}
	for side, s := range streams {
		if err := s.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
			t.Fatal("EOF", err)
		}
		if n, err := streams[1-side].Read(make([]byte, 1)); n != 0 || err != io.EOF {
			t.Fatal("opposite EOF", n, err)
		}
	}
	checkLeaseSpends(t, meters, 2)
	go func() { done <- streams[0].Close() }()
	if err := errors.Join(streams[1].Close(), <-done); err != nil {
		t.Fatal("close", err)
	}
}

type leaseMeter struct {
	root, journal string
	join          bool
}

func (m leaseMeter) read(t *testing.T) (uint64, uint64) {
	t.Helper()
	b, err := hosting.Open(m.root)
	if err != nil {
		t.Fatal(err)
	}
	// Test.Context is already canceled during post-process cleanup.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	o, err := b.Observe(ctx)
	if err = errors.Join(err, b.Close()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(m.journal)
	if err != nil {
		t.Fatal(err)
	}
	// ARDSPN01 has a 112-byte header and fixed 41-byte records.
	if info.Size() < 112 || (info.Size()-112)%41 != 0 {
		t.Fatal("incomplete spend journal")
	}
	return o.ReservedBytes, uint64(info.Size()-112) / 41
}

func checkLeaseSpends(t *testing.T, meters []leaseMeter, renewals uint64) {
	t.Helper()
	const reservation = 2 * ((32 << 20) + (64 << 10))
	var total, paired, live uint64
	for _, m := range meters {
		held, spends := m.read(t)
		// By the second successor the next complete request and the
		// previous physical receipt have joined the first generation.
		if held%reservation != 0 || held > spends*reservation || (renewals < 2 && held != spends*reservation) {
			t.Fatal("invalid physical holds and durable spends", held, spends)
		}
		live += held / reservation
		total += spends
		if m.join {
			paired = spends
			if held != 2*(1+min(renewals, 1))*reservation {
				t.Fatal("JOIN retained an extra payment or released a live one", held)
			}
		}
	}
	// The second Source serves the Publisher but carries no JOIN traffic.
	if total != 8+6*renewals || paired != 2+2*renewals || live != 8+6*min(renewals, 1) {
		t.Fatal("wrong number of paid generations", total, paired, live)
	}
}
