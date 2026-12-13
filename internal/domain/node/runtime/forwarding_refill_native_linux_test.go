//go:build linux && node_process_native

package runtime_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	nodeplanschema "github.com/dianabuilds/ardents-network/internal/domain/node/plan"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	networkinputs "github.com/dianabuilds/ardents-network/tests/networkfixture"
)

// The driver owns only signed inputs and a real client. Both initial admission
// and parent refill execute inside the genuine original Node command, with its
// producer, receiving journal and Hosting reservations.
func TestNativeNodeParentRefillAndReopenBothCarriers(t *testing.T) {
	testParentRefillAndReopen(t, false, []string{"refill", "capacity-before-spend", "unmetered"})
}

// The isolated Linux profile launches the real command directly through two
// generations, with a genuine competing owner in the shared provider period.
func TestDirectForwardingJoinedReturn(t *testing.T) {
	for _, socket := range []string{"/run/dbus/system_bus_socket", "/run/systemd/private"} {
		if _, err := os.Lstat(socket); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("direct profile requires absent %s: %v", socket, err)
		}
	}
	testParentRefillAndReopen(t, true, []string{"contended-original", "contended-refill", "receipt-replay", "capacity-replay"})
}

func TestDirectForwardingJournalRetirement(t *testing.T) {
	testParentRefillAndReopen(t, true, []string{"pending-at-return", "pending-at-refill", "spend-at-refill"})
}

func TestDirectForwardingRetirementNotice(t *testing.T) {
	testParentRefillAndReopen(t, true, []string{"participation-timeout"})
}

func testParentRefillAndReopen(t *testing.T, direct bool, modes []string) {
	binary := processfixture.PinnedCommand(t)
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			for _, mode := range modes {
				t.Run(mode, func(t *testing.T) {
					spec, issuerPlan, inventory := networkinputs.PrepareNetworkGenesis(t, t.TempDir())
					endpoint, release := processfixture.ReserveCarrierAddress(t, "127.0.0.1", string(carrier))
					spec.Nodes[1].Endpoint, spec.Nodes[1].Carrier = endpoint, string(carrier)
					bundle, err := networkfixture.BuildClosed(spec)
					if err != nil {
						t.Fatal(err)
					}
					profile := sha256.Sum256(bundle.Profile)
					networkinputs.PrepareIssuer(t, &issuerPlan, inventory, spec, bundle.Nodes[0], profile)
					clock, closeClock := networkinputs.StartObservedClock(t)
					defer closeClock()
					seed := func() state.AuthorityDeclaration {
						return networkinputs.SeedNetworkState(t, spec.NetworkID, [32]byte(spec.Authority[32:]), bundle, clock)
					}
					authorityPlan := seed()
					config, err := authorityPlan.Config()
					if err != nil {
						t.Fatal(err)
					}
					authority, err := state.OpenRetained(config)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() {
						if err := authority.Close(); err != nil {
							t.Error(err)
						}
					})
					observe := func() (admission.AuthorityFacts, time.Time, error) {
						view, err := authority.CurrentRuntime()
						if err != nil {
							return admission.AuthorityFacts{}, time.Time{}, err
						}
						return funding.NetworkFacts(view)
					}
					facts, now, err := observe()
					if err != nil {
						t.Fatal(err)
					}
					id := bundle.Nodes[1].NodeID
					view, err := authority.CurrentRuntime()
					if err != nil {
						t.Fatal(err)
					}
					member, err := view.Member(id, view.ObservedAt())
					if err != nil {
						t.Fatal(err)
					}
					receiver := receiving.Receiver{NetworkID: facts.NetworkID, StateGeneration: facts.StateGeneration,
						StateDigest: facts.StateDigest, ProfileDigest: facts.Digest, NodeID: id, DutyGeneration: member.DutyGeneration}
					guardPresentation := funding.PresentationGuard(authority.CurrentRuntime)
					count := uint32(2)
					if mode == "receipt-replay" || mode == "capacity-replay" {
						count++
					}
					holder := refillStock(t, spec.Authority, issuerPlan, receiver, facts, now, count, observe)
					key := bundle.Nodes[1].PrivateKey
					certPath, keyPath := processfixture.WriteNativeCredential(t, processfixture.RoleCertificate(t, key))
					root, spend := filepath.Join(t.TempDir(), "participation"), t.TempDir()
					var budgetRoot string
					work, termination := hosting.Traffic{Tx: 32 << 20, Rx: 32 << 20}, hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}
					nodeNetwork := seed()
					plan := map[string]any{"network": nodeNetwork, "node_id": id, "process_profile": nodeplanschema.ForwardingProfile,
						"participation_root": root, "spend_root": spend, "certificate": certPath,
						"private_key": keyPath, "retirement_wait_ms": 5000}
					if mode == "participation-timeout" {
						plan["retirement_wait_ms"] = 20
					}
					if mode != "unmetered" {
						budgetRoot = processfixture.ProcessBudget(t)
						plan["hosting_root"], plan["work"], plan["termination"] = budgetRoot, work, termination
					}
					planBytes, err := json.Marshal(plan)
					if err != nil {
						t.Fatal(err)
					}
					planPath := filepath.Join(t.TempDir(), "plan.json")
					if err := os.WriteFile(planPath, planBytes, 0600); err != nil {
						t.Fatal(err)
					}
					release()
					var process *processfixture.NativeProcess
					if direct {
						process = processfixture.StartDirectRole(t, "forwarding", binary, "--config", planPath)
					} else {
						process = processfixture.StartFreshRole(t, "forwarding", binary, planPath, 90)
					}
					end := time.Now().Add(20 * time.Second).UTC().Truncate(time.Second)
					conn, err := openRoleEndpoint(t.Context(), transport.ClosedRoleCarrierRequest{CarrierProfile: carrier, Endpoint: member.Endpoint, ExpectedServer: member.PublicKey, Deadline: end})
					if err != nil {
						t.Fatal(err)
					}
					defer conn.Close()
					if err := conn.SetDeadline(end); err != nil {
						t.Fatal(err)
					}
					hello := ardp.Hello{NetworkID: facts.NetworkID, StateGeneration: facts.StateGeneration, StateDigest: facts.StateDigest, ProfileDigest: facts.Digest, RecipientNodeID: member.NodeID, RecipientDutyGeneration: member.DutyGeneration, Purpose: ardp.PurposeForwarding, Deadline: end}
					if _, err := rand.Read(hello.ChannelNonce[:]); err != nil {
						t.Fatal(err)
					}
					body, err := ardp.EncodeHello(hello)
					if err != nil {
						t.Fatal(err)
					}
					if err := ardp.WriteFrame(conn, ardp.Frame{Kind: ardp.KindHello, Body: body}); err != nil {
						t.Fatal(err)
					}
					if err := ardp.WriteFrame(conn, ardp.ForwardingCredit(0)); err != nil {
						t.Fatal(err)
					}
					window, err := ardp.ReadFrame(conn)
					if err != nil || window.Kind != ardp.KindForwardingCredit || window.Lane != 0 {
						t.Fatal("original receive reservation was not confirmed", err)
					}
					presentation := stock.Presentation{NetworkID: hello.NetworkID, StateGeneration: hello.StateGeneration, StateDigest: hello.StateDigest, ProfileDigest: hello.ProfileDigest, RecipientNodeID: hello.RecipientNodeID, RecipientDutyGeneration: hello.RecipientDutyGeneration, ChannelNonce: hello.ChannelNonce, Deadline: hello.Deadline}
					take := func() []byte {
						if err := guardPresentation(presentation); err != nil {
							t.Fatal(err)
						}
						raw, err := holder.Take(t.Context(), presentation, 2)
						if err != nil {
							t.Fatal(err)
						}
						if err := guardPresentation(presentation); err != nil {
							t.Fatal(err)
						}
						return raw
					}
					first, second := take(), take()
					defer clear(first)
					defer clear(second)
					if err := ardp.WriteFrame(conn, ardp.Frame{Kind: ardp.KindAdmit, Body: append([]byte{2}, first...)}); err != nil {
						t.Fatal(err)
					}
					ack, err := ardp.ReadFrame(conn)
					if err != nil {
						t.Fatal(err)
					}
					status, credit, err := ardp.DecodeAcceptFrame(ack)
					if err != nil || status != 0 || credit != 65536 {
						t.Fatal("original Node admission refused", status, credit, err)
					}
					firstSpend, err := os.ReadFile(filepath.Join(spend, "closed-token-spends"))
					if err != nil || len(firstSpend) <= 112 {
						t.Fatal("actual initial Node spend absent", err)
					}
					var budget *hosting.Budget
					var before hosting.Observation
					if mode != "unmetered" {
						budget, err = hosting.Open(budgetRoot)
						if err != nil {
							t.Fatal(err)
						}
						defer budget.Close()
						before, err = budget.Observe(t.Context())
						if err != nil || before.ReservedBytes != (64<<20)+(128<<10) {
							t.Fatal("original Node reservation", before, err)
						}
					}
					if mode == "participation-timeout" {
						checkRetirementNotice(t, process, nodeNetwork, root, member.NodeID, member.FamilyID)
						final, err := budget.Observe(t.Context())
						if err != nil || final.ReservedBytes != 0 {
							t.Fatal("joined Forwarding retained its channel reservation", final, err)
						}
						return
					}
					if mode == "spend-at-refill" {
						path := filepath.Join(spend, "closed-token-spends")
						if err := os.Rename(path, path+".saved"); err != nil {
							t.Fatal(err)
						}
						if err := ardp.WriteFrame(conn, ardp.Frame{Kind: ardp.KindAdmit, Body: append([]byte{2}, second...)}); err != nil {
							t.Fatal(err)
						}
						process.FailedJoin(t, "admission")
						retained, err := os.ReadFile(path + ".saved")
						if err != nil || !bytes.Equal(retained, firstSpend) {
							t.Fatal("failed refill changed the first spend", err)
						}
						if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
							t.Fatal("failed refill recreated the spend journal", err)
						}
						final, err := budget.Observe(t.Context())
						if err != nil || final.ReservedBytes != 0 {
							t.Fatal("original reservations survived physical join", final, err)
						}
						return
					}
					if mode == "pending-at-return" || mode == "pending-at-refill" {
						pending := filepath.Join(budgetRoot, "budget.pending")
						marker := []byte("unfinished provider transaction")
						if err := os.WriteFile(pending, marker, 0600); err != nil {
							t.Fatal(err)
						}
						if mode == "pending-at-return" {
							err = conn.Close()
						} else {
							err = ardp.WriteFrame(conn, ardp.Frame{Kind: ardp.KindAdmit, Body: append([]byte{2}, second...)})
						}
						if err != nil {
							t.Fatal(err)
						}
						process.FailedJoin(t, "hosting")
						retained, err := os.ReadFile(filepath.Join(spend, "closed-token-spends"))
						if err != nil || !bytes.Equal(retained, firstSpend) {
							t.Fatal("journal failure changed accepted spends", err)
						}
						retained, err = os.ReadFile(pending)
						if err != nil || !bytes.Equal(retained, marker) {
							t.Fatal("journal failure changed pending transaction", err)
						}
						return
					}
					if mode == "contended-original" {
						stopAndRestartAfterLeaseWait(t, process, binary, planPath, budgetRoot, budget, end)
						retained, err := os.ReadFile(filepath.Join(spend, "closed-token-spends"))
						if err != nil || !bytes.Equal(retained, firstSpend) {
							t.Fatal("retained restart changed original spend", err)
						}
						return
					}
					var blocker *hosting.Reservation
					if mode == "capacity-before-spend" || mode == "capacity-replay" {
						// Leave space for real in-flight Carrier packets, then charge
						// actual loopback traffic through the provider's live counters.
						// A 501-byte snapshot margin can disappear before Reserve's
						// fresh measurement, especially with QUIC acknowledgement I/O.
						blocker, err = budget.Reserve(t.Context(), hosting.ReservationRequest{Work: hosting.Traffic{Tx: before.RemainingBytes - (64 << 10)}, Termination: hosting.Traffic{Tx: 1}, WorkUntil: end, HoldUntil: end.Add(time.Second)})
						if err != nil {
							t.Fatal("actual competing reservation", err)
						}
						defer blocker.ReleaseJoined()
						chargeNativeLoopbackBudget(t)
						depleted, err := budget.Observe(t.Context())
						if err != nil || !depleted.Drain || depleted.UsedBytes <= before.UsedBytes {
							t.Fatal("actual provider traffic did not establish capacity loss", depleted, err)
						}
					}
					if mode == "receipt-replay" || mode == "capacity-replay" {
						unused := take()
						defer clear(unused)
						checkOriginalForwardReplay(t, conn, hello, unused, second, filepath.Join(spend, "closed-token-spends"), budget, before.ReservedBytes, blocker)
					} else {
						if err := ardp.WriteFrame(conn, ardp.Frame{Kind: ardp.KindAdmit, Body: append([]byte{2}, second...)}); err != nil {
							t.Fatal(err)
						}
						ack, err = ardp.ReadFrame(conn)
						if mode != "capacity-before-spend" {
							if err != nil {
								t.Fatal("original Node refill failed", err)
							}
							status, credit, err = ardp.DecodeAcceptFrame(ack)
							if err != nil || status != 0 || credit != 65536 {
								t.Fatal("original Node refill refused", status, credit, err)
							}
							if budget != nil {
								held, err := budget.Observe(t.Context())
								// The independently fixed wire debit is HELLO/ADMIT/ACCEPT
								// 657 bytes including both offers plus the later ADMIT's 371 bytes. No second
								// termination allowance or replacement deadline exists.
								if err != nil || held.ReservedBytes != before.ReservedBytes+1028 {
									t.Fatal("original Node refill changed physical coverage", held, err)
								}
							}

						} else if err == nil {
							status, _, decodeErr := ardp.DecodeAcceptFrame(ack)
							if decodeErr != nil || status == 0 {
								t.Fatal("real capacity refusal emitted acceptance", status, decodeErr)
							}
						}
					}
					secondSpend, err := os.ReadFile(filepath.Join(spend, "closed-token-spends"))
					if err != nil {
						t.Fatal(err)
					}
					if mode != "capacity-before-spend" {
						if len(secondSpend) <= len(firstSpend) || !bytes.HasPrefix(secondSpend, firstSpend) {
							t.Fatal("accepted refill did not retain both real spends")
						}
					} else if !bytes.Equal(secondSpend, firstSpend) {
						t.Fatal("pre-spend capacity refusal burned the new token")
					}
					// Keep the real peer open until original Node cancellation.
					// A peer reset before stopping would manufacture collateral
					// physical failure in the positive cancellation control.
					if mode == "contended-refill" {
						stopAndRestartAfterLeaseWait(t, process, binary, planPath, budgetRoot, budget, end)
					} else {
						process.Stop(t, mode == "capacity-before-spend")
					}
					if blocker != nil {
						if err := blocker.ReleaseJoined(); err != nil {
							t.Fatal(err)
						}
					}
					retained, err := os.ReadFile(filepath.Join(spend, "closed-token-spends"))
					if err != nil || !bytes.Equal(retained, secondSpend) {
						t.Fatal("joined command refunded or changed durable spend", err)
					}
					owner, err := receiving.Open(spend, receiver, func() (receiving.Observation, error) {
						view, err := authority.CurrentRuntime()
						if err != nil {
							return receiving.Observation{}, err
						}
						current, now, err := funding.NetworkFacts(view)
						if err != nil {
							return receiving.Observation{}, err
						}
						active, err := view.Member(receiver.NodeID, now)
						if err != nil || active.DutyGeneration != receiver.DutyGeneration ||
							current.NetworkID != receiver.NetworkID || current.StateGeneration != receiver.StateGeneration ||
							current.StateDigest != receiver.StateDigest || current.Digest != receiver.ProfileDigest {
							return receiving.Observation{}, errors.Join(errors.New("original receiver duty unavailable"), err)
						}
						return receiving.Observation{Profile: current, Receiver: receiver, Now: now,
							NotAfter: earlierTime(earlierTime(member.NotAfter(), active.NotAfter()), current.NotAfter)}, nil
					})
					if err != nil {
						t.Fatal("original spend root remains held after manager join", err)
					}
					defer owner.Close()
					reserve := func() (func() error, error) {
						if budget == nil {
							return nil, nil
						}
						held, err := budget.Reserve(context.Background(), hosting.ReservationRequest{Work: work, Termination: termination, WorkUntil: end, HoldUntil: end.Add(time.Second)})
						if err != nil {
							return nil, err
						}
						return held.ReleaseJoined, nil
					}
					if _, err := owner.Accept(t.Context(), admission.ForwardClass, first, end, reserve); err == nil || !strings.Contains(err.Error(), "closed token is already spent") {
						t.Fatal("original spend refunded on reopened Node root", err)
					}
					grant, err := owner.Accept(t.Context(), admission.ForwardClass, second, end, reserve)
					if mode != "capacity-before-spend" {
						if err == nil || !strings.Contains(err.Error(), "closed token is already spent") {
							t.Fatal("refill spend refunded after join/reopen", err)
						}
					} else {
						if err != nil {
							t.Fatal("pre-spend refusal consumed the fresh token", err)
						}
						if err := grant.Release(); err != nil {
							t.Fatal(err)
						}
					}
					if budget != nil {
						final, err := budget.Observe(t.Context())
						if err != nil || final.ReservedBytes != 0 || final.UsedBytes < before.UsedBytes {
							t.Fatal("joined/reopened Node resource accounting", final, err)
						}
					}
					if err := errors.Join(owner.Close(), budget.Close()); err != nil {
						t.Fatal(err)
					}
				})
			}
		})
	}
}

// Holding the participation lease first denies a live producer's periodic Check,
// then blocks that same producer's removal until the test releases the lease.
func checkRetirementNotice(t *testing.T, process *processfixture.NativeProcess, network state.AuthorityDeclaration, root string, node, family [32]byte) {
	t.Helper()
	config, err := network.Config()
	if err != nil {
		t.Fatal(err)
	}
	config.LocalRoleStateRoot = root
	release := processfixture.HoldProducerObservation(t, root, node, family, true)
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(process.Diagnostic.String(), "\n") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	var notice map[string]string
	if err := json.Unmarshal([]byte(process.Diagnostic.String()), &notice); err != nil || notice["phase"] != "retiring" || notice["outcome"] != "completion-unavailable" {
		t.Fatal("expected one timeout notice during original producer cleanup", notice, err, process.Diagnostic.String())
	}
	if duplicate, err := state.OpenRetained(config); err == nil {
		t.Fatal("State released during cleanup", duplicate.Close())
	} else if !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatal("State reopen failed for another reason", err)
	}
	release()
	var exit *exec.ExitError
	if err := process.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatal("retirement lost the original failure", err)
	}
	var terminal map[string]string
	decoder := json.NewDecoder(strings.NewReader(process.Diagnostic.String()))
	if err := decoder.Decode(&notice); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(&terminal); err != nil || terminal["phase"] != "joined" || terminal["outcome"] != "failed" || terminal["first_owner"] != "participation" || notice["first_failure"] == "" || terminal["first_failure"] != notice["first_failure"] {
		t.Fatal("late join lost original participation failure", terminal, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		t.Fatal("unexpected additional retirement report", err)
	}
	reopened, err := state.OpenRetained(config)
	if err != nil {
		t.Fatal("State still held after process exit", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	processfixture.HoldProducerObservation(t, root, node, family, false)()
}

// The first writer close on the locked lease file proves the Node exhausted
// one acquisition attempt. No operator sleeps or process timing estimate
// determines when the competing owner gives up its lock.
func stopAndRestartAfterLeaseWait(t *testing.T, process *processfixture.NativeProcess, binary, planPath, root string, budget *hosting.Budget, end time.Time) {
	t.Helper()
	other, err := budget.Reserve(t.Context(), hosting.ReservationRequest{
		Work: hosting.Traffic{Tx: 50}, Termination: hosting.Traffic{Tx: 10}, WorkUntil: end, HoldUntil: end,
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "budget.lock")
	lock, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	events := os.NewFile(uintptr(fd), "hosting lease events")
	defer events.Close()
	if _, err := syscall.InotifyAddWatch(fd, path, syscall.IN_CLOSE_WRITE); err != nil {
		t.Fatal(err)
	}
	if err := events.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := process.Command.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	process.Signaled = true
	var event [syscall.SizeofInotifyEvent]byte
	if n, err := events.Read(event[:]); n != len(event) || err != nil {
		t.Fatalf("waiting for original Node's contended lease attempt: %d, %v", n, err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	process.Stop(t)
	reopened, err := hosting.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	view, err := reopened.Observe(t.Context())
	if err != nil || view.ReservedBytes != 60 {
		t.Fatalf("reopened after Node join: %+v, %v", view, err)
	}
	if err := other.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	restarted := processfixture.StartDirectRole(t, "forwarding", binary, "--retained-config", planPath)
	if err := restarted.Command.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	restarted.Signaled = true
	restarted.Stop(t)
	view, err = reopened.Observe(t.Context())
	if err != nil || view.ReservedBytes != 0 {
		t.Fatalf("after retained restart: %+v, %v", view, err)
	}
}

func chargeNativeLoopbackBudget(t *testing.T) {
	t.Helper()
	listener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	writer, err := net.Dial("udp", listener.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	end := time.Now().Add(time.Second)
	if err := errors.Join(listener.SetDeadline(end), writer.SetDeadline(end)); err != nil {
		t.Fatal(err)
	}
	payload, received := make([]byte, 2048), make([]byte, 2048)
	for range 40 {
		if n, err := writer.Write(payload); err != nil || n != len(payload) {
			t.Fatal("real provider-traffic write", n, err)
		}
		if n, _, err := listener.ReadFrom(received); err != nil || n != len(received) {
			t.Fatal("real provider-traffic receive", n, err)
		}
	}
}

// Originate the proposal on the TLS connection that actually spent the first
// token. The second transmission must ACK the old effect and charge only wire.
func checkOriginalForwardReplay(t *testing.T, conn net.Conn, hello ardp.Hello, refusedToken, token []byte, journal string, budget *hosting.Budget, initial uint64, blocker *hosting.Reservation) {
	t.Helper()
	export, err := transport.ClosedRoleTLSExporter(conn)
	if err != nil {
		t.Fatal(err)
	}
	body, err := ardp.EncodeHello(hello)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(body)
	key, err := export("EXPORTER-ardents-channel-v3", digest[:], 32)
	if err != nil || len(key) != 32 {
		t.Fatal("exporter", err)
	}
	defer clear(key)
	proposal := ardp.ForwardRequest{Binding: [32]byte(key), Sequence: 1, Until: hello.Deadline.Add(time.Minute), Token: refusedToken}
	if blocker != nil {
		proposal.Until = hello.Deadline
		proposal.RefillBytes = true
	}
	refused, err := proposal.Frame()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(refused.Body)
	originalJournal, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	refusalHash := sha256.Sum256(refused.Body)
	for attempt := range 2 {
		if err := ardp.WriteFrame(conn, refused); err != nil {
			t.Fatal(err)
		}
		reply, err := ardp.ReadFrame(conn)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ardp.DecodeForwardReceipt(reply)
		if err != nil || got != (ardp.ForwardReceipt{Sequence: 1, Request: refusalHash, Until: hello.Deadline}) {
			t.Fatal("refusal changed original grant", got.Sequence, got.Bytes, err)
		}
		committed, err := os.ReadFile(journal)
		if err != nil || !bytes.Equal(committed, originalJournal) {
			t.Fatal("refusal changed journal", err)
		}
		if attempt == 0 && blocker != nil {
			// Restore capacity before replay. Only a retained refusal can
			// precede a successful distinct refill on this same channel.
			if err := blocker.ReleaseJoined(); err != nil {
				t.Fatal(err)
			}
		}
		held, err := budget.Observe(t.Context())
		if err != nil || held.ReservedBytes != initial || held.Protect {
			t.Fatal("refusal changed capacity", held.ReservedBytes, err)
		}
	}
	request, err := (ardp.ForwardRequest{Binding: [32]byte(key), Sequence: 2, Previous: refusalHash, RefillBytes: true, Until: hello.Deadline, Token: token}).Frame()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(request.Body)
	var saved []byte
	want := ardp.ForwardReceipt{Sequence: 2, Request: sha256.Sum256(request.Body), Until: hello.Deadline, Bytes: 32 << 20}
	for range 2 {
		if err := ardp.WriteFrame(conn, request); err != nil {
			t.Fatal("write original and pipelined repeat", err)
		}
	}
	for attempt := 0; attempt < 3; attempt++ {
		if attempt == 2 {
			if err := ardp.WriteFrame(conn, request); err != nil {
				t.Fatal("write committed repeat", err)
			}
		}
		reply, err := ardp.ReadFrame(conn)
		if err != nil {
			t.Fatal("read renewal receipt", attempt, err)
		}
		got, err := ardp.DecodeForwardReceipt(reply)
		if err != nil || got != want {
			t.Fatal("forward receipt effects differ", attempt, err)
		}
		committed, err := os.ReadFile(journal)
		if err != nil {
			t.Fatal(err)
		}
		if attempt == 0 {
			saved = committed
		} else if !bytes.Equal(committed, saved) {
			t.Fatal("replayed request spent another right")
		}
		held, err := budget.Observe(t.Context())
		// Admission 657 B, two refused exchanges of 523 B, one 451 B proposal. Replaying must
		// neither restore credit to the window nor reserve a second time.
		if err != nil || held.ReservedBytes != initial+657+2*523+451 {
			t.Fatal("provider coverage differs after request", attempt, held.ReservedBytes, err)
		}
	}
}

func refillStock(t *testing.T, authority ed25519.PrivateKey, plan issuer.Plan, receiver receiving.Receiver, facts admission.AuthorityFacts, now time.Time, count uint32, observe func() (admission.AuthorityFacts, time.Time, error)) *stock.Owner {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	holder, err := stock.Open(root, admission.AllocationUser, observe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := holder.Close(); err != nil {
			t.Error(err)
		}
	})
	raw, digest, err := holder.Request([3]uint32{0, count, 0})
	if err != nil {
		t.Fatal(err)
	}
	permission := processfixture.FixturePermission(t, raw, facts, authority, now)
	if err := holder.Import(digest, permission); err != nil {
		t.Fatal(err)
	}
	challenge := token.ClosedTokenContext{NetworkID: facts.NetworkID, ProfileDigest: facts.Digest, IssuerNodeID: facts.IssuerNodeID,
		ReceiverNodeID: receiver.NodeID, ReceiverDutyGeneration: receiver.DutyGeneration, Class: uint8(admission.ForwardClass), WindowStart: now.UTC().Truncate(time.Hour)}
	challenges := make([]token.ClosedTokenContext, count)
	for i := range challenges {
		challenges[i] = challenge
	}
	attempt, err := holder.Begin(stock.IssuanceIntent{Challenges: challenges,
		Selection: stock.ExchangeBinding{ID: [32]byte{31}, ProfileDigest: facts.Digest}, Bootstrap: true, Deadline: facts.NotAfter})
	if err != nil {
		t.Fatal(err)
	}
	batch, _, err := attempt.Request()
	if err != nil {
		t.Fatal(err)
	}
	issued := issuer.IssueCurrent(t.Context(), plan, batch, quota.Bootstrap, observe)
	if issued.Outcome != "issued-offline" {
		t.Fatal("original fixture issuance", issued.Outcome)
	}
	if err := attempt.Complete(issued.Response, nil); err != nil {
		t.Fatal(err)
	}
	return holder
}

func earlierTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
