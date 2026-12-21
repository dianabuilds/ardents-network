//go:build join_limits && (linux || darwin)

package receive_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/allocation"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/session"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/node/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	epochnetwork "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	networkinputs "github.com/dianabuilds/ardents-network/tests/networkfixture"
)

// sJoinFixture supplies signed Network State, genuine keys and reserved
// loopback addresses for the ten receiving duties of one isolated S topology.
type sJoinFixture struct {
	signed       *networkinputs.SignedAdmission
	authority    funding.AdmissionAuthority
	profile      admission.AuthorityFacts
	releases     map[[32]byte]func()
	certificates map[[32]byte]tls.Certificate
}

func sJoinTempDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func sJoinReserveAddress(t *testing.T) (string, func()) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	var once sync.Once
	release := func() {
		once.Do(func() { _ = listener.Close() })
	}
	t.Cleanup(release)
	return address, release
}

func sJoinRoleCertificate(t *testing.T, key ed25519.PrivateKey) tls.Certificate {
	t.Helper()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	leaf, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{leaf}, PrivateKey: key}
}

func newSJoinFixture(t *testing.T) *sJoinFixture {
	t.Helper()
	releases := make(map[[32]byte]func())
	certificates := make(map[[32]byte]tls.Certificate)
	signed := networkinputs.OpenSignedAdmission(t, func(spec *epochnetwork.ClosedSpec) {
		carrier := spec.Nodes[0].Carrier
		spec.Nodes = spec.Nodes[:1]
		for idByte := byte(12); idByte <= 21; idByte++ {
			id := [32]byte{idByte}
			_, key, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { clear(key) })
			address, release := sJoinReserveAddress(t)
			releases[id] = release
			domain, subrole := byte(1), byte(1)
			switch {
			case idByte < 16:
				if idByte >= 14 {
					subrole = 2
				}
			case idByte < 20:
				domain = 3
				if idByte >= 18 {
					subrole = 2
				}
			default:
				domain, subrole = 2, 4
			}
			spec.Nodes = append(spec.Nodes, epochnetwork.ClosedNode{
				RecordSpec: epochnetwork.RecordSpec{
					NodeID: id, Generation: 9, ValidFrom: spec.NotBefore, ValidUntil: spec.NotAfter,
					Endpoint: address, Carrier: carrier, Capability: 2, Capacity: 1, PrivateKey: key,
				},
				RoleDomain: domain, Subrole: subrole,
			})
			certificates[id] = sJoinRoleCertificate(t, key)
		}
	})
	authority := funding.NetworkAdmissionAuthority(signed.State.CurrentRuntime, signed.State.Close, signed.State.CurrentRuntimeWitness)
	facts, _, err := authority.ObserveFacts()
	if err != nil {
		t.Fatal(err)
	}
	return &sJoinFixture{signed: signed, authority: authority, profile: facts, releases: releases, certificates: certificates}
}

func sJoinLoopbackInterface(t *testing.T) string {
	t.Helper()
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range interfaces {
		if candidate.Flags&net.FlagLoopback == 0 || candidate.Flags&net.FlagUp == 0 {
			continue
		}
		addresses, err := candidate.Addrs()
		if err != nil {
			t.Fatal(err)
		}
		for _, address := range addresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err == nil && ip.Equal(net.IPv4(127, 0, 0, 1)) {
				return candidate.Name
			}
		}
	}
	t.Fatal("loopback interface unavailable")
	return ""
}

func sJoinBudget(t *testing.T, capacity uint64) string {
	t.Helper()
	root := filepath.Join(sJoinTempDir(t), "budget")
	start := time.Now().UTC().Truncate(time.Hour)
	if err := hosting.Initialize(root, hosting.Policy{
		Provider: "Isolated JOIN test", Start: start, End: start.Add(2 * time.Hour),
		Unit: "MiB", Quantity: capacity, Directions: "tx+rx",
		Interfaces: []string{sJoinLoopbackInterface(t)}, LowWatermarkBytes: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	return root
}

func sJoinCredentialFiles(t *testing.T, certificate tls.Certificate) (string, string) {
	t.Helper()
	root := sJoinTempDir(t)
	certificatePath := filepath.Join(root, "certificate")
	privateKeyPath := filepath.Join(root, "key")
	if err := os.WriteFile(certificatePath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}), 0600); err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	if err := os.WriteFile(privateKeyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0600); err != nil {
		t.Fatal(err)
	}
	return certificatePath, privateKeyPath
}

func (f *sJoinFixture) nodeAuthority(t *testing.T, id [32]byte) role.Authority {
	t.Helper()
	view, err := f.signed.State.CurrentRuntime()
	if err != nil {
		t.Fatal(err)
	}
	duty, err := view.RetainDuty(id, view.ObservedAt())
	if err != nil {
		t.Fatal(err)
	}
	return role.Authority{Current: f.signed.State.CurrentRuntime, Duty: duty, Profile: view.ProfileBinding()}
}

// startSJoinNodes starts the actual Node role compositions on loopback TCP:
// Forwarding duties 12..19 and Rendezvous JOIN duties 20..21.
func startSJoinNodes(t *testing.T, f *sJoinFixture, work hosting.Traffic) {
	t.Helper()
	for idByte := byte(12); idByte <= 21; idByte++ {
		id := [32]byte{idByte}
		authority := f.nodeAuthority(t, id)
		root := sJoinTempDir(t)
		for _, directory := range []string{"participation", "spend"} {
			if err := os.Mkdir(filepath.Join(root, directory), 0700); err != nil {
				t.Fatal(err)
			}
		}
		certificatePath, privateKeyPath := sJoinCredentialFiles(t, f.certificates[id])
		budgetRoot := sJoinBudget(t, 1024)
		release, ok := f.releases[id]
		if !ok {
			t.Fatal("JOIN node address reservation absent")
		}
		release()
		if idByte <= 19 {
			handle, err := runtime.ListenForwarding(t.Context(), runtime.ForwardingConfig{
				Authority: authority, ParticipationRoot: filepath.Join(root, "participation"),
				SpendRoot: filepath.Join(root, "spend"), HostingRoot: budgetRoot,
				Certificate: certificatePath, PrivateKey: privateKeyPath,
				Work: work, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10},
			})
			if err != nil {
				if first, owner := runtime.StartupFailure(err); first != nil {
					t.Fatalf("start Forwarding duty %d: %v (%s %+v cause=%v)", idByte, err, owner, *first, errors.Unwrap(err))
				}
				t.Fatalf("start Forwarding duty %d: %v cause=%v", idByte, err, errors.Unwrap(err))
			}
			t.Cleanup(func() {
				if err := handle.Close(); err != nil && !errors.Is(err, context.Canceled) {
					t.Error("Forwarding close:", idByte, err)
				}
			})
			continue
		}
		handle, err := runtime.ListenJoin(t.Context(), runtime.JoinConfig{
			Authority: authority, ParticipationRoot: filepath.Join(root, "participation"),
			SpendRoot: filepath.Join(root, "spend"), HostingRoot: budgetRoot,
			Certificate: certificatePath, PrivateKey: privateKeyPath,
			Work: hosting.Traffic{Tx: 16 << 20, Rx: 16 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10},
		})
		if err != nil {
			t.Fatalf("start Join duty %d: %v", idByte, err)
		}
		t.Cleanup(func() {
			if err := handle.Close(); err != nil && !errors.Is(err, context.Canceled) {
				t.Error("Join close:", idByte, err)
			}
		})
	}
}

// sJoinStock prepares one genuine principal's blinded class-2 grant with
// perReceiver tokens for every receiving duty 12..21.
func sJoinStock(t *testing.T, f *sJoinFixture, allocationRole admission.AllocationRole, perReceiver int) *stock.Owner {
	t.Helper()
	if allocationRole != admission.AllocationUser && allocationRole != admission.AllocationPublisher {
		t.Fatal("JOIN principal role unavailable")
	}
	root := sJoinTempDir(t)
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	holder, err := stock.Open(root, allocationRole, f.authority.ObserveFacts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := holder.Close(); err != nil {
			t.Error(err)
		}
	})
	maxima := [3]uint32{0, uint32(10 * perReceiver), 0}
	raw, digest, err := holder.Request(maxima)
	if err != nil {
		t.Fatal(err)
	}
	request, err := allocation.Prepare(raw, f.profile.NetworkID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	decision, err := request.Decide(nil, f.profile.IssuanceAuthorityKey, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(sJoinTempDir(t), "allocation")
	if err := os.WriteFile(journal, decision.Journal(), 0600); err != nil {
		t.Fatal(err)
	}
	committed, err := os.ReadFile(journal)
	if err != nil || !bytes.Equal(committed, decision.Journal()) {
		t.Fatal("JOIN allocation durable readback", err)
	}
	permission := decision.Permission()
	copy(permission.Signature[:], ed25519.Sign(f.signed.Spec.Authority, admission.PermissionTranscript(permission)))
	encoded, err := admission.EncodePermission(permission)
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Import(digest, encoded); err != nil {
		t.Fatal(err)
	}
	if status := holder.Status(); !status.Accepted || status.Remaining != maxima {
		t.Fatalf("JOIN allocation maxima changed: %+v", status)
	}
	view, err := f.signed.State.CurrentRuntime()
	if err != nil {
		t.Fatal(err)
	}
	var challenges []token.ClosedTokenContext
	for idByte := byte(12); idByte <= 21; idByte++ {
		id := [32]byte{idByte}
		member, err := view.Member(id, view.ObservedAt())
		if err != nil {
			t.Fatal(err)
		}
		for range perReceiver {
			challenges = append(challenges, token.ClosedTokenContext{
				NetworkID: f.profile.NetworkID, ProfileDigest: f.profile.Digest,
				IssuerNodeID: f.profile.IssuerNodeID, ReceiverNodeID: id,
				ReceiverDutyGeneration: member.DutyGeneration, Class: 2,
				WindowStart: time.Now().UTC().Truncate(time.Hour),
			})
		}
	}
	attempt, err := holder.Begin(stock.IssuanceIntent{
		Challenges: challenges,
		Selection:  stock.ExchangeBinding{ID: [32]byte{31, byte(allocationRole)}, ProfileDigest: f.profile.Digest},
		Bootstrap:  true, Deadline: f.profile.NotAfter,
	})
	if err != nil {
		t.Fatal(err)
	}
	batch, _, err := attempt.Request()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := admission.DecodeClosedTokenBatch(batch)
	if err != nil || decoded.Class != 2 || len(decoded.BlindedRequests) != len(challenges) {
		t.Fatal("JOIN blinded batch class/count", err)
	}
	issued := issuer.IssueCurrent(t.Context(), f.signed.Plan, batch, quota.Bootstrap, f.signed.ObserveIssuer)
	if issued.Outcome != "issued-offline" {
		t.Fatal(issued)
	}
	response, err := admission.DecodeClosedTokenBatchResult(issued.Response)
	if err != nil || response.Status != admission.ClosedTokenIssued || len(response.Signatures) != len(challenges) {
		t.Fatal("JOIN blind issuance result class/count", err)
	}
	if err := attempt.Complete(issued.Response, nil); err != nil {
		t.Fatal(err)
	}
	if status := holder.Status(); !status.Accepted || status.Pending || status.Busy || status.Closed || status.Remaining != [3]uint32{} || status.BootstrapRemaining != 1 {
		t.Fatalf("JOIN stock did not complete exactly one batch: %+v", status)
	}
	return holder
}

// runSJoinLoopbackTransfer opens two genuine holders through the Forwarding
// duties, pairs them at the Rendezvous JOIN composition, spends class-2 Stock
// through receiving Admission, exchanges protected bytes in both directions
// and closes every original owner.
func runSJoinLoopbackTransfer(t *testing.T, payloadLen, perReceiver int, work hosting.Traffic, planLifetime, intentLifetime, ioLifetime time.Duration) {
	t.Helper()
	f := newSJoinFixture(t)
	startSJoinNodes(t, f, work)
	ctx, cancel := context.WithTimeout(t.Context(), planLifetime+20*time.Second)
	defer cancel()
	planDeadline := time.Now().Add(planLifetime).UTC().Truncate(time.Second)
	var contexts [2]session.JoinContext
	var prefixes [2]session.Prefix
	for side, allocationRole := range []admission.AllocationRole{admission.AllocationUser, admission.AllocationPublisher} {
		domain := uint8(1)
		if side == 1 {
			domain = 3
		}
		holder := sJoinStock(t, f, allocationRole, perReceiver)
		root := sJoinTempDir(t)
		plan := funding.Plan{
			EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"),
			SourceInteriorRoot: filepath.Join(root, "source-interior"), HostingRoot: sJoinBudget(t, 2048),
			Domain: domain, Deadline: planDeadline,
			Work: work, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10},
		}
		authority := funding.Observe(f.authority.Current, f.authority.Witness, f.authority.Presentation)
		var err error
		contexts[side], err = session.OpenJoinContext(ctx, plan, authority, holder)
		if err != nil {
			t.Fatalf("holder %d JOIN context: %v", side, err)
		}
		prefixes[side], err = contexts[side].Open(ctx)
		if err != nil {
			t.Fatalf("holder %d JOIN Prefix: %v", side, err)
		}
	}
	defer func() {
		for i := range prefixes {
			if err := prefixes[i].Close(); err != nil {
				t.Error("close Prefix", i, err)
			}
		}
		for i := range contexts {
			if err := contexts[i].Close(); err != nil {
				t.Error("close JOIN context", i, err)
			}
		}
	}()
	recipient, err := prefixes[0].Recipient(0)
	if err != nil {
		t.Fatal("rendezvous recipient", err)
	}
	intentDeadline := time.Now().Add(intentLifetime).UTC().Truncate(time.Second)
	if recipient.NotAfter.Before(intentDeadline) {
		intentDeadline = recipient.NotAfter
	}
	intent := session.JoinIntent{
		Node: recipient.Node, Generation: recipient.Generation,
		Deadline: intentDeadline, SetupDeadline: time.Now().Add(15 * time.Second).UTC().Truncate(time.Second),
	}
	if !intent.SetupDeadline.Before(intent.Deadline) {
		intent.SetupDeadline = intent.Deadline
	}
	if _, err := rand.Read(intent.Secret[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(intent.Context[:]); err != nil {
		t.Fatal(err)
	}
	defer clear(intent.Secret[:])
	defer clear(intent.Context[:])
	type openedJoin struct {
		side   int
		stream net.Conn
		err    error
	}
	opened := make(chan openedJoin, 2)
	joinCtx, joinCancel := context.WithTimeout(ctx, planLifetime)
	defer joinCancel()
	for side := range prefixes {
		go func(side int) {
			stream, err := prefixes[side].Join(joinCtx, intent)
			opened <- openedJoin{side: side, stream: stream, err: err}
		}(side)
	}
	var streams [2]net.Conn
	var joinedErrors []error
	for range 2 {
		select {
		case result := <-opened:
			if result.err != nil {
				joinedErrors = append(joinedErrors, errors.Join(fmt.Errorf("side %d", result.side), result.err))
				continue
			}
			streams[result.side] = result.stream
		case <-joinCtx.Done():
			joinedErrors = append(joinedErrors, joinCtx.Err())
		}
	}
	if len(joinedErrors) != 0 {
		t.Fatalf("paired JOIN failed: %v", errors.Join(joinedErrors...))
	}
	defer func() {
		for side, stream := range streams {
			if err := stream.Close(); err != nil {
				t.Error("close JOIN stream", side, err)
			}
		}
	}()
	for side, stream := range streams {
		binding, ok := stream.(interface {
			CheckSourceBinding([32]byte, [32]byte, time.Time, time.Time) error
			CheckResponderBinding([32]byte, [32]byte, time.Time, time.Time) error
		})
		if !ok {
			t.Fatal("JOIN lacks original binding", side)
		}
		check, opposite := binding.CheckSourceBinding, binding.CheckResponderBinding
		if side == 1 {
			check, opposite = opposite, check
		}
		digest := sha256.Sum256(intent.Secret[:])
		if err := check(digest, intent.Context, intent.Deadline, intent.SetupDeadline); err != nil {
			t.Fatal("original binding", side, err)
		}
		if err := opposite(digest, intent.Context, intent.Deadline, intent.SetupDeadline); err == nil {
			t.Fatal("opposite role accepted JOIN", side)
		}
		if err := stream.SetDeadline(time.Now().Add(ioLifetime)); err != nil {
			t.Fatal("JOIN stream deadline", side, err)
		}
	}
	payload := [2][]byte{
		bytes.Repeat([]byte{0xA1}, payloadLen),
		bytes.Repeat([]byte{0xB2}, payloadLen),
	}
	var workers sync.WaitGroup
	transferErrors := make([]error, 2)
	for side := range streams {
		peer := 1 - side
		workers.Add(1)
		go func(side int) {
			defer workers.Done()
			received := make([]byte, len(payload[peer]))
			readDone := make(chan error, 1)
			go func() {
				_, err := io.ReadFull(streams[side], received)
				readDone <- err
			}()
			if _, err := streams[side].Write(payload[side]); err != nil {
				transferErrors[side] = errors.Join(errors.New("write"), err)
				<-readDone
				return
			}
			if err := <-readDone; err != nil {
				transferErrors[side] = errors.Join(errors.New("read"), err)
				return
			}
			if !bytes.Equal(received, payload[peer]) {
				transferErrors[side] = errors.New("JOIN byte oracle mismatch")
			}
		}(side)
	}
	workers.Wait()
	for side, err := range transferErrors {
		if err != nil {
			t.Fatalf("JOIN transfer side %d: %v", side, err)
		}
	}
	for side, stream := range streams {
		if err := stream.SetDeadline(time.Time{}); err != nil {
			t.Fatal("clear JOIN stream deadline", side, err)
		}
	}
	if err := ctx.Err(); err != nil {
		t.Fatal(err)
	}
}

// TestSJoinLoopbackTransfer is the first complete isolated S exchange: both
// holders exchange a small payload in both directions over the genuine
// Forwarding, Rendezvous, Admission, Stock and Hosting compositions.
func TestSJoinLoopbackTransfer(t *testing.T) {
	runSJoinLoopbackTransfer(t, 96<<10, 1, hosting.Traffic{Tx: 16 << 20, Rx: 16 << 20}, 45*time.Second, 30*time.Second, 20*time.Second)
}

// TestSJoinSustainedRefill carries more than 48 MiB through each side so the
// dedicated JOIN account and both enclosing Forwarding parents cross several
// 16 MiB low-water thresholds and complete multiple paid ADMIT/ACCEPT refills.
func TestSJoinSustainedRefill(t *testing.T) {
	runSJoinLoopbackTransfer(t, 26<<20, 3, hosting.Traffic{Tx: 64 << 20, Rx: 64 << 20}, 150*time.Second, 120*time.Second, 100*time.Second)
}
