//go:build linux && document_worker_installed

package endpoint_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	endpointpublisher "github.com/dianabuilds/ardents-network/internal/domain/endpoint/publisher"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/session"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	nodeadmission "github.com/dianabuilds/ardents-network/internal/domain/node/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/publication"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/instance"
	"github.com/dianabuilds/ardents-network/internal/domain/reachability"
	descriptorstore "github.com/dianabuilds/ardents-network/internal/domain/reachability/store"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/capsule"
	"github.com/dianabuilds/ardents-network/internal/domain/route/introduction"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	networkinputs "github.com/dianabuilds/ardents-network/tests/networkfixture"
)

// Runs inside the original installed non-root Endpoint MainPID. Production
// console composition launches the actual selected snapshot worker and uses
// genuine signed Network, Stock, receiving Admission, Hosting and Store owners.
// Authority approval and blind issuance are independently encoded fixture
// inputs; neither supplies a qualified operation or successful transport ACK.
func runInstalledPublisher(t *testing.T, carrier transport.CarrierProfile) {
	f, reservations, certificates := installedPublisherNetwork(t, carrier)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	plan, target := installedPublisherInstance(t, f.profile.NetworkID)
	storeRoot := t.TempDir()
	store, err := descriptorstore.Open(descriptorstore.Config{Root: storeRoot, Network: f.profile.NetworkID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	servers := installedPublisherReceivers(t, f, reservations, certificates, store)
	clock, joinClock := networkinputs.StartObservedClock(t)
	defer joinClock()
	var authority [32]byte
	copy(authority[:], f.spec.Authority.Public().(ed25519.PublicKey))
	network := state.AuthorityDeclaration{Root: filepath.Join(t.TempDir(), "network"), NetworkID: f.profile.NetworkID, Authorities: [][32]byte{authority}, Threshold: 1, ProfileAuthority: authority, ClockObservationFile: clock}
	config, err := network.Config()
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := networkfixture.BuildClosed(f.spec)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	_, err = seed.AcceptEpoch(ctx, bundle.Epoch.Raw, bundle.Epoch.Inputs, bundle.Epoch.Materials)
	if err == nil {
		_, err = seed.AcceptClosedProfile(bundle.Profile)
	}
	if err := errors.Join(err, seed.Close()); err != nil {
		t.Fatal(err)
	}
	local := t.TempDir()
	routePlan := funding.Declaration{EntryRoot: filepath.Join(local, "entry"), InteriorRoot: filepath.Join(local, "introduction"), SourceInteriorRoot: filepath.Join(local, "source"), ResponderInteriorRoot: filepath.Join(local, "responder"), HostingRoot: processfixture.ProcessBudget(t), Domain: 4, Deadline: time.Now().Add(40 * time.Second).UTC().Truncate(time.Second), Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
	snapshot := filepath.Join(local, "snapshot.txt")
	if err := os.WriteFile(snapshot, []byte("genuine Publisher selected snapshot\n"), 0600); err != nil {
		t.Fatal(err)
	}
	route := routePlan.Plan()
	publisherInput := plan
	executionPlan := session.ExecutionHolderPlan{Generation: [32]byte{31}, Principal: [32]byte{32}, Snapshot: snapshot,
		Holder: session.LocalHolderPlan{Root: t.TempDir(), Network: &network, Role: admission.AllocationPublisher,
			Options: session.Config{Route: &route, Publication: &publisherInput}}}
	input, sendInput := io.Pipe()
	readOutput, output := io.Pipe()
	var diagnostics bytes.Buffer
	finished := make(chan int, 1)
	go func() {
		defer input.Close()
		defer output.Close()
		finished <- session.RunExecutionHolder(ctx, executionPlan, input, output, &diagnostics, true)
	}()
	joined := false
	t.Cleanup(func() {
		cancel()
		_ = sendInput.Close()
		_ = readOutput.Close()
		if !joined {
			<-finished
		}
		if t.Failed() {
			t.Log(diagnostics.String())
		}
	})
	encoder, replies := json.NewEncoder(sendInput), bufio.NewReader(readOutput)
	send := func(command any) localAdmissionReply {
		t.Helper()
		if err := encoder.Encode(command); err != nil {
			t.Fatal(err)
		}
		var result localAdmissionReply
		if err := processfixture.ReadConsoleReply(replies, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	installedPublisherStock(t, f, send)
	completed := func(operation string) localAdmissionReply {
		t.Helper()
		result := send(holderCommand{Operation: operation})
		if result.Outcome != "completed" {
			t.Fatalf("Publisher %s refused: %+v", operation, result)
		}
		return result
	}
	completed("publication-open")
	if result := send(holderCommand{Operation: "publication-link"}); result.Outcome != "refused" || result.Link != "" {
		t.Fatal("pending Publisher supplied Link")
	}
	expectedLink, err := publication.TargetLink(f.profile.NetworkID, target)
	if err != nil {
		t.Fatal(err)
	}
	if result := completed("publication-publish"); result.Link != expectedLink {
		t.Fatal("actual ACK returned foreign Link")
	}
	first, outcome, err := store.Lookup(target, f.profile.Digest, time.Now())
	if err != nil || outcome != reachability.Accepted {
		t.Fatal("actual receiving Store lacks acknowledged Descriptor", outcome, err)
	}
	firstProof, err := reachability.Verify(first, target, f.profile.NetworkID, f.profile.Digest, time.Now())
	if err != nil || firstProof.Introduction.Node != [32]byte{25} || firstProof.Introduction.Revision != 1 {
		t.Fatal("genuine registration Descriptor binding", err)
	}
	if !t.Run("delivery", func(t *testing.T) { installedPublisherDelivery(t, f, firstProof) }) {
		t.Fatal("genuine Publisher delivery failed")
	}
	if result := completed("publication-publish"); result.Link != expectedLink {
		t.Fatal("exact retry changed Link")
	}
	again, _, err := store.Lookup(target, f.profile.Digest, time.Now())
	if err != nil || !bytes.Equal(first, again) {
		t.Fatal("exact retry changed signed recipient bytes", err)
	}
	if result := completed("publication-refresh"); result.Link != expectedLink {
		t.Fatal("refresh changed destination")
	}
	second, outcome, err := store.Lookup(target, f.profile.Digest, time.Now())
	if err != nil || outcome != reachability.Accepted {
		t.Fatal("replacement lacks genuine Store commit", err)
	}
	secondProof, err := reachability.Verify(second, target, f.profile.NetworkID, f.profile.Digest, time.Now())
	if err != nil || secondProof.Introduction.Revision != 2 || secondProof.Introduction.Slot == firstProof.Introduction.Slot || secondProof.Introduction.RecipientKey == firstProof.Introduction.RecipientKey || secondProof.PublicationDigest != firstProof.PublicationDigest {
		t.Fatal("replacement did not retain Publication with fresh slot/key", err)
	}
	if result := send(holderCommand{Operation: "publication-refresh"}); result.Outcome != "refused" {
		t.Fatal("retained predecessor admitted third recipient")
	}
	completed("publication-withdraw")
	if result := send(holderCommand{Operation: "publication-link"}); result.Outcome != "refused" || result.Link != "" {
		t.Fatal("withdrawn Publisher retained accepting Link")
	}
	completed("close")
	_ = sendInput.Close()
	select {
	case code := <-finished:
		joined = true
		if code != 0 {
			t.Fatalf("joined Publisher exit %d: %s", code, diagnostics.String())
		}
	case <-ctx.Done():
		t.Fatal("Publisher did not join original worker", ctx.Err())
	}
	for _, server := range servers {
		if err := server.Close(); err != nil {
			t.Fatal("actual receiver join", err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := descriptorstore.Open(descriptorstore.Config{Root: storeRoot, Network: f.profile.NetworkID})
	if err != nil {
		t.Fatal(err)
	}
	retained, outcome, lookupErr := reopened.Lookup(target, f.profile.Digest, time.Now())
	if err := errors.Join(lookupErr, reopened.Close()); err != nil || outcome != reachability.Accepted || !bytes.Equal(retained, second) {
		t.Fatal("independently reopened Store lost actual committed proof", err)
	}
	private, err := instance.Open(t.Context(), plan.InstanceRoot)
	if err != nil {
		t.Fatal(err)
	}
	_, unavailable := private.Credential(t.Context())
	if err := private.Close(); err != nil || !errors.Is(unavailable, instance.ErrSuccessorRequired) {
		t.Fatal("consumed Instance restart revived authority", unavailable, err)
	}
}

// The actual snapshot-console Publisher consumes the delivery itself. This
// independent Source owns separate permission, Stock, selections and Hosting;
// verified Store bytes supply the recipient key, never an accepting callback.
func installedPublisherDelivery(t *testing.T, f *networkAdmissionFixture, proof reachability.Descriptor) {
	source := installedPublisherDeliverySource(t, f, f.authority)
	// Join before this subtest returns and Go cancels its original Context.
	// Post-cancellation Cleanup cannot require graceful physical retirement.
	defer func() {
		if err := source.Close(); err != nil {
			t.Error("Source physical join", err)
		}
	}()
	installedPublisherDeliveryReplay(t, f, proof, source)
}

// Each independent Source consumes its own unchanged two bootstrap batches and
// finite User allocation. The caller owns physical Close before Context ends.
func installedPublisherDeliverySource(t *testing.T, f *networkAdmissionFixture, authority admissionAuthority) session.Prefix {
	holder := routePermissionStock(t, f, admission.AllocationUser, [3]uint32{4, 4, 0})
	challenge := func(id byte, class uint8) token.ClosedTokenContext {
		return token.ClosedTokenContext{NetworkID: f.profile.NetworkID, ProfileDigest: f.profile.Digest,
			IssuerNodeID: f.profile.IssuerNodeID, ReceiverNodeID: [32]byte{id}, ReceiverDutyGeneration: 9,
			Class: class, WindowStart: time.Now().UTC().Truncate(time.Hour)}
	}
	var forwards []token.ClosedTokenContext
	for _, id := range []byte{12, 13, 14, 15} {
		forwards = append(forwards, challenge(id, 2))
	}
	for i, challenges := range [][]token.ClosedTokenContext{forwards, {challenge(25, 1), challenge(25, 1), challenge(25, 1), challenge(25, 1)}} {
		attempt, err := holder.Begin(stock.IssuanceIntent{Challenges: challenges,
			Selection: stock.ExchangeBinding{ID: [32]byte{byte(80 + i)}, ProfileDigest: f.profile.Digest},
			Bootstrap: true, Deadline: f.profile.NotAfter})
		if err != nil {
			t.Fatal(err)
		}
		raw, _, err := attempt.Request()
		if err != nil {
			t.Fatal(err)
		}
		// Offline fixture issuance grants finite tokens, not network or Service
		// acceptance. The original two bounded bootstrap batches are unchanged.
		issued := issuer.IssueCurrent(t.Context(), f.plan, raw, quota.Bootstrap, func() (admission.AuthorityFacts, time.Time, error) {
			return f.authority.Issuer(f.plan.KeyBinding.Signer)
		})
		if issued.Outcome != "issued-offline" {
			t.Fatal("Source fixture issuance", issued.Outcome)
		}
		if err := attempt.Complete(issued.Response, nil); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	plan := funding.Declaration{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "source"),
		HostingRoot: processfixture.ProcessBudget(t), Domain: 1, Deadline: time.Now().Add(30 * time.Second).UTC().Truncate(time.Second),
		Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
	source, err := session.OpenPrefix(t.Context(), plan.Plan(), fundingAuthority(authority), holder)
	if err != nil {
		t.Fatal("independent Source opening", err)
	}
	return source
}

// One genuine successful RESULT/CLOSE supplies the private-history oracle for
// later original worker loss. Source owns separate unchanged finite permission;
// this helper never calls a private commit or returns a readiness substitute.
func installedPublisherAcceptedNonce(t *testing.T, f *networkAdmissionFixture, proof reachability.Descriptor) [32]byte {
	return installedPublisherSubmitNonce(t, f, proof, true)
}

func installedPublisherSubmitNonce(t *testing.T, f *networkAdmissionFixture, proof reachability.Descriptor, accepting bool) [32]byte {
	t.Helper()
	source := installedPublisherDeliverySource(t, f, f.authority)
	defer func() {
		if err := source.Close(); err != nil {
			t.Error("independent accepted-nonce Source physical join", err)
		}
	}()
	view, err := f.current()
	if err != nil {
		t.Fatal(err)
	}
	rendezvous, err := view.RetainDuty([32]byte{41}, view.ObservedAt())
	if err != nil {
		t.Fatal(err)
	}
	intro, err := view.RetainDuty(proof.Introduction.Node, view.ObservedAt())
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(8 * time.Second).UTC().Truncate(time.Second)
	header := capsule.Header{Slot: proof.Introduction.Slot, Revision: proof.Introduction.Revision, Expiry: expiry}
	request := capsule.Request{Network: proof.Network, Target: proof.Target, PublicationDigest: proof.PublicationDigest,
		Revision: proof.Introduction.Revision, RendezvousNode: rendezvous.NodeID, RendezvousDutyGeneration: rendezvous.RecordGeneration,
		ProfileDigest: proof.ProfileDigest, AttachmentGeneration: 1, Deadline: expiry,
		WorkSafetyNotAfter: expiry.Unix(), WorkSafetyMaximum: expiry.Unix(), NoNewRecoveryAfter: expiry.Unix()}
	for _, secret := range []*[32]byte{&header.DeliveryNonce, &request.JoinSecret, &request.HandshakeContext, &request.ConnectionNonce, &request.InitiatorBinding} {
		if _, err := rand.Read(secret[:]); err != nil {
			t.Fatal(err)
		}
	}
	// Independent canonical plaintext feeds the real Source preparation path.
	raw := make([]byte, 0, 344)
	for _, field := range [][32]byte{request.Network, request.Target, request.PublicationDigest} {
		raw = append(raw, field[:]...)
	}
	raw = binary.BigEndian.AppendUint64(raw, request.Revision)
	raw = append(raw, request.RendezvousNode[:]...)
	raw = binary.BigEndian.AppendUint64(raw, request.RendezvousDutyGeneration)
	for _, field := range [][32]byte{request.JoinSecret, request.HandshakeContext, request.ProfileDigest, request.ConnectionNonce} {
		raw = append(raw, field[:]...)
	}
	raw = binary.BigEndian.AppendUint64(raw, request.AttachmentGeneration)
	raw = binary.BigEndian.AppendUint64(raw, uint64(request.Deadline.Unix()))
	raw = append(raw, request.InitiatorBinding[:]...)
	for _, bound := range []int64{request.WorkSafetyNotAfter, request.WorkSafetyMaximum, request.NoNewRecoveryAfter} {
		raw = binary.BigEndian.AppendUint64(raw, uint64(bound))
	}
	defer clear(raw)
	digest, err := request.Digest()
	if err != nil || sha256.Sum256(raw) != digest {
		t.Fatal("independent request bytes differ", err)
	}
	err = source.SealSubmitCapsule(t.Context(), session.Recipient{Node: intro.NodeID, Generation: intro.RecordGeneration}, session.CapsuleIntent{
		Slot: header.Slot, DeliveryNonce: header.DeliveryNonce, Revision: header.Revision, Expiry: header.Expiry,
		RecipientKey: proof.Introduction.RecipientKey, Request: raw,
	})
	if accepting && err != nil || !accepting && !submissionRefusalOnly(err) {
		t.Fatal("genuine delivery disagreed with accepting pair", accepting, err)
	}
	return header.DeliveryNonce
}

func installedPublisherDeliveryReplay(t *testing.T, f *networkAdmissionFixture, proof reachability.Descriptor, source session.Prefix) {
	view, err := f.current()
	if err != nil {
		t.Fatal(err)
	}
	member, err := view.Member([32]byte{41}, view.ObservedAt())
	if err != nil || member.RoleDomain != 2 || member.Subrole != 4 {
		t.Fatal("genuine signed Rendezvous absent", err)
	}
	rendezvous, err := view.RetainDuty(member.NodeID, view.ObservedAt())
	if err != nil {
		t.Fatal(err)
	}
	intro, err := view.RetainDuty(proof.Introduction.Node, view.ObservedAt())
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(8 * time.Second).UTC().Truncate(time.Second)
	header := capsule.Header{Slot: proof.Introduction.Slot, Revision: proof.Introduction.Revision, Expiry: expiry}
	request := capsule.Request{Network: proof.Network, Target: proof.Target, PublicationDigest: proof.PublicationDigest,
		Revision: proof.Introduction.Revision, RendezvousNode: rendezvous.NodeID, RendezvousDutyGeneration: rendezvous.RecordGeneration,
		ProfileDigest: proof.ProfileDigest, AttachmentGeneration: 1, Deadline: expiry,
		WorkSafetyNotAfter: expiry.Unix(), WorkSafetyMaximum: expiry.Unix(), NoNewRecoveryAfter: expiry.Unix()}
	for _, secret := range []*[32]byte{&header.DeliveryNonce, &request.JoinSecret, &request.HandshakeContext, &request.ConnectionNonce, &request.InitiatorBinding} {
		if _, err := rand.Read(secret[:]); err != nil {
			t.Fatal(err)
		}
	}
	envelope, _, err := capsule.Seal(header, proof.Introduction.RecipientKey, request)
	if err != nil {
		t.Fatal(err)
	}
	recipient := session.Recipient{Node: intro.NodeID, Generation: intro.RecordGeneration}
	if !t.Run("accepted", func(t *testing.T) {
		t.Run("concurrent", func(t *testing.T) {
			// Each submission uses its own actual role TLS, Control token and
			// request nonce. Only the sealed delivery nonce is shared.
			start := make(chan struct{})
			ready := make(chan struct{}, 2)
			results := make(chan error, 2)
			for range 2 {
				go func() {
					ready <- struct{}{}
					<-start
					results <- source.SubmitCapsule(t.Context(), recipient, envelope.Bytes())
				}()
			}
			<-ready
			<-ready
			close(start)
			first, second := <-results, <-results
			if !(first == nil && submissionRefusalOnly(second) || second == nil && submissionRefusalOnly(first)) {
				t.Fatal("concurrent duplicate requires one successful RESULT/CLOSE and one exact joined refusal", first, second)
			}
		})
	}) {
		return
	}
	if !t.Run("replay", func(t *testing.T) {
		if err := source.SubmitCapsule(t.Context(), recipient, envelope.Bytes()); !submissionRefusalOnly(err) {
			t.Fatal("accepted nonce replay lacked exact refusal and clean physical join", err)
		}
	}) {
		return
	}
	t.Run("retained-replay", func(t *testing.T) {
		// The original initial-delivery user expires under its real timer.
		// Fresh valid bytes then isolate accepted history from an expired
		// envelope or a still-pending duplicate reservation. The causal control
		// removing only nonce commitment must accept and fail this assertion.
		timer := time.NewTimer(time.Until(expiry.Add(250 * time.Millisecond)))
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-t.Context().Done():
			t.Fatal("original delivery expiry wait interrupted", t.Context().Err())
		}
		freshExpiry := time.Now().Add(8 * time.Second).UTC().Truncate(time.Second)
		header.Expiry = freshExpiry
		request.Deadline = freshExpiry
		request.WorkSafetyNotAfter = freshExpiry.Unix()
		request.WorkSafetyMaximum = freshExpiry.Unix()
		request.NoNewRecoveryAfter = freshExpiry.Unix()
		fresh, _, err := capsule.Seal(header, proof.Introduction.RecipientKey, request)
		if err != nil {
			t.Fatal(err)
		}
		if err := source.SubmitCapsule(t.Context(), recipient, fresh.Bytes()); !submissionRefusalOnly(err) {
			t.Fatal("accepted nonce lost after original delivery expiry", err)
		}
	})
}

// Hold actual receiving CLOSE after Publisher acceptance, then let the original
// capsule expire. A replacement already acknowledged before the failure supplies
// the independent live recipient for retained replay and a new-nonce control.
func installedPublisherFailedDelivery(t *testing.T, f *networkAdmissionFixture, predecessor, current reachability.Descriptor, gate *publicationDeliveryCloseGate) {
	source := installedPublisherDeliverySource(t, f, f.authority)
	expired := false
	defer func() {
		if err := source.Close(); err != nil {
			if !expired || !publicationDeliveryExpiryOnly(err) {
				t.Error("independent Source physical join", err)
			} else {
				t.Log("retained original failed Source after capsule expiry", err)
			}
		}
	}()
	// An independently admitted Source supplies the replay oracle. A failed
	// first Source cannot acquire a fresh permit or reuse/refund spent Stock.
	// Each retains its own unchanged [4,4,0] allocation and two bootstrap batches.
	control := installedPublisherDeliverySource(t, f, f.authority)
	defer func() {
		if err := control.Close(); err != nil {
			t.Error("independent replay Source physical join", err)
		}
	}()
	view, err := f.current()
	if err != nil {
		t.Fatal(err)
	}
	rendezvous, err := view.RetainDuty([32]byte{41}, view.ObservedAt())
	if err != nil {
		t.Fatal(err)
	}
	intro, err := view.RetainDuty(current.Introduction.Node, view.ObservedAt())
	if err != nil {
		t.Fatal(err)
	}
	if predecessor.Introduction.Node != current.Introduction.Node || predecessor.PublicationDigest != current.PublicationDigest || predecessor.Introduction.RecipientKey == current.Introduction.RecipientKey {
		t.Fatal("failed-delivery control lacks independent current and predecessor")
	}
	expiry := time.Now().Add(8 * time.Second).UTC().Truncate(time.Second)
	header := capsule.Header{Slot: predecessor.Introduction.Slot, Revision: predecessor.Introduction.Revision, Expiry: expiry}
	request := capsule.Request{Network: predecessor.Network, Target: predecessor.Target, PublicationDigest: predecessor.PublicationDigest,
		Revision: predecessor.Introduction.Revision, RendezvousNode: rendezvous.NodeID, RendezvousDutyGeneration: rendezvous.RecordGeneration,
		ProfileDigest: predecessor.ProfileDigest, AttachmentGeneration: 1, Deadline: expiry,
		WorkSafetyNotAfter: expiry.Unix(), WorkSafetyMaximum: expiry.Unix(), NoNewRecoveryAfter: expiry.Unix()}
	for _, secret := range []*[32]byte{&header.DeliveryNonce, &request.JoinSecret, &request.HandshakeContext, &request.ConnectionNonce, &request.InitiatorBinding} {
		if _, err := rand.Read(secret[:]); err != nil {
			t.Fatal(err)
		}
	}
	envelope, _, err := capsule.Seal(header, predecessor.Introduction.RecipientKey, request)
	if err != nil {
		t.Fatal(err)
	}
	recipient := session.Recipient{Node: intro.NodeID, Generation: intro.RecordGeneration}
	gate.arm()
	finished := make(chan error, 1)
	go func() { finished <- source.SubmitCapsule(t.Context(), recipient, envelope.Bytes()) }()
	joined := false
	defer func() {
		gate.release()
		if !joined {
			<-finished
		}
	}()
	select {
	case <-gate.entered:
	case err := <-finished:
		joined = true
		t.Fatal("original submission completed before actual receiving CLOSE gate", err)
	case <-t.Context().Done():
		t.Fatal("receiving CLOSE was not observed", t.Context().Err())
	}
	timer := time.NewTimer(time.Until(expiry.Add(250 * time.Millisecond)))
	defer timer.Stop()
	select {
	case <-timer.C:
		expired = true
	case <-t.Context().Done():
		t.Fatal("original capsule expiry wait interrupted", t.Context().Err())
	}
	gate.release()
	err = <-finished
	joined = true
	if err == nil || !publicationDeliveryExpiryOnly(err) {
		t.Fatal("original failed RESULT/CLOSE lost its expiry or retained foreign failure", err)
	}
	if _, err := f.current(); err != nil {
		t.Fatal("Network ended instead of original predecessor delivery", err)
	}
	// All original private pending users have expired. New valid bytes and the
	// independent current recipient isolate accepted history from old wire state.
	freshExpiry := time.Now().Add(8 * time.Second).UTC().Truncate(time.Second)
	header.Slot, header.Revision, header.Expiry = current.Introduction.Slot, current.Introduction.Revision, freshExpiry
	request.Revision, request.Deadline = current.Introduction.Revision, freshExpiry
	request.WorkSafetyNotAfter, request.WorkSafetyMaximum, request.NoNewRecoveryAfter = freshExpiry.Unix(), freshExpiry.Unix(), freshExpiry.Unix()
	fresh, _, err := capsule.Seal(header, current.Introduction.RecipientKey, request)
	if err != nil {
		t.Fatal(err)
	}
	if err := control.SubmitCapsule(t.Context(), recipient, fresh.Bytes()); !submissionRefusalOnly(err) {
		t.Fatal("accepted nonce lost after actual predecessor RESULT/CLOSE failure", err)
	}
	if _, err := rand.Read(header.DeliveryNonce[:]); err != nil {
		t.Fatal(err)
	}
	positive, _, err := capsule.Seal(header, current.Introduction.RecipientKey, request)
	if err != nil {
		t.Fatal(err)
	}
	if err := control.SubmitCapsule(t.Context(), recipient, positive.Bytes()); err != nil {
		t.Fatal("new nonce failed through acknowledged current recipient", err)
	}
}

func installedPublisherNetwork(t *testing.T, carrier transport.CarrierProfile, independentSource ...bool) (*networkAdmissionFixture, map[[32]byte]func(), map[[32]byte]tls.Certificate) {
	return publicationRouteNetwork(t, carrier, false, len(independentSource) == 1 && independentSource[0])
}

// Receiver evidence belongs to the installed scenario that requests it.
type installedReceiverEvidence struct {
	enrollment        *installedEnrollment
	fileLoss          *installedFileAttachmentLoss
	verifyReopen      bool
	recovery          *installedRecoverySpends
	afterJoin         []func() int
	cohort            *readerGroup
	sharedLoopbackMiB uint64
	observe           func([32]byte, receiver.ReceiverConfig, *receiver.Receiver)
	retirement        func(error) bool
}

func installedPublisherReceivers(t *testing.T, f *networkAdmissionFixture, reservations map[[32]byte]func(), certificates map[[32]byte]tls.Certificate, store *descriptorstore.Store, descriptorCurrent ...func() (network.RuntimeView, error)) []*receiver.Receiver {
	return installedPublisherReceiversChecked(t, f, reservations, certificates, store, nil, descriptorCurrent...)
}

func installedPublisherReceiversChecked(t *testing.T, f *networkAdmissionFixture, reservations map[[32]byte]func(), certificates map[[32]byte]tls.Certificate, store *descriptorstore.Store, checkRetirement func(error) bool, descriptorCurrent ...func() (network.RuntimeView, error)) []*receiver.Receiver {
	return installedPublisherReceiversObserved(t, f, reservations, certificates, store, nil, checkRetirement, nil, descriptorCurrent...)
}

func installedPublisherReceiversObserved(t *testing.T, f *networkAdmissionFixture, reservations map[[32]byte]func(), certificates map[[32]byte]tls.Certificate, store *descriptorstore.Store, evidence *installedReceiverEvidence, checkRetirement func(error) bool, observe func([32]byte, receiver.ReceiverConfig, *receiver.Receiver), descriptorCurrent ...func() (network.RuntimeView, error)) []*receiver.Receiver {
	if evidence != nil {
		if checkRetirement == nil {
			checkRetirement = evidence.retirement
		}
		if observe == nil {
			observe = evidence.observe
		}
	}
	var servers []*receiver.Receiver
	ids := [][32]byte{{12}, {13}, {14}, {15}, {17}, {21}, {22}, {23}, {24}, {25}, {31}, {32}, {33}, {34}, {41}}
	if certificates[[32]byte{18}].Certificate != nil {
		ids = append(ids, [32]byte{18}, [32]byte{19})
	}
	if reservations[f.profile.IssuerNodeID] != nil {
		ids = append(ids, f.profile.IssuerNodeID)
	}
	for _, id := range ids {
		view, err := f.current()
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
		binding := receiving.Receiver{NetworkID: f.profile.NetworkID, StateGeneration: f.profile.StateGeneration, StateDigest: f.profile.StateDigest, ProfileDigest: f.profile.Digest, NodeID: id, DutyGeneration: member.DutyGeneration}
		spendRoot := t.TempDir()
		receiverObservation := func() (receiving.Observation, error) { return f.authority.Receiver(binding, member.NotAfter()) }
		owner, err := receiving.Open(spendRoot, binding, receiverObservation)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := owner.Close(); err != nil {
				t.Error(err)
			}
		})
		var budgetRoot string
		if evidence != nil && evidence.cohort != nil {
			budgetRoot = evidence.cohort.guestBudget(t)
		} else if evidence != nil && evidence.sharedLoopbackMiB > 0 {
			budgetRoot = processfixture.ProcessBudgetWithCapacity(t, evidence.sharedLoopbackMiB)
		} else {
			budgetRoot = processfixture.ProcessBudget(t)
		}
		budget := networkTestOpenBudget(t, budgetRoot)
		config := receiver.ReceiverConfig{Authority: role.Authority{Current: f.current, Duty: duty, Profile: view.Profile().ProfileBinding}, Certificate: certificates[id]}
		refill := evidence != nil && evidence.sharedLoopbackMiB > 0 && (member.RoleDomain == 3 || member.RoleDomain == 1 || member.RoleDomain == 2 && member.Subrole == 4)
		var parents sync.Map
		if refill {
			config.Refill = func(ctx context.Context, c receiver.Channel, original receiving.Grant, remaining uint64, raw []byte) (receiving.Grant, error) {
				value, _ := parents.Load(c)
				held, _ := value.(*hosting.Reservation)
				return nodeadmission.RefillChannel(ctx, c, original, remaining, raw, owner, budget, held)
			}
		}
		if reservations[f.profile.IssuerNodeID] != nil {
			config.ReserveBootstrap = func(ctx context.Context, end time.Time) (func() error, error) {
				if evidence != nil && evidence.recovery != nil && member.RoleDomain == 1 && member.Subrole == 1 {
					proof := evidence.recovery
					// Schedule the two fresh Entry arrivals independently of
					// the issuer's deliberate busy refusal for Bootstrap.
					if !proof.rolloverBoundary.IsZero() && !time.Now().Before(proof.rolloverBoundary) &&
						proof.rolloverEntryBootstraps.Add(1) > 1 {
						select {
						case <-proof.firstJoinRefill:
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					}
				}
				return networkTestReservation(t, budget, end)
			}
		}
		if id == f.profile.IssuerNodeID {
			config.Issue = func(ctx context.Context, batch []byte, bootstrap bool) ([]byte, error) {
				return issueRouteBatch(ctx, f.authority, f.plan, batch, bootstrap)
			}
			if evidence != nil && evidence.recovery != nil {
				// The installed Issuer retains these original roots until Route joins.
				// Reopening all past results per request measures offline startup.
				issuing, opened := issuer.OpenCurrent(t.Context(), f.plan, func() (admission.AuthorityFacts, time.Time, error) {
					return f.authority.Issuer(f.plan.KeyBinding.Signer)
				})
				if opened.Outcome != "opened" {
					t.Fatal("open installed issuing roots", opened.Outcome)
				}
				t.Cleanup(func() {
					closed := issuing.Close(context.Background())
					for _, c := range closed.Cleanup {
						if c.Phase != "" && c.Outcome != "closed" {
							t.Error("close installed issuing roots", c)
						}
					}
				})
				config.Issue = func(ctx context.Context, batch []byte, bootstrap bool) ([]byte, error) {
					kind := quota.Admitted
					if bootstrap {
						kind = quota.Bootstrap
					}
					result := issuing.IssueCurrent(ctx, batch, kind)
					if evidence.enrollment != nil && !bootstrap && evidence.recovery.joinAccepted.Load() == 2 && result.Response != nil {
						request, err := admission.DecodeClosedTokenBatch(batch)
						if err != nil {
							return nil, err
						}
						issued, err := admission.DecodeClosedTokenBatchResult(result.Response)
						if err != nil {
							return nil, err
						}
						if request.Class == uint8(admission.ForwardClass) && request.Permission.Delegated && request.Permission.BootstrapBatches == 0 && request.Permission.NotBefore.Unix() > evidence.recovery.originalJoinedAt.Load()+int64(evidence.recovery.successorAfter/time.Second) && issued.Status == admission.ClosedTokenIssued {
							evidence.recovery.paidSuccessors.Add(1)
						}
					}
					if proof := evidence.recovery; bootstrap && result.Response != nil && !proof.rolloverBoundary.IsZero() {
						request, err := admission.DecodeClosedTokenBatch(batch)
						if err != nil {
							return nil, err
						}
						if request.WindowStart.Equal(proof.rolloverBoundary) {
							issued, err := admission.DecodeClosedTokenBatchResult(result.Response)
							if err != nil {
								return nil, err
							}
							if issued.Status == admission.ClosedTokenIssued {
								key := [2][32]byte{request.Permission.PermissionID, request.RequestID}
								proof.rolloverBootstrap.Store(key, rolloverBootstrapBatch{class: request.Class, count: len(issued.Signatures)})
							}
						}
					}
					return result.BatchResponse(ctx)
				}
			}
		}
		if id == [32]byte{17} {
			config.DescriptorStore = store
			if len(descriptorCurrent) != 0 {
				config.Authority.Current = descriptorCurrent[0]
			}
		}
		if id == [32]byte{25} {
			introductionRoot := t.TempDir()
			if err := os.Chmod(introductionRoot, 0700); err != nil {
				t.Fatal(err)
			}
			config.Introduction = prepareIntroductionRegistry(t, introductionRoot, owner, binding)
		}
		config.Admit = func(ctx context.Context, channel receiver.Channel, raw []byte) (receiving.Grant, error) {
			class, err := role.AdmissionClass(channel.Hello.Purpose)
			if err != nil {
				return receiving.Grant{}, err
			}
			return owner.Accept(ctx, class, raw, channel.Hello.Deadline, func() (func() error, error) {
				if refill && (channel.Hello.Purpose == ardp.PurposeForwarding || channel.Hello.Purpose == ardp.PurposeDataJoin) {
					limit, end := class.ByteLimit(), channel.Hello.Deadline
					held, err := budget.Reserve(ctx, hosting.ReservationRequest{
						Work:        hosting.Traffic{Tx: limit, Rx: limit},
						Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10},
						WorkUntil:   end, HoldUntil: end.Add(5 * time.Second),
					})
					if err != nil {
						return nil, err
					}
					parents.Store(channel, held)
					return channel.HoldReservation(func() error {
						parents.Delete(channel)
						return held.ReleaseJoined()
					})
				}
				if channel.Hello.Purpose == ardp.PurposeIssuer {
					held, err := networkTestHold(t, budget, channel.Hello.Deadline)
					if err != nil {
						return nil, err
					}
					return holdRouteIssuerReservation(channel, held)
				}
				if evidence != nil && evidence.cohort != nil {
					// As in Node, keep the reservation handle through the joined
					// return. Only a pre-transaction lease wait can be retried.
					held, err := networkTestHold(t, budget, channel.Hello.Deadline)
					if err != nil {
						if errors.Is(err, hosting.ErrCapacity) {
							evidence.cohort.refused.Add(1)
						}
						return nil, err
					}
					return channel.HoldReservation(held.ReleaseJoined)
				}
				release, err := networkTestReservation(t, budget, channel.Hello.Deadline)
				if err != nil {
					return nil, err
				}
				return channel.HoldReservation(release)
			})
		}
		if evidence != nil && evidence.cohort != nil {
			admit := config.Admit
			config.Admit = func(ctx context.Context, channel receiver.Channel, raw []byte) (receiving.Grant, error) {
				grant, err := admit(ctx, channel, raw)
				if channel.Hello.Purpose == ardp.PurposeDataJoin {
					if err == nil {
						evidence.cohort.admitted.Add(1)
					} else {
						evidence.cohort.denied.Add(1)
					}
				}
				return grant, err
			}
		}
		if evidence != nil && evidence.verifyReopen {
			record, verify := processfixture.ObserveInstalledReceivingReopen(t, spendRoot, binding, receiverObservation, owner, budgetRoot, budget,
				func(reopened *hosting.Budget, deadline time.Time) (func() error, error) {
					return networkTestReservation(t, reopened, deadline)
				})
			admit := config.Admit
			config.Admit = func(ctx context.Context, channel receiver.Channel, raw []byte) (receiving.Grant, error) {
				grant, err := admit(ctx, channel, raw)
				if err == nil {
					class, classErr := role.AdmissionClass(channel.Hello.Purpose)
					if classErr != nil {
						t.Error("admitted token lacks its original class:", classErr)
					} else {
						record(class, raw, grant.Allowance().Deadline())
					}
				}
				return grant, err
			}
			evidence.afterJoin = append(evidence.afterJoin, verify)
		}
		if evidence != nil && evidence.recovery != nil {
			config.Admit = evidence.recovery.observeAdmission(config.Admit, id, budget)
			if config.Refill != nil {
				config.Refill = evidence.recovery.observeRefill(config.Refill, id)
			}
		}
		reservations[id]()
		server, err := receiver.Listen(t.Context(), config)
		if err != nil {
			t.Fatal(err)
		}
		servers = append(servers, server)
		if observe != nil {
			observe(id, config, server)
		}
		t.Cleanup(func() {
			if err := server.Close(); err != nil {
				if checkRetirement == nil || !checkRetirement(err) {
					t.Error(err)
				} else {
					t.Log("retained original failed receiving result", err)
				}
			}
		})
	}
	return servers
}

func installedPublisherStock(t *testing.T, f *networkAdmissionFixture, send func(any) localAdmissionReply) {
	routeConsolePermissionStock(t, f, send, [3]uint32{2, 13, 2})
	installedPublisherBatches(t, f, send, true)
}

func installedPublisherBatches(t *testing.T, f *networkAdmissionFixture, send func(any) localAdmissionReply, prepareRendezvous ...bool) {
	var forwards, registrations, controls, responders []token.ClosedTokenContext
	challenge := func(id byte, class uint8) token.ClosedTokenContext {
		return token.ClosedTokenContext{NetworkID: f.profile.NetworkID, ProfileDigest: f.profile.Digest, IssuerNodeID: f.profile.IssuerNodeID, ReceiverNodeID: [32]byte{id}, ReceiverDutyGeneration: 9, Class: class, WindowStart: time.Now().UTC().Truncate(time.Hour)}
	}
	for _, id := range []byte{12, 13, 14, 15, 21, 22, 23, 24} {
		forwards = append(forwards, challenge(id, 2))
	}
	for range 2 {
		registrations = append(registrations, challenge(25, 3))
		controls = append(controls, challenge(17, 1))
	}
	for _, id := range []byte{31, 32, 33, 34} {
		responders = append(responders, challenge(id, 2))
	}
	if len(prepareRendezvous) == 1 && prepareRendezvous[0] {
		// The real incoming-delivery path prepares its selected Rendezvous
		// before RESULT. Provision that finite right before independent signing;
		// this fixture has no online issuer and grants nothing after a failure.
		responders = append(responders, challenge(41, 2))
	}
	for i, challenges := range [][]token.ClosedTokenContext{forwards, registrations, controls, responders} {
		// The two finite bootstrap batches remain class-specific. Independent
		// offline fixture issuance supplies the later admitted Control batch;
		// quota kind is not a claim that a network issuing channel ran here.
		bootstrap, kind := i < 2, quota.Admitted
		if bootstrap {
			kind = quota.Bootstrap
		}
		batch := send(holderCommand{Operation: "begin", Intent: stock.IssuanceIntent{Challenges: challenges, Selection: stock.ExchangeBinding{ID: [32]byte{byte(51 + i)}, ProfileDigest: f.profile.Digest}, Bootstrap: bootstrap, Deadline: f.profile.NotAfter}})
		if batch.Outcome != "completed" {
			t.Fatal("genuine Publisher blind request", i, batch.Outcome)
		}
		issued := issuer.IssueCurrent(t.Context(), f.plan, batch.Request, kind, func() (admission.AuthorityFacts, time.Time, error) {
			return f.authority.Issuer(f.plan.KeyBinding.Signer)
		})
		if issued.Outcome != "issued-offline" {
			t.Fatal(issued)
		}
		if result := send(holderCommand{Operation: "complete", Payload: issued.Response}); result.Outcome != "completed" {
			t.Fatal("genuine Publisher Stock import", result.Outcome)
		}
	}
}

func installedPublisherInstance(t *testing.T, network [32]byte) (endpointpublisher.Plan, [32]byte) {
	plan := endpointpublisher.Plan{InstanceRoot: filepath.Join(t.TempDir(), "instance"), Root: filepath.Join(t.TempDir(), "publication")}
	before := time.Now().UTC().Truncate(time.Second)
	root, err := instance.Initialize(t.Context(), instance.Config{Root: plan.InstanceRoot, NetworkID: network, NotBefore: before, NotAfter: before.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	request, err := root.Request(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	view, err := publication.ParseServiceRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	authority := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, 32))
	defer clear(authority)
	response, target := processfixture.SignedInstanceResponse(authority, network, view.InstancePublic, view.Commitment, 7, view.NotBefore, view.NotAfter)
	if _, err := root.Accept(t.Context(), response); err != nil {
		t.Fatal(err)
	}
	if err := root.Close(); err != nil {
		t.Fatal(err)
	}
	return plan, target
}

func submissionRefusalOnly(err error) bool {
	if err == nil {
		return false
	}
	if refusal, ok := err.(introduction.SubmissionRefusal); ok {
		return refusal.Status == 1
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range joined.Unwrap() {
			if !submissionRefusalOnly(child) {
				return false
			}
		}
		return len(joined.Unwrap()) > 0
	}
	return false
}
