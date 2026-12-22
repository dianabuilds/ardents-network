package routeprocess_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	networkinputs "github.com/dianabuilds/ardents-network/tests/networkfixture"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Forwarding and Node TLS keep this ALPN. Only inner data JOIN uses -data-join-3.
const forwardingCreditALPN = "ardents-route-v3-join-refill-1"

// Keep this encoding independent of the compiled receiver's Route codec.
// A paid Forwarding offer follows HELLO. On a Node Carrier HELLO has
// already been accepted and the same exchange grants no credit.
func exchangeParentWindow(conn io.ReadWriter, hello []byte) error {
	var offer [20]byte
	copy(offer[:], "ARDP")
	binary.BigEndian.PutUint16(offer[4:6], 3)
	offer[6] = 17
	binary.BigEndian.PutUint32(offer[12:16], 4)
	binary.BigEndian.PutUint32(offer[16:20], 1536<<10)
	if _, err := conn.Write(append(bytes.Clone(hello), offer[:]...)); err != nil {
		return err
	}
	var reply [20]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return err
	}
	if reply != offer {
		return errors.New("lane-zero parent window echo differs")
	}
	return nil
}

// TestRouteRejectsInvalidHelloBeforeSpend sends independently encoded wire
// bytes over real role TLS to the compiled receiving command.
func TestRouteRejectsInvalidHelloBeforeSpend(t *testing.T) {
	testRouteReceiverAdmission(t, false, false)
}

func TestRouteReceiverClockLossAfterRefillSpend(t *testing.T) {
	testRouteReceiverAdmission(t, true, false)
}

func TestRouteReceiverRejectsUndercoveredClassBeforeSpend(t *testing.T) {
	testRouteReceiverAdmission(t, false, true)
}

func testRouteReceiverAdmission(t *testing.T, clockLoss, undercovered bool) {
	t.Helper()
	nodeBinary := buildNodeCommand(t)
	spec, issuerPlan, inventory := networkinputs.PrepareNetworkGenesis(t, processfixture.TempDir(t))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	spec.Nodes[1].Endpoint = listener.Addr().String()
	bundle, err := networkfixture.BuildClosed(spec)
	if err != nil {
		t.Fatal(err)
	}
	networkinputs.PrepareIssuer(t, &issuerPlan, inventory, spec, bundle.Nodes[0], sha256.Sum256(bundle.Profile))
	clock, stopClock := networkinputs.StartObservedClock(t)
	stopClockOnce := sync.OnceFunc(stopClock)
	defer stopClockOnce()
	var authorityKey [32]byte
	copy(authorityKey[:], spec.Authority.Public().(ed25519.PublicKey))
	plan := networkinputs.SeedNetworkState(t, spec.NetworkID, authorityKey, bundle, clock)
	config, err := plan.Config()
	if err != nil {
		t.Fatal(err)
	}
	authority, err := state.OpenRetained(config)
	if err != nil {
		t.Fatal(err)
	}
	view, viewErr := authority.CurrentRuntime()
	if viewErr != nil {
		t.Fatal(viewErr)
	}
	member, memberErr := view.Member(spec.Nodes[1].NodeID, view.ObservedAt())
	facts, _, factsErr := funding.NetworkFacts(view)
	closeErr := authority.Close()
	if memberErr != nil || factsErr != nil || closeErr != nil {
		t.Fatal("signed receiver authority", memberErr, factsErr, closeErr)
	}
	certificate := processfixture.RoleCertificate(t, spec.Nodes[1].PrivateKey)
	certPath, keyPath := processfixture.WriteNativeCredential(t, certificate)
	spendRoot := processfixture.TempDir(t)
	budgetRoot := processfixture.ProcessBudget(t)
	receiver := map[string]any{"network": plan, "node_id": member.NodeID, "spend_root": spendRoot, "hosting_root": budgetRoot,
		"certificate": certPath, "private_key": keyPath, "work": hosting.Traffic{Tx: 16 << 20, Rx: 16 << 20},
		"termination": hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
	if undercovered {
		receiver["work"] = hosting.Traffic{Tx: 8 << 20, Rx: 8 << 20}
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	receiverConfig := processfixture.WriteConfig(t, receiver)
	peer := startRouteBootstrapPeer(t, nodeBinary, receiverConfig)
	journalPath := filepath.Join(spendRoot, "closed-token-spends")
	before, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatal("original spending journal", err)
	}
	deadline := time.Now().Add(20 * time.Second).UTC().Truncate(time.Second)
	if facts.NotAfter.Before(deadline) {
		deadline = facts.NotAfter
	}
	seed := func() state.AuthorityDeclaration {
		t.Helper()
		return networkinputs.SeedNetworkState(t, spec.NetworkID, authorityKey, bundle, clock)
	}
	holder, closeHolder := processfixture.OpenConfiguredAdmissionConsole(t, nodeBinary, "holder", map[string]any{"root": processfixture.TempDir(t), "network": seed(), "role": admission.AllocationUser})
	request := holder(processfixture.HolderCommand{Operation: "request", Maxima: [3]uint32{0, 6, 0}})
	if request.Outcome != "completed" {
		t.Fatal("holder request", request.Outcome)
	}
	permission := processfixture.FixturePermission(t, request.Request, facts, spec.Authority, time.Now())
	if reply := holder(processfixture.HolderCommand{Operation: "import", Digest: request.Digest, Payload: permission}); reply.Outcome != "completed" {
		t.Fatal("holder import", reply.Outcome)
	}
	challenge := token.ClosedTokenContext{NetworkID: facts.NetworkID, ProfileDigest: facts.Digest, IssuerNodeID: facts.IssuerNodeID,
		ReceiverNodeID: member.NodeID, ReceiverDutyGeneration: member.DutyGeneration, Class: 2, WindowStart: time.Now().UTC().Truncate(time.Hour)}
	intent := stock.IssuanceIntent{Challenges: []token.ClosedTokenContext{challenge, challenge, challenge, challenge, challenge, challenge}, Selection: stock.ExchangeBinding{ID: [32]byte{31}, ProfileDigest: facts.Digest}, Bootstrap: true, Deadline: facts.NotAfter}
	batch := holder(processfixture.HolderCommand{Operation: "begin", Intent: intent})
	if batch.Outcome != "completed" {
		t.Fatal("holder begin", batch.Outcome)
	}
	issued := processfixture.RunAdmissionCommand(t, nodeBinary, "issue-current", map[string]any{"plan": issuerPlan, "network": seed(), "batch": batch.Request, "kind": quota.Bootstrap})
	if issued.Outcome != "issued-offline" {
		t.Fatal("issuer response", issued.Outcome)
	}
	if reply := holder(processfixture.HolderCommand{Operation: "complete", Payload: issued.Response}); reply.Outcome != "completed" {
		t.Fatal("holder complete", reply.Outcome)
	}
	presentation := stock.Presentation{NetworkID: facts.NetworkID, StateGeneration: facts.StateGeneration, StateDigest: facts.StateDigest,
		ProfileDigest: facts.Digest, RecipientNodeID: member.NodeID, RecipientDutyGeneration: member.DutyGeneration, ChannelNonce: [32]byte{1}, Deadline: deadline}
	resultToken := holder(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2})
	if resultToken.Outcome != "completed" || len(resultToken.Token) != 354 {
		t.Fatal("holder token", resultToken.Outcome, len(resultToken.Token))
	}
	presentation.ChannelNonce = [32]byte{2}
	lostToken := holder(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2})
	if lostToken.Outcome != "completed" || len(lostToken.Token) != 354 {
		t.Fatal("lost-response token", lostToken.Outcome, len(lostToken.Token))
	}
	presentation.ChannelNonce = [32]byte{1}
	refillToken := holder(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2})
	if refillToken.Outcome != "completed" || len(refillToken.Token) != 354 {
		t.Fatal("refill token", refillToken.Outcome, len(refillToken.Token))
	}
	presentation.ChannelNonce = [32]byte{3}
	secondParentToken := holder(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2})
	lostRefillToken := holder(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2})
	if secondParentToken.Outcome != "completed" || len(secondParentToken.Token) != 354 || lostRefillToken.Outcome != "completed" || len(lostRefillToken.Token) != 354 {
		t.Fatal("lost-refill tokens", secondParentToken.Outcome, lostRefillToken.Outcome)
	}
	presentation.ChannelNonce = [32]byte{4}
	capacityToken := holder(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2})
	if capacityToken.Outcome != "completed" || len(capacityToken.Token) != 354 {
		t.Fatal("capacity parent token", capacityToken.Outcome)
	}
	defer clear(capacityToken.Token)
	closeHolder()
	defer clear(secondParentToken.Token)
	defer clear(lostRefillToken.Token)
	defer clear(refillToken.Token)
	defer clear(resultToken.Token)
	defer clear(lostToken.Token)
	base := make([]byte, 16, 16+209)
	copy(base, "ARDP")
	binary.BigEndian.PutUint16(base[4:6], 3)
	base[6] = 1
	binary.BigEndian.PutUint32(base[12:16], 209)
	for _, value := range [][32]byte{facts.NetworkID, facts.StateGeneration, facts.StateDigest, facts.Digest, member.NodeID} {
		base = append(base, value[:]...)
	}
	base = binary.BigEndian.AppendUint64(base, member.DutyGeneration)
	base = append(base, 7) // forwarding
	base = append(base, 1)
	base = append(base, make([]byte, 31)...)
	base = binary.BigEndian.AppendUint64(base, uint64(deadline.Unix()))
	if len(base) != 225 {
		t.Fatal("independent HELLO fixture has wrong length", len(base))
	}
	open := func(t *testing.T) *tls.Conn {
		t.Helper()
		cfg := &tls.Config{MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, NextProtos: []string{forwardingCreditALPN},
			InsecureSkipVerify: true, // Independently pin the signed Node key below.
			VerifyConnection: func(s tls.ConnectionState) error {
				if s.NegotiatedProtocol != forwardingCreditALPN || len(s.PeerCertificates) != 1 {
					return errors.New("role TLS identity absent")
				}
				cert := s.PeerCertificates[0]
				key, ok := cert.PublicKey.(ed25519.PublicKey)
				if !ok || !bytes.Equal(key, member.PublicKey[:]) {
					return errors.New("role TLS key differs from signed State")
				}
				if time.Now().Before(cert.NotBefore) || time.Now().After(cert.NotAfter) {
					return errors.New("role TLS certificate expired")
				}
				return cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature)
			}}
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", member.Endpoint, cfg)
		if err != nil {
			t.Fatal("role TLS", err)
		}
		if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
			_ = conn.Close()
			t.Fatal(err)
		}
		return conn
	}
	var result [1]byte
	if !clockLoss {
		// A correct HELLO waits for an offer: this control detects an independently
		// encoded frame rejected before the field-specific negative cases.
		control := open(t)
		if _, err := control.Write(base); err != nil {
			t.Fatal(err)
		}
		if err := control.SetReadDeadline(time.Now().Add(500 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if _, err := control.Read(result[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal("valid HELLO did not await Admission", err)
		}
		if err := control.Close(); err != nil {
			t.Fatal(err)
		}
		budgetPath := filepath.Join(budgetRoot, "budget.json")
		beforeBudget, err := os.ReadFile(budgetPath)
		if err != nil {
			t.Fatal("original Hosting budget", err)
		}
		for _, fault := range []string{"recipient", "duty", "purpose", "state", "profile", "deadline"} {
			t.Run(fault, func(t *testing.T) {
				frame := bytes.Clone(base)
				switch fault {
				case "recipient":
					frame[16+128] ^= 1
				case "duty":
					frame[16+160+7]++
				case "purpose":
					frame[16+168] = 6
				case "state":
					frame[16+32] ^= 1
				case "profile":
					frame[16+96] ^= 1
				case "deadline":
					binary.BigEndian.PutUint64(frame[len(frame)-8:], uint64(member.NotAfter().Add(time.Second).Unix()))
				}
				// An invalid HELLO alone must be rejected before the receiver waits
				// for any token. The valid-HELLO control above proves that a correctly
				// encoded request does wait for the offer at this boundary.
				helloOnly := open(t)
				if _, err := helloOnly.Write(frame); err != nil {
					t.Fatal(err)
				}
				if err := helloOnly.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
					t.Fatal(err)
				}
				if _, err := helloOnly.Read(result[:]); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
					t.Fatal("invalid HELLO was accepted or awaited Admission", err)
				}
				if err := helloOnly.Close(); err != nil {
					t.Fatal(err)
				}
				conn := open(t)
				defer conn.Close()
				admit := make([]byte, 16, 16+355)
				copy(admit, "ARDP")
				binary.BigEndian.PutUint16(admit[4:6], 3)
				admit[6] = 2
				binary.BigEndian.PutUint32(admit[12:16], 355)
				admit = append(admit, 2)
				admit = append(admit, resultToken.Token...)
				frame = append(frame, admit...)
				if _, err := conn.Write(frame); err != nil {
					t.Fatal(err)
				}
				if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
					t.Fatal(err)
				}
				if _, err := conn.Read(result[:]); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
					t.Fatal("invalid HELLO was accepted or awaited Admission", err)
				}
				journal, err := os.ReadFile(journalPath)
				if err != nil || !bytes.Equal(before, journal) {
					t.Fatal("invalid HELLO changed spending journal", err)
				}
				budget, err := os.ReadFile(budgetPath)
				if err != nil || !bytes.Equal(beforeBudget, budget) {
					t.Fatal("invalid HELLO changed Hosting budget", err)
				}
			})
		}
		afterInvalid, err := os.ReadFile(journalPath)
		if err != nil || !bytes.Equal(before, afterInvalid) {
			t.Fatal("invalid HELLO changed spending journal", err)
		}
	}
	// The same genuine token must be accepted with the original HELLO. This
	// proves it was spendable and was not consumed by any invalid attempt.
	positive := open(t)
	admit := make([]byte, 16, 16+355)
	copy(admit, "ARDP")
	binary.BigEndian.PutUint16(admit[4:6], 3)
	admit[6] = 2
	binary.BigEndian.PutUint32(admit[12:16], 355)
	admit = append(admit, 2)
	admit = append(admit, resultToken.Token...)
	if err := exchangeParentWindow(positive, base); err != nil {
		t.Fatal("initial Forwarding offer", err)
	}
	if _, err := positive.Write(admit); err != nil {
		t.Fatal(err)
	}
	if err := positive.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var acceptance [21]byte
	if undercovered {
		_, err := io.ReadFull(positive, acceptance[:])
		if errors.Is(err, os.ErrDeadlineExceeded) || (err == nil && string(acceptance[:4]) == "ARDP" && acceptance[6] == 5 && acceptance[16] == 0) {
			t.Fatal("undercovered class was accepted or stalled", err, acceptance)
		}
		_ = positive.Close()
		if err := processfixture.Interrupt(peer.command); err != nil {
			t.Fatal(err)
		}
		waitErr := peer.command.Wait()
		peer.waited = true
		var exit *exec.ExitError
		if !errors.As(waitErr, &exit) || exit.ExitCode() != 130 {
			t.Fatal("receiver did not join", waitErr, peer.diagnostic.String())
		}
		after, err := os.ReadFile(journalPath)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("undercovered class changed spending journal", err)
		}
		budget, err := hosting.Open(budgetRoot)
		if err != nil {
			t.Fatal(err)
		}
		observation, observeErr := budget.Observe(t.Context())
		closeErr := budget.Close()
		if observeErr != nil || closeErr != nil || observation.ReservedBytes != 0 || observation.RemainingBytes < 32<<20 {
			t.Fatal("undercovered refusal retained a reservation or lacked capacity", observation, observeErr, closeErr)
		}
		return
	}
	if _, err := io.ReadFull(positive, acceptance[:]); err != nil || string(acceptance[:4]) != "ARDP" || acceptance[6] != 5 || acceptance[16] != 0 {
		t.Fatal("valid token was not accepted", err, acceptance[:16])
	}
	afterInitial, err := os.ReadFile(journalPath)
	if err != nil || bytes.Equal(before, afterInitial) {
		t.Fatal("accepted token did not change spending journal", err)
	}
	// Refill the same real Forwarding parent with a second genuine right. The
	// two ADMIT frames exercise the actual receiver's incremental reservation
	// and spending path, not a reconstructed receiving owner.
	refillAdmit := bytes.Clone(admit)
	copy(refillAdmit[17:], refillToken.Token)
	if _, err := positive.Write(refillAdmit); err != nil {
		t.Fatal("Forwarding refill", err)
	}
	if _, err := io.ReadFull(positive, acceptance[:]); err != nil || string(acceptance[:4]) != "ARDP" || acceptance[6] != 5 || acceptance[16] != 0 {
		t.Fatal("Forwarding refill was not accepted", err, acceptance[:16])
	}
	afterFirst, err := os.ReadFile(journalPath)
	if err != nil || bytes.Equal(afterInitial, afterFirst) {
		t.Fatal("refill did not durably spend a fresh right", err)
	}
	// The first parent now holds more than 32 MiB. Use a fresh parent so
	// only physical capacity can prevent the next otherwise eligible refill.
	if err := positive.Close(); err != nil {
		t.Fatal(err)
	}
	capacityHello := bytes.Clone(base)
	capacityHello[16+169] = 4
	capacityAdmit := bytes.Clone(admit)
	copy(capacityAdmit[17:], capacityToken.Token)
	positive = open(t)
	if err := exchangeParentWindow(positive, capacityHello); err != nil {
		t.Fatal(err)
	}
	if _, err := positive.Write(capacityAdmit); err != nil {
		t.Fatal(err)
	}
	if err := positive.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(positive, acceptance[:]); err != nil || string(acceptance[:4]) != "ARDP" || acceptance[6] != 5 || acceptance[16] != 0 {
		t.Fatal("capacity parent admission", err)
	}
	beforeBlocked, err := os.ReadFile(journalPath)
	if err != nil || bytes.Equal(afterFirst, beforeBlocked) {
		t.Fatal("capacity parent spend", err)
	}
	// Reserve the remaining host capacity through the real Hosting owner. A
	// subsequent refill must refuse before spending its still-valid right.
	budgetOwner, err := hosting.Open(budgetRoot)
	if err != nil {
		t.Fatal("open shared Hosting budget", err)
	}
	available, err := budgetOwner.Observe(t.Context())
	if err != nil || available.RemainingBytes <= 1501 {
		t.Fatal("observe refill capacity", available.RemainingBytes, err)
	}
	blocker, err := budgetOwner.Reserve(t.Context(), hosting.ReservationRequest{
		Work: hosting.Traffic{Tx: available.RemainingBytes - 1501}, Termination: hosting.Traffic{Tx: 1},
		WorkUntil: deadline, HoldUntil: deadline.Add(time.Second),
	})
	if err != nil {
		t.Fatal("reserve competing Hosting capacity", err)
	}
	blockedAdmit := bytes.Clone(admit)
	copy(blockedAdmit[17:], lostToken.Token)
	if _, err := positive.Write(blockedAdmit); err != nil {
		t.Fatal("capacity-limited refill", err)
	}
	if err := positive.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := positive.Read(acceptance[:]); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("capacity-limited refill accepted or stalled", err)
	}
	afterBlocked, err := os.ReadFile(journalPath)
	if err != nil || !bytes.Equal(beforeBlocked, afterBlocked) {
		t.Fatal("capacity refusal spent a fresh right", err)
	}
	if err := errors.Join(positive.Close(), blocker.ReleaseJoined(), budgetOwner.Close()); err != nil {
		t.Fatal("capacity refusal cleanup", err)
	}
	// Lose the second response after the receiver's commit marker is visible.
	// The client deliberately never reads the response; the joined restart and
	// replay below verify the retained spend rather than inferring an fsync.
	lostHello := bytes.Clone(base)
	lostHello[16+169] = 2
	lostAdmit := bytes.Clone(admit)
	copy(lostAdmit[17:], lostToken.Token)
	lost := open(t)
	if err := exchangeParentWindow(lost, lostHello); err != nil {
		t.Fatal("Forwarding offer before lost response", err)
	}
	if _, err := lost.Write(lostAdmit); err != nil {
		t.Fatal("lost-response presentation", err)
	}
	afterLost := waitForCommittedSpend(t, journalPath, afterBlocked, lostToken.Token, challenge.WindowStart)
	if err := lost.Close(); err != nil {
		t.Fatal("close after lost response", err)
	}
	// Open a second real Forwarding parent, then abandon its refill response
	// after its commit marker is visible.
	refillHello := bytes.Clone(base)
	refillHello[16+169] = 3
	secondAdmit := bytes.Clone(admit)
	copy(secondAdmit[17:], secondParentToken.Token)
	lostRefillAdmit := bytes.Clone(admit)
	copy(lostRefillAdmit[17:], lostRefillToken.Token)
	second := open(t)
	if err := exchangeParentWindow(second, refillHello); err != nil {
		t.Fatal("second Forwarding offer", err)
	}
	if _, err := second.Write(secondAdmit); err != nil {
		t.Fatal("second parent admission", err)
	}
	if err := second.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(second, acceptance[:]); err != nil || string(acceptance[:4]) != "ARDP" || acceptance[6] != 5 || acceptance[16] != 0 {
		t.Fatal("second parent admission refused", err)
	}
	beforeLostRefill, err := os.ReadFile(journalPath)
	if err != nil || bytes.Equal(afterLost, beforeLostRefill) {
		t.Fatal("second parent did not spend its initial right", err)
	}
	if _, err := second.Write(lostRefillAdmit); err != nil {
		t.Fatal("lost-response refill", err)
	}
	afterLostRefill := waitForCommittedSpend(t, journalPath, beforeLostRefill, lostRefillToken.Token, challenge.WindowStart)
	if clockLoss {
		stopClockOnce()
		if err := os.Remove(clock); err != nil {
			t.Fatal("remove receiver clock observation", err)
		}
	} else if err := processfixture.Interrupt(peer.command); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal("close after unread refill response", err)
	}
	joined := make(chan error, 1)
	go func() { joined <- peer.command.Wait() }()
	var waitErr error
	select {
	case waitErr = <-joined:
		peer.waited = true
	case <-time.After(3 * time.Second):
		_ = peer.command.Process.Kill()
		<-joined
		peer.waited = true
		t.Fatal("receiver did not join")
	}
	var exit *exec.ExitError
	expectedExit := 130
	if clockLoss {
		expectedExit = 1
	}
	if !errors.As(waitErr, &exit) || exit.ExitCode() != expectedExit {
		t.Fatal("receiver did not retain its terminal outcome", waitErr, peer.diagnostic.String())
	}
	var terminal map[string]string
	joinedReports := 0
	for _, line := range bytes.Split(peer.diagnostic.Bytes(), []byte{'\n'}) {
		var event map[string]string
		if json.Unmarshal(line, &event) == nil && event["operation"] == "route.receive" && event["phase"] == "joined" {
			terminal = event
			joinedReports++
		}
	}
	if joinedReports != 1 {
		t.Fatal("receiver did not report exactly one joined result", joinedReports, peer.diagnostic.String())
	}
	if clockLoss {
		if terminal["outcome"] != "failed" || terminal["stage"] != "terminal" {
			t.Fatal("receiver lost clock failure", terminal)
		}
		if err := os.WriteFile(clock, nil, 0600); err != nil {
			t.Fatal("restore receiver clock observation", err)
		}
		stopRestoredClock := networkinputs.RefreshObservedClock(t, clock)
		defer stopRestoredClock()
	} else if terminal["outcome"] != "canceled" {
		t.Fatal("receiver lost canceled result", terminal)
	}
	after, err := os.ReadFile(journalPath)
	if err != nil || !bytes.Equal(afterLostRefill, after) {
		t.Fatal("receiver shutdown changed spent rights", err)
	}
	// Reopen the same process roots and replay the exact accepted token. The
	// durable burn must refuse it without changing the retained journal.
	peer = startRouteBootstrapPeer(t, nodeBinary, receiverConfig)
	for _, packet := range [][]byte{append(bytes.Clone(base), admit...), append(bytes.Clone(base), refillAdmit...), append(bytes.Clone(lostHello), lostAdmit...), append(bytes.Clone(refillHello), secondAdmit...), append(bytes.Clone(refillHello), lostRefillAdmit...)} {
		replay := open(t)
		if err := exchangeParentWindow(replay, packet[:len(base)]); err != nil {
			t.Fatal("Forwarding offer before duplicate presentation", err)
		}
		if _, err := replay.Write(packet[len(base):]); err != nil {
			t.Fatal(err)
		}
		if err := replay.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := replay.Read(result[:]); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal("spent token was accepted or replay stalled", err)
		}
		if err := replay.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := processfixture.Interrupt(peer.command); err != nil {
		t.Fatal(err)
	}
	waitErr = peer.command.Wait()
	peer.waited = true
	if !errors.As(waitErr, &exit) || exit.ExitCode() != 130 {
		t.Fatal("reopened receiver did not join", waitErr, peer.diagnostic.String())
	}
	afterReplay, err := os.ReadFile(journalPath)
	if err != nil || !bytes.Equal(after, afterReplay) {
		t.Fatal("replay changed retained spending journal", err)
	}
	budget, err := hosting.Open(budgetRoot)
	if err != nil {
		t.Fatal(err)
	}
	observation, observeErr := budget.Observe(t.Context())
	closeErr = budget.Close()
	if observeErr != nil || closeErr != nil || observation.ReservedBytes != 0 {
		t.Fatal("invalid HELLO reserved capacity", observeErr, closeErr, observation.ReservedBytes)
	}
}

// waitForCommittedSpend observes one complete ARDSPN01 append: the original
// bytes followed by the expected token digest, window and commit byte of 1.
// The marker alone does not prove fsync completion; joined shutdown and replay
// check the retained spend after the actual receiver has stopped.
func waitForCommittedSpend(t *testing.T, path string, before, token []byte, window time.Time) []byte {
	t.Helper()
	const recordBytes = 32 + 8 + 1
	var expected [recordBytes]byte
	digest := sha256.Sum256(token)
	copy(expected[:32], digest[:])
	binary.BigEndian.PutUint64(expected[32:40], uint64(window.Unix()))
	expected[40] = 1
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		journal, err := os.ReadFile(path)
		if err != nil {
			t.Fatal("read spending journal", err)
		}
		if len(journal) < len(before) || len(journal) > len(before)+recordBytes || !bytes.Equal(journal[:len(before)], before) {
			t.Fatal("spending journal changed outside the expected append")
		}
		appendBytes := journal[len(before):]
		bodyLength := min(len(appendBytes), recordBytes-1)
		if !bytes.Equal(appendBytes[:bodyLength], expected[:bodyLength]) {
			t.Fatal("spending journal appended a different token or window")
		}
		if len(appendBytes) == recordBytes {
			switch appendBytes[recordBytes-1] {
			case 1:
				return journal
			case 0: // The first flush has not published the commit marker yet.
			default:
				t.Fatal("spending journal has an invalid commit marker")
			}
		}
		select {
		case <-timer.C:
			t.Fatal("spend commit marker did not become visible")
		case <-t.Context().Done():
			t.Fatal("waiting for spend commit marker", t.Context().Err())
		case <-ticker.C:
		}
	}
}

// TestRouteNodeBootstrapRestrictionsAndPendingLimit exercises the receiving
// process with authenticated Node TLS and independently encoded wire frames.
func TestRouteNodeBootstrapRestrictionsAndPendingLimit(t *testing.T) {
	binaryPath := buildNodeCommand(t)
	spec, issuerPlan, inventory := networkinputs.PrepareNetworkGenesis(t, processfixture.TempDir(t))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	spec.Nodes[1].Endpoint = listener.Addr().String()
	spec.Nodes[1].RoleDomain, spec.Nodes[1].Subrole = 1, 2
	listeners := make(map[[32]byte]func())
	certificates := make(map[[32]byte]tls.Certificate)
	processfixture.AddReceivingFixtureNode(t, &spec, listeners, certificates, spec.Nodes[1].Carrier, 13, 1, 1)
	bundle, err := networkfixture.BuildClosed(spec)
	if err != nil {
		t.Fatal("signed Node state", err)
	}
	networkinputs.PrepareIssuer(t, &issuerPlan, inventory, spec, bundle.Nodes[0], sha256.Sum256(bundle.Profile))
	clock, stopClock := networkinputs.StartObservedClock(t)
	defer stopClock()
	var authorityKey [32]byte
	copy(authorityKey[:], spec.Authority.Public().(ed25519.PublicKey))
	plan := networkinputs.SeedNetworkState(t, spec.NetworkID, authorityKey, bundle, clock)
	config, err := plan.Config()
	if err != nil {
		t.Fatal(err)
	}
	owner, err := state.OpenRetained(config)
	if err != nil {
		t.Fatal(err)
	}
	view, err := owner.CurrentRuntime()
	if err != nil {
		_ = owner.Close()
		t.Fatal(err)
	}
	member, err := view.Member(spec.Nodes[1].NodeID, view.ObservedAt())
	facts, now, factsErr := funding.NetworkFacts(view)
	closeErr := owner.Close()
	if err != nil || factsErr != nil || closeErr != nil {
		t.Fatal("Node authority", err, factsErr, closeErr)
	}
	certPath, keyPath := processfixture.WriteNativeCredential(t, processfixture.RoleCertificate(t, spec.Nodes[1].PrivateKey))
	spendRoot, budgetRoot := processfixture.TempDir(t), processfixture.ProcessBudgetWithCapacity(t, 256)
	receiver := map[string]any{"network": plan, "node_id": member.NodeID, "spend_root": spendRoot, "hosting_root": budgetRoot,
		"certificate": certPath, "private_key": keyPath, "work": hosting.Traffic{Tx: 16 << 20, Rx: 16 << 20},
		"termination": hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	peer := startRouteBootstrapPeer(t, binaryPath, processfixture.WriteConfig(t, receiver))
	spendPath := filepath.Join(spendRoot, "closed-token-spends")
	initialSpend, err := os.ReadFile(spendPath)
	if err != nil {
		t.Fatal("initial Admission history", err)
	}
	budgetPath := filepath.Join(budgetRoot, "budget.json")
	initialBudget, err := os.ReadFile(budgetPath)
	if err != nil {
		t.Fatal("initial Hosting budget", err)
	}
	seed := func() state.AuthorityDeclaration {
		t.Helper()
		return networkinputs.SeedNetworkState(t, spec.NetworkID, authorityKey, bundle, clock)
	}
	holder, closeHolder := processfixture.OpenConfiguredAdmissionConsole(t, binaryPath, "holder", map[string]any{"root": processfixture.TempDir(t), "network": seed(), "role": admission.AllocationUser})
	request := holder(processfixture.HolderCommand{Operation: "request", Maxima: [3]uint32{0, 2, 0}})
	if request.Outcome != "completed" {
		t.Fatal("holder request", request.Outcome)
	}
	permission := processfixture.FixturePermission(t, request.Request, facts, spec.Authority, now)
	if reply := holder(processfixture.HolderCommand{Operation: "import", Digest: request.Digest, Payload: permission}); reply.Outcome != "completed" {
		t.Fatal("holder permission", reply.Outcome)
	}
	challenge := token.ClosedTokenContext{NetworkID: facts.NetworkID, ProfileDigest: facts.Digest, IssuerNodeID: facts.IssuerNodeID,
		ReceiverNodeID: member.NodeID, ReceiverDutyGeneration: member.DutyGeneration, Class: 2, WindowStart: now.UTC().Truncate(time.Hour)}
	intent := stock.IssuanceIntent{Challenges: []token.ClosedTokenContext{challenge, challenge}, Selection: stock.ExchangeBinding{ID: [32]byte{53}, ProfileDigest: facts.Digest}, Bootstrap: true, Deadline: facts.NotAfter}
	batch := holder(processfixture.HolderCommand{Operation: "begin", Intent: intent})
	if batch.Outcome != "completed" {
		t.Fatal("holder batch", batch.Outcome)
	}
	issued := processfixture.RunAdmissionCommand(t, binaryPath, "issue-current", map[string]any{"plan": issuerPlan, "network": seed(), "batch": batch.Request, "kind": quota.Bootstrap})
	if issued.Outcome != "issued-offline" {
		t.Fatal("issuer result", issued.Outcome)
	}
	if reply := holder(processfixture.HolderCommand{Operation: "complete", Payload: issued.Response}); reply.Outcome != "completed" {
		t.Fatal("holder completion", reply.Outcome)
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13,
		NextProtos: []string{forwardingCreditALPN}, Certificates: []tls.Certificate{certificates[[32]byte{13}]},
		InsecureSkipVerify: true, // Verify the signed receiver key and certificate below.
		VerifyConnection: func(s tls.ConnectionState) error {
			if s.NegotiatedProtocol != forwardingCreditALPN || len(s.PeerCertificates) != 1 {
				return errors.New("Node TLS identity absent")
			}
			cert := s.PeerCertificates[0]
			key, ok := cert.PublicKey.(ed25519.PublicKey)
			if !ok || !bytes.Equal(key, member.PublicKey[:]) || time.Now().Before(cert.NotBefore) || time.Now().After(cert.NotAfter) {
				return errors.New("Node TLS key or validity differs from signed State")
			}
			return cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature)
		}}
	deadline := time.Now().Add(15 * time.Second).UTC().Truncate(time.Second)
	if facts.NotAfter.Before(deadline) {
		deadline = facts.NotAfter
	}
	var rights [2][]byte
	for i := range rights {
		presentation := stock.Presentation{NetworkID: facts.NetworkID, StateGeneration: facts.StateGeneration, StateDigest: facts.StateDigest,
			ProfileDigest: facts.Digest, RecipientNodeID: member.NodeID, RecipientDutyGeneration: member.DutyGeneration,
			ChannelNonce: [32]byte{byte(21 + i)}, Deadline: deadline}
		reply := holder(processfixture.HolderCommand{Operation: "take", Presentation: presentation, Class: 2})
		if reply.Outcome != "completed" || len(reply.Token) != 354 {
			t.Fatal("genuine Forward token", i, reply.Outcome, len(reply.Token))
		}
		rights[i] = reply.Token
		defer clear(rights[i])
	}
	closeHolder()
	hello := make([]byte, 16, 225)
	copy(hello, "ARDP")
	binary.BigEndian.PutUint16(hello[4:6], 3)
	hello[6] = 1
	binary.BigEndian.PutUint32(hello[12:16], 209)
	for _, value := range [][32]byte{facts.NetworkID, facts.StateGeneration, facts.StateDigest, facts.Digest, member.NodeID} {
		hello = append(hello, value[:]...)
	}
	hello = binary.BigEndian.AppendUint64(hello, member.DutyGeneration)
	hello = append(hello, 7, 1)
	hello = append(hello, make([]byte, 31)...)
	hello = binary.BigEndian.AppendUint64(hello, uint64(deadline.Unix()))
	// ACCEPT on lane zero, status zero, 64 KiB initial credit.
	wantAccept := [21]byte{'A', 'R', 'D', 'P', 0, 3, 5, 0, 0, 0, 0, 0, 0, 0, 0, 5, 0, 0, 1, 0, 0}
	// Each malformed OPEN retires its entire Carrier before allocation.
	// Use a fresh HELLO nonce and the same absolute bound for each control.
	openCarrier := func(nonce byte) *tls.Conn {
		t.Helper()
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", member.Endpoint, cfg)
		if err != nil {
			t.Fatal("authenticated Node TLS", err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		outer := bytes.Clone(hello)
		outer[16+169] = nonce
		if _, err := conn.Write(outer); err != nil {
			t.Fatal("Node HELLO", err)
		}
		var accepted [21]byte
		if _, err := io.ReadFull(conn, accepted[:]); err != nil || accepted != wantAccept {
			t.Fatal("Node HELLO was not accepted", err, accepted)
		}
		if err := exchangeParentWindow(conn, nil); err != nil {
			t.Fatal("Node Carrier edition", err)
		}
		return conn
	}
	open := append([]byte(nil), member.NodeID[:]...)
	open = binary.BigEndian.AppendUint64(open, member.DutyGeneration)
	open = append(open, 7)
	open = binary.BigEndian.AppendUint64(open, uint64(deadline.Unix()))
	openFrame := func(lane uint32, body []byte) []byte {
		frame := make([]byte, 16, 16+len(body))
		copy(frame, "ARDP")
		binary.BigEndian.PutUint16(frame[4:6], 3)
		frame[6] = 4
		binary.BigEndian.PutUint32(frame[8:12], lane)
		binary.BigEndian.PutUint32(frame[12:16], uint32(len(body)))
		return append(frame, body...)
	}
	for i, body := range [][]byte{open, append(bytes.Clone(open), 2)} {
		conn := openCarrier(byte(i + 1))
		if _, err := conn.Write(openFrame(1, body)); err != nil {
			t.Fatal("malformed Node OPEN", err)
		}
		var unexpected [1]byte
		if n, err := conn.Read(unexpected[:]); n != 0 || err != io.EOF {
			t.Fatal("invalid restriction did not terminate the Carrier without output", i, n, err)
		}
		if err := conn.Close(); err != nil {
			t.Fatal("rejected Node Carrier close", i, err)
		}
		spending, spendErr := os.ReadFile(spendPath)
		budget, budgetErr := os.ReadFile(budgetPath)
		if spendErr != nil || budgetErr != nil || !bytes.Equal(initialSpend, spending) || !bytes.Equal(initialBudget, budget) {
			t.Fatal("invalid restriction reached Admission or Hosting", i, spendErr, budgetErr)
		}
	}
	// Valid children share a third Carrier. The fifth restricted OPEN
	// must close only its own lane and leave ordinary Admission usable.
	conn := openCarrier(3)
	restricted := append(bytes.Clone(open), 1)
	if _, err := conn.Write(openFrame(1, restricted)); err != nil {
		t.Fatal("valid restricted Node OPEN", err)
	}
	budget, err := hosting.Open(budgetRoot)
	if err != nil {
		t.Fatal("observe pending Hosting", err)
	}
	end := time.Now().Add(3 * time.Second)
	var oneReservation uint64
	for {
		observation, err := budget.Observe(t.Context())
		if err != nil {
			_ = budget.Close()
			t.Fatal("observe pending Hosting", err)
		}
		if observation.ReservedBytes != 0 {
			oneReservation = observation.ReservedBytes
			break
		}
		if time.Now().After(end) {
			_ = budget.Close()
			t.Fatal("valid restricted OPEN did not reserve pending TLS work")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for lane := uint32(3); lane <= 7; lane += 2 {
		if _, err := conn.Write(openFrame(lane, restricted)); err != nil {
			_ = budget.Close()
			t.Fatal("pending restricted Node OPEN", lane, err)
		}
	}
	// Each admitted lane reserves Hosting in its own goroutine. Observe
	// all four live reservations before sending the fifth OPEN.
	wantReserved := 4 * oneReservation
	limit := time.Now().Add(3 * time.Second)
	for {
		observation, err := budget.Observe(t.Context())
		if err != nil || observation.ReservedBytes > wantReserved {
			_ = budget.Close()
			t.Fatalf("pending Hosting reservations: got %d, want at most %d: %v", observation.ReservedBytes, wantReserved, err)
		}
		if observation.ReservedBytes == wantReserved {
			break
		}
		if time.Now().After(limit) {
			_ = budget.Close()
			t.Fatalf("pending Hosting reservations did not reach %d: last observation %d", wantReserved, observation.ReservedBytes)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := conn.Write(openFrame(9, restricted)); err != nil {
		_ = budget.Close()
		t.Fatal("fifth restricted Node OPEN", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		_ = budget.Close()
		t.Fatal(err)
	}
	var refusal [17]byte
	wantRefusal := [17]byte{'A', 'R', 'D', 'P', 0, 3, 9, 0, 0, 0, 0, 9, 0, 0, 0, 1, 1}
	if _, err := io.ReadFull(conn, refusal[:]); err != nil || refusal != wantRefusal {
		_ = budget.Close()
		t.Fatal("fifth pending bootstrap did not receive lane refusal", err, refusal)
	}
	observation, observeErr := budget.Observe(t.Context())
	spending, spendErr := os.ReadFile(spendPath)
	if observeErr != nil || spendErr != nil || observation.ReservedBytes != wantReserved || !bytes.Equal(initialSpend, spending) {
		_ = budget.Close()
		t.Fatalf("pending bootstrap after refusal: Hosting bytes %d, want %d; Admission changed %t; errors: %v / %v",
			observation.ReservedBytes, wantReserved, !bytes.Equal(initialSpend, spending), observeErr, spendErr)
	}
	if err := budget.Close(); err != nil {
		t.Fatal("close Hosting observer", err)
	}
	roleConfig := cfg.Clone()
	roleConfig.Certificates = nil
	roleConfig.VerifyConnection = cfg.VerifyConnection
	openRole := func(id uint32, nonce byte, right []byte, ordinary bool) {
		t.Helper()
		lane := &e2eRouteWireLane{Conn: conn, id: id}
		secured := tls.Client(lane, roleConfig)
		if err := secured.HandshakeContext(t.Context()); err != nil {
			t.Fatal("role TLS", id, err)
		}
		inner := bytes.Clone(hello)
		inner[16+169] = nonce
		admit := make([]byte, 16, 16+355)
		copy(admit, "ARDP")
		binary.BigEndian.PutUint16(admit[4:6], 3)
		admit[6] = 2
		binary.BigEndian.PutUint32(admit[12:16], 355)
		admit = append(admit, 2)
		admit = append(admit, right...)
		if ordinary {
			if err := exchangeParentWindow(secured, inner); err != nil {
				t.Fatal("ordinary Forwarding window", err)
			}
		} else {
			admit = append(inner, admit...)
		}
		if _, err := secured.Write(admit); err != nil {
			t.Fatal("role ADMIT", id, err)
		}
		var answer [21]byte
		n, err := io.ReadFull(secured, answer[:])
		if !ordinary {
			// Require the actual lane CLOSE after the forbidden ADMIT.
			// A handshake error or EOF on the shared Carrier cannot prove it.
			if n != 0 || err != io.EOF || !lane.closed {
				t.Fatal("restricted Bootstrap child did not close before Admission", n, err)
			}
			return
		}
		if err != nil || answer != wantAccept {
			t.Fatal("ordinary sibling Admission", err, answer)
		}
	}
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	openRole(1, 21, rights[0], false)
	afterRestricted, err := os.ReadFile(spendPath)
	if err != nil || !bytes.Equal(initialSpend, afterRestricted) {
		t.Fatal("restricted Bootstrap spent a Forward token", err)
	}
	ordinary := append(bytes.Clone(open), 0)
	if _, err := conn.Write(openFrame(11, ordinary)); err != nil {
		t.Fatal("ordinary sibling OPEN", err)
	}
	openRole(11, 22, rights[1], true)
	afterOrdinary, err := os.ReadFile(spendPath)
	if err != nil || bytes.Equal(initialSpend, afterOrdinary) {
		t.Fatal("ordinary sibling did not durably spend its independent token", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal("Node Carrier close", err)
	}
	finishRouteJoinPeers(t, []*routeBootstrapPeer{peer}, []string{budgetRoot})
}

// e2eRouteWireLane transports one small TLS exchange through independently
// encoded ARDP BYTES frames. The real receiver owns all lane decisions.
type e2eRouteWireLane struct {
	net.Conn
	id      uint32
	pending []byte
	closed  bool
}

func (l *e2eRouteWireLane) Write(p []byte) (int, error) {
	total := 0
	for len(p) != 0 {
		n := min(len(p), 16<<10)
		frame := make([]byte, 16, 16+n)
		copy(frame, "ARDP")
		binary.BigEndian.PutUint16(frame[4:6], 3)
		frame[6] = 6
		binary.BigEndian.PutUint32(frame[8:12], l.id)
		binary.BigEndian.PutUint32(frame[12:16], uint32(n))
		frame = append(frame, p[:n]...)
		if _, err := l.Conn.Write(frame); err != nil {
			return total, err
		}
		total += n
		p = p[n:]
	}
	return total, nil
}

func (l *e2eRouteWireLane) Read(p []byte) (int, error) {
	for len(l.pending) == 0 {
		var header [16]byte
		if _, err := io.ReadFull(l.Conn, header[:]); err != nil {
			return 0, err
		}
		size := binary.BigEndian.Uint32(header[12:16])
		if string(header[:4]) != "ARDP" || binary.BigEndian.Uint16(header[4:6]) != 3 || header[7] != 0 || size > 16<<10 || binary.BigEndian.Uint32(header[8:12]) != l.id {
			return 0, errors.New("unexpected route lane frame")
		}
		body := make([]byte, size)
		if _, err := io.ReadFull(l.Conn, body); err != nil {
			return 0, err
		}
		switch header[6] {
		case 6:
			if size == 0 {
				return 0, errors.New("empty route lane BYTES")
			}
			l.pending = body
		case 7:
			if size != 4 || binary.BigEndian.Uint32(body) == 0 || binary.BigEndian.Uint32(body) > 64<<10 {
				return 0, errors.New("invalid route lane CREDIT")
			}
		case 9:
			if size != 1 || body[0] != 0 {
				return 0, errors.New("unexpected route lane CLOSE")
			}
			l.closed = true
			return 0, io.EOF
		default:
			return 0, errors.New("unexpected route lane frame kind")
		}
	}
	n := copy(p, l.pending)
	l.pending = l.pending[n:]
	return n, nil
}
