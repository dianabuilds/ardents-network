//go:build join_limits && (linux || darwin)

package admission

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/join/pairing"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	epochfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
)

func openPaidStockOwner(t *testing.T, fixture *paidFixture, side int, count uint32) (*stock.Owner, string, receiving.Receiver) {
	t.Helper()
	binding := fixture.Bindings[side]
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	holder, err := stock.Open(root, admission.AllocationUser, func() (admission.AuthorityFacts, time.Time, error) {
		return paidFacts(fixture.Signed)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Close() })
	issuePaidStock(t, fixture, holder, side, binding, count)
	return holder, root, binding
}

func paidHelloFor(fixture *paidFixture, binding receiving.Receiver, nonce byte, deadline time.Time) ardp.Hello {
	return ardp.Hello{
		NetworkID: fixture.Facts.NetworkID, StateGeneration: fixture.Facts.StateGeneration,
		StateDigest: fixture.Facts.StateDigest, ProfileDigest: fixture.Facts.Digest,
		RecipientNodeID: binding.NodeID, RecipientDutyGeneration: binding.DutyGeneration,
		Purpose: ardp.PurposeDataJoin, Deadline: deadline,
		ChannelNonce: [32]byte{nonce, 0x71, 0x22, 0x09},
	}
}

func TestJoinPaidPresentationControls(t *testing.T) {
	fixture := openPaidFixture(t)
	holder, _, binding := openPaidStockOwner(t, fixture, 0, 3)
	deadline := time.Now().UTC().Add(2 * time.Minute).Truncate(time.Second)
	valid := paidHelloFor(fixture, binding, 0x31, deadline)
	invalid := []struct {
		name   string
		mutate func(*ardp.Hello)
	}{
		{"network", func(h *ardp.Hello) { h.NetworkID = [32]byte{} }},
		{"generation", func(h *ardp.Hello) { h.StateGeneration = [32]byte{} }},
		{"digest", func(h *ardp.Hello) { h.StateDigest = [32]byte{} }},
		{"profile", func(h *ardp.Hello) { h.ProfileDigest = [32]byte{} }},
		{"recipient", func(h *ardp.Hello) { h.RecipientNodeID = [32]byte{} }},
		{"duty", func(h *ardp.Hello) { h.RecipientDutyGeneration = 0 }},
		{"nonce", func(h *ardp.Hello) { h.ChannelNonce = [32]byte{} }},
		{"purpose", func(h *ardp.Hello) { h.Purpose = ardp.PurposeForwarding }},
		{"deadline", func(h *ardp.Hello) { h.Deadline = time.Time{} }},
	}
	for _, test := range invalid {
		hello := valid
		test.mutate(&hello)
		if present, err := JoinPresentation(holder, hello, nil); err == nil || present != nil {
			t.Fatalf("invalid JOIN presentation %s accepted", test.name)
		}
	}
	guardErr := errors.New("JOIN presentation guard refused")
	guardCalls := 0
	guarded, err := JoinPresentation(holder, valid, func(stock.Presentation) error {
		guardCalls++
		return guardErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := guarded(t.Context()); !errors.Is(err, guardErr) || len(raw) != 0 {
		t.Fatalf("JOIN presentation guard: raw=%d err=%v", len(raw), err)
	}
	if guardCalls != 1 {
		t.Fatalf("JOIN presentation guard calls: %d", guardCalls)
	}
	expired := valid
	expired.Deadline = time.Now().UTC().Add(-time.Second).Truncate(time.Second)
	expiredPresent, err := JoinPresentation(holder, expired, nil)
	if err != nil {
		t.Fatal(err)
	}
	var shortage *channel.RefillShortage
	if raw, err := expiredPresent(t.Context()); err == nil || errors.As(err, &shortage) || len(raw) != 0 {
		t.Fatalf("expired JOIN presentation: raw=%d err=%v", len(raw), err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	present, err := JoinPresentation(holder, valid, nil)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := present(canceled); err == nil || errors.As(err, &shortage) || len(raw) != 0 {
		t.Fatalf("canceled JOIN presentation: raw=%d err=%v", len(raw), err)
	}
	var tokens [][]byte
	for index := range 3 {
		hello := paidHelloFor(fixture, binding, byte(0x42+index), deadline)
		present, err := JoinPresentation(holder, hello, nil)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := present(t.Context())
		if err != nil || len(raw) != joinClosedTokenBytes {
			t.Fatalf("JOIN presentation %d: len=%d err=%v", index, len(raw), err)
		}
		for _, prior := range tokens {
			if bytes.Equal(prior, raw) {
				t.Fatalf("duplicate JOIN presentation %d", index)
			}
		}
		tokens = append(tokens, bytes.Clone(raw))
		clear(raw)
	}
	for attempt := range 2 {
		hello := paidHelloFor(fixture, binding, byte(0x51+attempt), deadline)
		present, err := JoinPresentation(holder, hello, nil)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := present(t.Context())
		if err == nil || len(raw) != 0 || !errors.As(err, &shortage) || shortage.Cause == nil ||
			!errors.Is(err, admission.ErrStockUnavailable) {
			t.Fatalf("JOIN shortage %d: raw=%d err=%v shortage=%+v", attempt, len(raw), err, shortage)
		}
	}
	clear(tokens[0])
}

func TestJoinPaidReceiverBoundControls(t *testing.T) {
	fixture := openPaidFixture(t)
	holder, _, binding := openPaidStockOwner(t, fixture, 0, 4)
	deadline := fixture.Now.Add(5 * time.Minute).Truncate(time.Second)
	hello := paidHelloFor(fixture, binding, 0x71, deadline)
	receiver, err := receiving.Open(t.TempDir(), binding, func() (receiving.Observation, error) {
		return paidObservation(fixture.Signed, binding)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := receiver.Close(); err != nil {
			t.Error(err)
		}
	})
	shared := channel.NewBudget(paidSharedBudget)
	capacity, err := pairing.ReserveInitialCapacity(shared, paidInitialLimit)
	if err != nil {
		t.Fatal(err)
	}
	present, err := JoinPresentation(holder, hello, nil)
	if err != nil {
		t.Fatal(err)
	}
	token, err := present(t.Context())
	if err != nil || len(token) != joinClosedTokenBytes {
		t.Fatalf("bound control token: len=%d err=%v", len(token), err)
	}
	valid := JoinAdmission{
		Owner: receiver, Receiver: binding, Hello: hello, Budget: fixture.Budget, Capacity: capacity,
		Work:        hosting.Traffic{Tx: paidWorkTraffic, Rx: paidWorkTraffic},
		Termination: hosting.Traffic{Tx: paidTerminationTraffic, Rx: paidTerminationTraffic},
	}
	base := paidReserved(t, fixture.Budget)
	if base != 0 {
		t.Fatalf("bound control initial coverage: %d", base)
	}
	acceptInvalid := []struct {
		name   string
		mutate func(*JoinAdmission)
	}{
		{"owner", func(c *JoinAdmission) { c.Owner = nil }},
		{"budget", func(c *JoinAdmission) { c.Budget = nil }},
		{"capacity", func(c *JoinAdmission) { c.Capacity = nil }},
		{"receiver-network", func(c *JoinAdmission) { c.Receiver.NetworkID = [32]byte{} }},
		{"receiver-generation", func(c *JoinAdmission) { c.Receiver.StateGeneration = [32]byte{} }},
		{"receiver-state", func(c *JoinAdmission) { c.Receiver.StateDigest = [32]byte{} }},
		{"receiver-profile", func(c *JoinAdmission) { c.Receiver.ProfileDigest = [32]byte{} }},
		{"receiver-node", func(c *JoinAdmission) { c.Receiver.NodeID = [32]byte{} }},
		{"receiver-duty", func(c *JoinAdmission) { c.Receiver.DutyGeneration = 0 }},
		{"hello-network", func(c *JoinAdmission) { c.Hello.NetworkID = [32]byte{} }},
		{"hello-generation", func(c *JoinAdmission) { c.Hello.StateGeneration = [32]byte{} }},
		{"hello-state", func(c *JoinAdmission) { c.Hello.StateDigest = [32]byte{} }},
		{"hello-profile", func(c *JoinAdmission) { c.Hello.ProfileDigest = [32]byte{} }},
		{"hello-recipient", func(c *JoinAdmission) { c.Hello.RecipientNodeID = [32]byte{} }},
		{"hello-duty", func(c *JoinAdmission) { c.Hello.RecipientDutyGeneration = 0 }},
		{"hello-nonce", func(c *JoinAdmission) { c.Hello.ChannelNonce = [32]byte{} }},
		{"hello-purpose", func(c *JoinAdmission) { c.Hello.Purpose = ardp.PurposeForwarding }},
		{"hello-purpose-unknown", func(c *JoinAdmission) { c.Hello.Purpose = ardp.Purpose(0xff) }},
		{"hello-deadline-zero", func(c *JoinAdmission) { c.Hello.Deadline = time.Time{} }},
		{"hello-deadline-past", func(c *JoinAdmission) { c.Hello.Deadline = fixture.Now.Add(-time.Minute) }},
		{"hello-deadline-long", func(c *JoinAdmission) { c.Hello.Deadline = fixture.Now.Add(2 * time.Hour) }},
		{"work", func(c *JoinAdmission) { c.Work = hosting.Traffic{} }},
		{"termination", func(c *JoinAdmission) { c.Termination = hosting.Traffic{} }},
	}
	for _, test := range acceptInvalid {
		cfg := valid
		test.mutate(&cfg)
		grant, custody, err := AcceptJoin(t.Context(), cfg, token)
		if err == nil || grant.HoldsReservation() || grant.Allowance().Bytes() != 0 || custody != nil {
			t.Fatalf("invalid AcceptJoin %s accepted: err=%v holds=%v custody=%v",
				test.name, err, grant.HoldsReservation(), custody)
		}
		if got := paidReserved(t, fixture.Budget); got != base {
			t.Fatalf("invalid AcceptJoin %s reserved Hosting: got=%d want=%d", test.name, got, base)
		}
	}
	grant, custody, err := AcceptJoin(t.Context(), valid, token)
	clear(token)
	if err != nil {
		t.Fatalf("valid AcceptJoin after refusals: %v", err)
	}
	if !grant.HoldsReservation() || grant.Allowance().Bytes() != paidInitialLimit ||
		grant.Allowance().Deadline() != deadline || custody == nil {
		t.Fatalf("valid AcceptJoin allowance: holds=%v bytes=%d deadline=%v custody=%v",
			grant.HoldsReservation(), grant.Allowance().Bytes(), grant.Allowance().Deadline(), custody)
	}
	if got := paidReserved(t, fixture.Budget); got != paidInitialReserved {
		t.Fatalf("valid AcceptJoin reservation: got=%d want=%d", got, paidInitialReserved)
	}
	refillValid := JoinRefillConfig{
		Owner: receiver, Receiver: binding, Hello: hello, Budget: fixture.Budget,
		Custody: custody, Prior: grant,
	}
	refillInvalid := []struct {
		name   string
		mutate func(*JoinRefillConfig)
	}{
		{"owner", func(c *JoinRefillConfig) { c.Owner = nil }},
		{"budget", func(c *JoinRefillConfig) { c.Budget = nil }},
		{"custody", func(c *JoinRefillConfig) { c.Custody = nil }},
		{"custody-zero", func(c *JoinRefillConfig) { c.Custody = &JoinCustody{} }},
		{"prior-zero", func(c *JoinRefillConfig) { c.Prior = receiving.Grant{} }},
		{"receiver-network", func(c *JoinRefillConfig) { c.Receiver.NetworkID = [32]byte{} }},
		{"receiver-node", func(c *JoinRefillConfig) { c.Receiver.NodeID = [32]byte{} }},
		{"hello-network", func(c *JoinRefillConfig) { c.Hello.NetworkID = [32]byte{} }},
		{"hello-nonce", func(c *JoinRefillConfig) { c.Hello.ChannelNonce = [32]byte{} }},
		{"hello-purpose", func(c *JoinRefillConfig) { c.Hello.Purpose = ardp.PurposeForwarding }},
		{"hello-deadline-zero", func(c *JoinRefillConfig) { c.Hello.Deadline = time.Time{} }},
		{"hello-deadline-diff", func(c *JoinRefillConfig) { c.Hello.Deadline = deadline.Add(time.Minute) }},
	}
	for _, test := range refillInvalid {
		cfg := refillValid
		test.mutate(&cfg)
		refill, err := NewJoinRefill(cfg)
		if err == nil || refill != nil {
			t.Fatalf("invalid NewJoinRefill %s accepted: err=%v", test.name, err)
		}
		if got := paidReserved(t, fixture.Budget); got != paidInitialReserved {
			t.Fatalf("invalid NewJoinRefill %s changed Hosting: got=%d want=%d", test.name, got, paidInitialReserved)
		}
	}
	refill, err := NewJoinRefill(refillValid)
	if err != nil {
		t.Fatalf("valid NewJoinRefill after refusals: %v", err)
	}
	if got := refill.Current().Allowance().Bytes(); got != paidInitialLimit {
		t.Fatalf("valid NewJoinRefill balance: got=%d want=%d", got, paidInitialLimit)
	}
	if got := paidReserved(t, fixture.Budget); got != paidInitialReserved {
		t.Fatalf("valid NewJoinRefill changed Hosting: got=%d want=%d", got, paidInitialReserved)
	}
	if err := grant.Release(); err != nil {
		t.Fatal(err)
	}
	if err := capacity.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	if got := paidReserved(t, fixture.Budget); got != 0 {
		t.Fatalf("bound controls retained Hosting: %d", got)
	}
	assertPaidBudgetFree(t, shared, paidSharedBudget)
}

func TestJoinPaidStockReopen(t *testing.T) {
	fixture := openPaidFixture(t)
	holder, root, binding := openPaidStockOwner(t, fixture, 0, 2)
	deadline := time.Now().UTC().Add(2 * time.Minute).Truncate(time.Second)
	hello := paidHelloFor(fixture, binding, 0x61, deadline)
	present, err := JoinPresentation(holder, hello, nil)
	if err != nil {
		t.Fatal(err)
	}
	first, err := present(t.Context())
	if err != nil || len(first) != joinClosedTokenBytes {
		t.Fatalf("first presentation: len=%d err=%v", len(first), err)
	}
	if err := holder.Close(); err != nil {
		t.Fatal(err)
	}
	clear(first)
	reopened, err := stock.OpenRetained(root, admission.AllocationUser, func() (admission.AuthorityFacts, time.Time, error) {
		return paidFacts(fixture.Signed)
	})
	if err != nil {
		t.Fatal(err)
	}
	var shortage *channel.RefillShortage
	hello2 := paidHelloFor(fixture, binding, 0x62, deadline)
	present2, err := JoinPresentation(reopened, hello2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := present2(t.Context()); err == nil || len(raw) != 0 || errors.As(err, &shortage) ||
		errors.Is(err, admission.ErrStockUnavailable) {
		t.Fatalf("reopened presentation: raw=%d err=%v", len(raw), err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	exhausted, err := stock.OpenRetained(root, admission.AllocationUser, func() (admission.AuthorityFacts, time.Time, error) {
		return paidFacts(fixture.Signed)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer exhausted.Close()
	hello3 := paidHelloFor(fixture, binding, 0x63, deadline)
	present3, err := JoinPresentation(exhausted, hello3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := present3(t.Context()); err == nil || len(raw) != 0 || errors.As(err, &shortage) {
		t.Fatalf("second reopened presentation: raw=%d err=%v", len(raw), err)
	}
}

type paidRefillReserve struct {
	mu       sync.Mutex
	budget   *hosting.Budget
	original *hosting.Reservation
	finish   func(bool) (func() error, error)
	resolved bool
	group    func() error
	err      error
}

func (p *paidRefillReserve) reserve(ctx context.Context) func() (func() error, error) {
	return func() (func() error, error) {
		finish, err := p.budget.ReserveRefill(ctx, p.original, hosting.JointTraffic{
			Tx: paidInitialLimit, Rx: paidInitialLimit, Total: paidInitialLimit,
		})
		if err != nil {
			return nil, err
		}
		p.mu.Lock()
		p.finish = finish
		p.mu.Unlock()
		return func() error { return p.resolve(false) }, nil
	}
}

func (p *paidRefillReserve) resolve(exposed bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.resolved {
		return p.err
	}
	p.resolved = true
	if p.finish == nil {
		return nil
	}
	release, err := p.finish(exposed)
	p.err = err
	if release != nil {
		if exposed {
			p.group = release
		} else {
			p.err = errors.Join(p.err, release())
		}
	}
	return p.err
}

func paidInitialReserve(ctx context.Context, budget *hosting.Budget, hello ardp.Hello, original **hosting.Reservation) (func() error, error) {
	reservation, err := budget.Reserve(ctx, hosting.ReservationRequest{
		Work:        hosting.Traffic{Tx: paidWorkTraffic, Rx: paidWorkTraffic},
		Termination: hosting.Traffic{Tx: paidTerminationTraffic, Rx: paidTerminationTraffic},
		WorkUntil:   hello.Deadline, HoldUntil: hello.Deadline.Add(5 * time.Second),
		RequiredWork: hosting.JointTraffic{Tx: paidInitialLimit, Rx: paidInitialLimit, Total: paidInitialLimit},
	})
	if err != nil {
		return nil, err
	}
	*original = reservation
	return reservation.ReleaseJoined, nil
}

func TestJoinPaidOwnerCustody(t *testing.T) {
	fixture := openPaidFixture(t)
	holder, _, binding := openPaidStockOwner(t, fixture, 0, 3)
	deadline := time.Now().UTC().Add(2 * time.Minute).Truncate(time.Second)
	hello := paidHelloFor(fixture, binding, 0x71, deadline)
	receiverRoot := t.TempDir()
	receiver, err := receiving.Open(receiverRoot, binding, func() (receiving.Observation, error) {
		return paidObservation(fixture.Signed, binding)
	})
	if err != nil {
		t.Fatal(err)
	}
	var original *hosting.Reservation
	present, err := JoinPresentation(holder, hello, nil)
	if err != nil {
		t.Fatal(err)
	}
	token1, err := present(t.Context())
	if err != nil || len(token1) != joinClosedTokenBytes {
		t.Fatalf("initial token: len=%d err=%v", len(token1), err)
	}
	token1Copy := bytes.Clone(token1)
	grant1, err := receiver.Accept(t.Context(), admission.ForwardClass, token1, hello.Deadline, func() (func() error, error) {
		return paidInitialReserve(t.Context(), fixture.Budget, hello, &original)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := paidReserved(t, fixture.Budget); got != paidInitialReserved {
		t.Fatalf("initial reservation: got=%d want=%d", got, paidInitialReserved)
	}
	if !grant1.HoldsReservation() || grant1.Allowance().Bytes() != paidInitialLimit || grant1.Allowance().Deadline() != hello.Deadline {
		t.Fatalf("initial grant: holds=%v bytes=%d deadline=%v", grant1.HoldsReservation(), grant1.Allowance().Bytes(), grant1.Allowance().Deadline())
	}
	var replay *hosting.Reservation
	replayed := 0
	if _, err := receiver.Accept(t.Context(), admission.ForwardClass, token1Copy, hello.Deadline, func() (func() error, error) {
		var reserveErr error
		release, reserveErr := paidInitialReserve(t.Context(), fixture.Budget, hello, &replay)
		if reserveErr != nil {
			return nil, reserveErr
		}
		return func() error { replayed++; return release() }, nil
	}); err == nil {
		t.Fatal("spent token accepted twice")
	}
	if replayed != 1 || replay == nil {
		t.Fatalf("spent token did not return pre-spend reservation: calls=%d", replayed)
	}
	if got := paidReserved(t, fixture.Budget); got != paidInitialReserved {
		t.Fatalf("spent replay changed reservation: %d", got)
	}
	clear(token1Copy)
	hello2 := paidHelloFor(fixture, binding, 0x72, deadline)
	present2, err := JoinPresentation(holder, hello2, nil)
	if err != nil {
		t.Fatal(err)
	}
	token2, err := present2(t.Context())
	if err != nil || len(token2) != joinClosedTokenBytes {
		t.Fatalf("refill token: len=%d err=%v", len(token2), err)
	}
	token2Copy := bytes.Clone(token2)
	unexpected := 0
	for _, remaining := range []uint64{0, paidInitialLimit + 1, paidInitialLimit * 2} {
		if _, err := receiver.Refill(t.Context(), grant1, remaining, token2, func() (func() error, error) {
			unexpected++
			return nil, errors.New("invalid balance reserved")
		}); err == nil || unexpected != 0 {
			t.Fatalf("invalid refill balance %d: err=%v reserved=%d", remaining, err, unexpected)
		}
	}
	wrong := bytes.Clone(token2Copy)
	wrong[len(wrong)-1] ^= 0x80
	if _, err := receiver.Refill(t.Context(), grant1, 1<<20, wrong, func() (func() error, error) {
		unexpected++
		return nil, errors.New("wrong token reserved")
	}); err == nil || unexpected != 0 {
		t.Fatalf("wrong refill token: err=%v reserved=%d", err, unexpected)
	}
	clear(wrong)
	first := &paidRefillReserve{budget: fixture.Budget, original: original}
	grant2, err := receiver.Refill(t.Context(), grant1, 1<<20, token2, first.reserve(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	if err := first.resolve(true); err != nil {
		t.Fatal(err)
	}
	if grant2.Allowance().Bytes() != (1<<20)+paidInitialLimit || grant2.Allowance().Deadline() != hello.Deadline || !grant2.HoldsReservation() {
		t.Fatalf("refill grant: bytes=%d deadline=%v", grant2.Allowance().Bytes(), grant2.Allowance().Deadline())
	}
	if got := paidReserved(t, fixture.Budget); got != paidInitialReserved+paidRefillReserved {
		t.Fatalf("refill reservation: got=%d", got)
	}
	if _, err := receiver.Refill(t.Context(), grant1, 1<<20, token2, func() (func() error, error) {
		unexpected++
		return nil, errors.New("successor reserved")
	}); err == nil || unexpected != 0 {
		t.Fatalf("second successor: err=%v reserved=%d", err, unexpected)
	}
	replayRefill := &paidRefillReserve{budget: fixture.Budget, original: original}
	if _, err := receiver.Refill(t.Context(), grant2, 1<<20, token2Copy, replayRefill.reserve(t.Context())); err == nil {
		t.Fatal("replayed refill token accepted")
	}
	if err := replayRefill.resolve(false); err != nil {
		t.Fatal(err)
	}
	if got := paidReserved(t, fixture.Budget); got != paidInitialReserved+paidRefillReserved {
		t.Fatalf("replayed refill changed reservation: %d", got)
	}
	clear(token2Copy)
	clear(token2)
	hello3 := paidHelloFor(fixture, binding, 0x73, deadline)
	present3, err := JoinPresentation(holder, hello3, nil)
	if err != nil {
		t.Fatal(err)
	}
	token3, err := present3(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	second := &paidRefillReserve{budget: fixture.Budget, original: original}
	grant3, err := receiver.Refill(t.Context(), grant2, 2<<20, token3, second.reserve(t.Context()))
	clear(token3)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.resolve(true); err != nil {
		t.Fatal(err)
	}
	if grant3.Allowance().Bytes() != (2<<20)+paidInitialLimit || grant3.Allowance().Deadline() != hello.Deadline {
		t.Fatalf("second refill grant: bytes=%d deadline=%v", grant3.Allowance().Bytes(), grant3.Allowance().Deadline())
	}
	if got := paidReserved(t, fixture.Budget); got != paidInitialReserved+2*paidRefillReserved {
		t.Fatalf("second refill reservation: got=%d", got)
	}
	if err := receiver.Close(); err != nil {
		t.Fatal(err)
	}
	if got := paidReserved(t, fixture.Budget); got != paidInitialReserved+2*paidRefillReserved {
		t.Fatalf("receiver close returned reservation: %d", got)
	}
	if err := original.ReleaseJoined(); err == nil {
		t.Fatal("premature original return succeeded")
	}
	if got := paidReserved(t, fixture.Budget); got != paidInitialReserved+2*paidRefillReserved {
		t.Fatalf("premature original return changed coverage: %d", got)
	}
	if first.group == nil {
		t.Fatal("missing joined refill return")
	}
	if err := first.group(); err != nil {
		t.Fatal(err)
	}
	if err := first.group(); err != nil {
		t.Fatalf("repeated joined return: %v", err)
	}
	if err := original.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	if err := original.ReleaseJoined(); err != nil {
		t.Fatalf("repeated original return: %v", err)
	}
	if got := paidReserved(t, fixture.Budget); got != 0 {
		t.Fatalf("owner custody retained reservation: %d", got)
	}
	if err := second.resolve(true); err != nil {
		t.Fatal(err)
	}
	if err := grant3.Release(); err != nil {
		t.Fatal(err)
	}
	if err := grant2.Release(); err != nil {
		t.Fatal(err)
	}
	if err := grant1.Release(); err != nil {
		t.Fatal(err)
	}
}

type paidReservePause struct {
	fixture *paidFixture
	target  uint64
	armed   atomic.Bool
	reached chan struct{}
	release chan struct{}
}

func (p *paidReservePause) observer(index int, binding receiving.Receiver) func() (receiving.Observation, error) {
	if index != 0 {
		return func() (receiving.Observation, error) {
			return paidObservation(p.fixture.Signed, binding)
		}
	}
	return func() (receiving.Observation, error) {
		if p.armed.Load() {
			view, err := p.fixture.Budget.Observe(context.Background())
			if err == nil && view.ReservedBytes >= p.target && p.armed.CompareAndSwap(true, false) {
				close(p.reached)
				<-p.release
			}
		}
		return paidObservation(p.fixture.Signed, binding)
	}
}

func TestJoinPaidAuthorityChangeStopsExchange(t *testing.T) {
	fixture := openPaidFixture(t)
	pause := &paidReservePause{
		fixture: fixture, target: 2*paidInitialReserved + paidRefillReserved,
		reached: make(chan struct{}), release: make(chan struct{}),
	}
	var pauseOnce sync.Once
	releasePause := func() { pauseOnce.Do(func() { close(pause.release) }) }
	defer releasePause()
	fixture.observe = pause.observer
	gate := make(chan struct{})
	var gateOnce sync.Once
	releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
	defer releaseGate()
	p := openPaidPairFixture(t, fixture, [2]uint32{4, 4}, paidQueueBudget, func(t *testing.T, _ *paidPair, side *paidSide) (net.Conn, net.Conn, bool) {
		if side.index == 1 {
			original := side.refillFn
			side.refillFn = func(ctx context.Context, remaining uint64, raw []byte) (uint64, error) {
				select {
				case <-gate:
				case <-ctx.Done():
					return 0, ctx.Err()
				}
				return original(ctx, remaining, raw)
			}
		}
		holderEnd, relayEnd := net.Pipe()
		return holderEnd, relayEnd, true
	})
	pause.armed.Store(true)
	done := make(chan error, 1)
	go func() { done <- p.transferOneErr(0, 24<<20) }()
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	transferDone := false
	var transferErr error
waitPause:
	for {
		select {
		case <-pause.reached:
			break waitPause
		case err := <-done:
			if err != nil {
				p.cancel()
				t.Fatalf("transfer stopped before refill reserve pause: %v", err)
			}
			transferDone, transferErr = true, nil
			done = nil
		case <-p.ctx.Done():
			t.Fatal("paid pair retired before refill reserve pause", p.ctx.Err())
		case <-timer.C:
			p.cancel()
			t.Fatal("refill reserve did not reach authority pause")
		}
	}
	if got := paidReserved(t, fixture.Budget); got != 2*paidInitialReserved+paidRefillReserved {
		t.Fatalf("authority pause before refill reservation: got=%d want=%d", got, 2*paidInitialReserved+paidRefillReserved)
	}
	next := fixture.Signed.Spec
	next.Number++
	next.Previous = fixture.Bindings[0].StateDigest
	next.Seed[0]++
	successor, err := epochfixture.BuildClosed(next)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.Signed.State.AcceptEpoch(t.Context(), successor.Epoch.Raw, successor.Epoch.Inputs, successor.Epoch.Materials); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.Signed.State.AcceptClosedProfile(successor.Profile); err != nil {
		t.Fatal(err)
	}
	releasePause()
	releaseGate()
	if !transferDone {
		select {
		case transferErr = <-done:
		case <-time.After(20 * time.Second):
			p.cancel()
			t.Fatal("authority change during reserve did not stop the transfer")
		}
	}
	if transferErr == nil {
		t.Fatal("authority change during reserve did not stop the exchange")
	}
	p.waitEnd(t)
	for _, side := range p.sides {
		used, waitErr, wire := paidFailedAccounting(t, side)
		if waitErr == nil || side.serveErr == nil {
			t.Fatalf("authority change side %d: wait=%v serve=%v used=%d charged=%d wire=%d",
				side.index, waitErr, side.serveErr, used, side.charged, wire)
		}
		grants := side.grantsCopy()
		if len(grants) != 1 || side.acceptCount() != 0 || len(side.admitFrames()) > 1 ||
			side.tokenCount() < 1 || side.tokenCount() > 2 {
			t.Fatalf("authority change side %d installed refill: grants=%d tokens=%d admit=%d accept=%d",
				side.index, len(grants), side.tokenCount(), len(side.admitFrames()), side.acceptCount())
		}
		if got := side.refill.Current().Allowance().Bytes(); got != paidInitialLimit {
			t.Fatalf("authority change side %d exposed increment: %d", side.index, got)
		}
	}
	if p.sides[0].refillErr == nil {
		t.Fatal("authority change during reserve did not reach the receiving owner")
	}
	if got := paidReserved(t, fixture.Budget); got != 2*paidInitialReserved {
		t.Fatalf("authority change retained unspent refill coverage: got=%d want=%d", got, 2*paidInitialReserved)
	}
	finishPaidFailedPair(t, p, 2*paidInitialReserved, func(side *paidSide, grants []receiving.Grant) {
		if len(grants) != 1 || side.acceptCount() != 0 || len(side.admitFrames()) > 1 ||
			side.tokenCount() < 1 || side.tokenCount() > 2 {
			t.Fatalf("authority change side %d: grants=%d tokens=%d admit=%d accept=%d",
				side.index, len(grants), side.tokenCount(), len(side.admitFrames()), side.acceptCount())
		}
	})
}

func drivePaidRefillFailure(t *testing.T, p *paidPair) error {
	t.Helper()
	for round := range 24 {
		if err := p.transferOneErr(round%2, 1<<20); err != nil {
			return err
		}
	}
	return nil
}

// paidFailedAccounting checks the failed-pair contract from observed writes.
// Every selected/started output frame is charged fully even when its physical
// write failed; only Unstarted rolls back. A complete peer frame may meanwhile
// be delivered on wire without being accepted after the reader's currentness
// check, so the accounted bytes can trail attempted output by at most that one
// maximum frame. This is tighter and causal for any scheduler.
func paidFailedAccounting(t *testing.T, side *paidSide) (uint64, error, uint64) {
	t.Helper()
	if side.holderWire == nil || side.relayWire == nil {
		t.Fatal("paid failed accounting requires plain wires")
	}
	used, waitErr := side.stream.Wait()
	wire := uint64(role.AdmissionWireBytes) + side.wireBytes()
	maxFrame := uint64(ardp.HeaderSize + ardp.MaximumJoinBytes)
	check := func(owner string, accounted, extra uint64) {
		if accounted > wire+extra {
			t.Fatalf("failed pair side %d %s accounted beyond attempted output: accounted=%d base=%d extra=%d",
				side.index, owner, accounted, wire, extra)
		}
		if wire+extra-accounted > maxFrame {
			t.Fatalf("failed pair side %d %s missing more than one unaccepted frame: accounted=%d base=%d extra=%d",
				side.index, owner, accounted, wire, extra)
		}
	}
	check("holder", used, side.holderWire.writeExtra())
	check("relay", side.charged, side.relayWire.writeExtra())
	return used, waitErr, wire
}

func finishPaidFailedPair(t *testing.T, p *paidPair, wantReserved uint64, check func(*paidSide, []receiving.Grant)) {
	t.Helper()
	for _, side := range p.sides {
		used, waitErr, wire := paidFailedAccounting(t, side)
		if waitErr == nil || side.serveErr == nil {
			t.Fatalf("failed pair side %d: wait=%v serve=%v used=%d charged=%d wire=%d",
				side.index, waitErr, side.serveErr, used, side.charged, wire)
		}
		grants := side.grantsCopy()
		if check != nil {
			check(side, grants)
		}
	}
	if got := paidReserved(t, p.fixture.Budget); got != wantReserved {
		t.Fatalf("failed pair coverage: got=%d want=%d", got, wantReserved)
	}
	if err := p.releaseGrants(); err != nil {
		t.Fatal("failed pair grant release", err)
	}
	if err := p.releaseCapacity(); err != nil {
		t.Fatal("failed pair capacity release", err)
	}
	if got := paidReserved(t, p.fixture.Budget); got != 0 {
		t.Fatalf("failed pair retained coverage: %d", got)
	}
	for _, side := range p.sides {
		assertPaidBudgetFree(t, side.queue, paidQueueBudget)
	}
	assertPaidBudgetFree(t, p.shared, paidSharedBudget)
}

func TestJoinPaidProviderRefusal(t *testing.T) {
	p := openPaidPairUnits(t, 4, 160)
	if got := paidReserved(t, p.fixture.Budget); got != 2*paidInitialReserved {
		t.Fatalf("limited Hosting initial coverage: %d", got)
	}
	failure := drivePaidRefillFailure(t, p)
	if failure == nil {
		t.Fatal("provider refusal did not stop the exchange")
	}
	p.waitEnd(t)
	var refused, exhausted bool
	for _, side := range p.sides {
		if side.refillErr != nil {
			refused = true
			exhausted = exhausted || errors.Is(side.refillErr, hosting.ErrCapacity)
		}
		if len(side.admitFrames()) > 1 || side.acceptCount() != 0 {
			t.Fatalf("provider refusal side %d exchanged: admit=%d accept=%d", side.index, len(side.admitFrames()), side.acceptCount())
		}
		hello := paidHelloFor(p.fixture, side.binding, byte(0x81+side.index), side.deadline)
		present, err := JoinPresentation(side.holder, hello, nil)
		if err != nil {
			t.Fatal(err)
		}
		fresh, err := present(t.Context())
		if err != nil || len(fresh) != joinClosedTokenBytes {
			t.Fatalf("provider refusal side %d fresh presentation: len=%d err=%v", side.index, len(fresh), err)
		}
		for i := 0; i < side.tokenCount(); i++ {
			if bytes.Equal(fresh, side.tokenCopy(i)) {
				t.Fatalf("provider refusal side %d returned a spent presentation %d", side.index, i)
			}
		}
		clear(fresh)
	}
	if !refused || !exhausted {
		t.Fatal("provider refusal lost the exhausted capacity error")
	}
	finishPaidFailedPair(t, p, 2*paidInitialReserved, func(side *paidSide, grants []receiving.Grant) {
		if len(grants) != 1 || side.tokenCount() < 1 || side.tokenCount() > 2 ||
			len(side.admitFrames()) > 1 || side.acceptCount() != 0 {
			t.Fatalf("provider refusal side %d: tokens=%d grants=%d admit=%d accept=%d",
				side.index, side.tokenCount(), len(grants), len(side.admitFrames()), side.acceptCount())
		}
	})
}

func TestJoinPaidTokenAndBalanceRejections(t *testing.T) {
	for _, failure := range []string{"wrong-token", "replay-token", "wrong-balance"} {
		t.Run(failure, func(t *testing.T) {
			p := openPaidPairHook(t, 8, func(_ int, side *paidSide) {
				originalPresent := side.present
				originalRefill := side.refillFn
				switch failure {
				case "wrong-token":
					side.present = func(ctx context.Context) ([]byte, error) {
						raw, err := originalPresent(ctx)
						if err != nil {
							return nil, err
						}
						out := bytes.Clone(raw)
						out[len(out)-1] ^= 0x80
						clear(raw)
						return out, nil
					}
				case "replay-token":
					var mu sync.Mutex
					calls := 0
					used := side.tokenCopy(0)
					side.present = func(ctx context.Context) ([]byte, error) {
						raw, err := originalPresent(ctx)
						if err != nil {
							return nil, err
						}
						mu.Lock()
						calls++
						call := calls
						mu.Unlock()
						if call == 1 {
							clear(raw)
							return bytes.Clone(used), nil
						}
						return raw, nil
					}
				case "wrong-balance":
					side.refillFn = func(ctx context.Context, remaining uint64, raw []byte) (uint64, error) {
						next, err := originalRefill(ctx, remaining, raw)
						if err == nil {
							next++
						}
						return next, err
					}
				}
			})
			if drivePaidRefillFailure(t, p) == nil {
				t.Fatalf("%s did not stop the exchange", failure)
			}
			p.waitEnd(t)
			switch failure {
			case "wrong-token", "replay-token":
				tokens, admits, refusals := 0, 0, 0
				finishPaidFailedPair(t, p, 2*paidInitialReserved, func(side *paidSide, grants []receiving.Grant) {
					if len(grants) != 1 || side.tokenCount() < 1 || side.tokenCount() > 2 || side.acceptCount() != 0 {
						t.Fatalf("%s side %d: tokens=%d grants=%d admit=%d accept=%d",
							failure, side.index, side.tokenCount(), len(grants), len(side.admitFrames()), side.acceptCount())
					}
					tokens += side.tokenCount()
					admits += len(side.admitFrames())
					if side.refillErr != nil {
						refusals++
					}
				})
				if tokens < 3 || tokens > 4 || admits < 1 || admits > 2 || refusals == 0 {
					t.Fatalf("%s aggregate: tokens=%d admits=%d refusals=%d", failure, tokens, admits, refusals)
				}
			case "wrong-balance":
				var refills uint64
				tokens, admits := 0, 0
				for _, side := range p.sides {
					used, waitErr, wire := paidFailedAccounting(t, side)
					if waitErr == nil || side.serveErr == nil {
						t.Fatalf("wrong-balance side %d accounting: wait=%v serve=%v used=%d charged=%d wire=%d",
							side.index, waitErr, side.serveErr, used, side.charged, wire)
					}
					grants := side.grantsCopy()
					if side.tokenCount() < 1 || side.tokenCount() > 2 || side.acceptCount() != 0 {
						t.Fatalf("wrong-balance side %d: tokens=%d accept=%d", side.index, side.tokenCount(), side.acceptCount())
					}
					tokens += side.tokenCount()
					admits += len(side.admitFrames())
					if len(grants) == 2 {
						refills++
					} else if len(grants) != 1 {
						t.Fatalf("wrong-balance side %d grants=%d", side.index, len(grants))
					}
				}
				if refills == 0 || refills > 2 || tokens < 3 || admits < 1 || admits > 2 {
					t.Fatalf("wrong-balance aggregate: refills=%d tokens=%d admits=%d", refills, tokens, admits)
				}
				want := 2*paidInitialReserved + refills*paidRefillReserved
				if got := paidReserved(t, p.fixture.Budget); got != want {
					t.Fatalf("wrong-balance coverage: got=%d want=%d", got, want)
				}
				if err := p.releaseGrants(); err != nil {
					t.Fatal(err)
				}
				if err := p.releaseCapacity(); err != nil {
					t.Fatal(err)
				}
				if got := paidReserved(t, p.fixture.Budget); got != 0 {
					t.Fatalf("wrong-balance retained coverage: %d", got)
				}
				for _, side := range p.sides {
					assertPaidBudgetFree(t, side.queue, paidQueueBudget)
				}
				assertPaidBudgetFree(t, p.shared, paidSharedBudget)
			}
		})
	}
}

func TestJoinPaidEarlyGrantAndCapacityRelease(t *testing.T) {
	p := openPaidPair(t, 4)
	if err := p.sides[0].initial.Release(); err != nil {
		t.Fatal(err)
	}
	if err := p.sides[0].capacity.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	if got := paidReserved(t, p.fixture.Budget); got != 2*paidInitialReserved {
		t.Fatalf("early return before join changed coverage: %d", got)
	}
	for dir := range 2 {
		p.transferOne(t, dir, 1<<20)
	}
	p.assertLiveBounds(t)
	if got := paidReserved(t, p.fixture.Budget); got != 2*paidInitialReserved {
		t.Fatalf("early return during active pair changed coverage: %d", got)
	}
	p.finish(t)
	if got := paidReserved(t, p.fixture.Budget); got != paidInitialReserved {
		t.Fatalf("joined early return coverage: got=%d want=%d", got, paidInitialReserved)
	}
	if err := p.releaseGrants(); err != nil {
		t.Fatal(err)
	}
	if err := p.releaseCapacity(); err != nil {
		t.Fatal(err)
	}
	if got := paidReserved(t, p.fixture.Budget); got != 0 {
		t.Fatalf("early return retained coverage: %d", got)
	}
	for _, side := range p.sides {
		if side.tokenCount() != 1 || len(side.grantsCopy()) != 1 {
			t.Fatalf("early return side %d changed exchanges", side.index)
		}
		assertPaidBudgetFree(t, side.queue, paidQueueBudget)
	}
	assertPaidBudgetFree(t, p.shared, paidSharedBudget)
}

func drivePaidRefillFailureAsync(p *paidPair) <-chan error {
	done := make(chan error, 1)
	go func() {
		for round := range 24 {
			if err := p.transferOneErr(round%2, 1<<20); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	return done
}

func paidFreshPresentation(t *testing.T, side *paidSide, tag byte) {
	t.Helper()
	hello := paidHelloFor(side.fixture, side.binding, tag, side.deadline)
	present, err := JoinPresentation(side.holder, hello, nil)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := present(t.Context())
	if err != nil || len(fresh) != joinClosedTokenBytes {
		t.Fatalf("fresh presentation side %d: len=%d err=%v", side.index, len(fresh), err)
	}
	for i := 0; i < side.tokenCount(); i++ {
		if bytes.Equal(fresh, side.tokenCopy(i)) {
			t.Fatalf("fresh presentation side %d repeated token %d", side.index, i)
		}
	}
	clear(fresh)
}

func TestJoinPaidHeldAndPartialAdmit(t *testing.T) {
	for _, mode := range []string{"held", "partial"} {
		t.Run(mode, func(t *testing.T) {
			p := openPaidPair(t, 8)
			held := make(chan struct{}, 2)
			var mu sync.Mutex
			once := map[int]bool{}
			for _, side := range p.sides {
				index := side.index
				side.holderWire.setWriteHook(func(b []byte) (int, error, bool) {
					if len(b) < 7 || b[6] != ardp.KindAdmit {
						return 0, nil, false
					}
					if mode == "held" {
						select {
						case held <- struct{}{}:
						default:
						}
						select {
						case <-p.ctx.Done():
							return 0, p.ctx.Err(), true
						}
					}
					mu.Lock()
					if once[index] {
						mu.Unlock()
						return 0, nil, false
					}
					once[index] = true
					mu.Unlock()
					return 10, io.ErrShortWrite, true
				})
			}
			done := drivePaidRefillFailureAsync(p)
			if mode == "held" {
				timer := time.NewTimer(20 * time.Second)
				defer timer.Stop()
				select {
				case <-held:
				case <-timer.C:
					p.cancel()
					t.Fatal("ADMIT write was not held")
				}
				if got := paidReserved(t, p.fixture.Budget); got != 2*paidInitialReserved {
					t.Fatalf("held ADMIT reserved refill before delivery: %d", got)
				}
				p.cancel()
			}
			var failure error
			select {
			case failure = <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("held or partial ADMIT transfer did not stop")
			}
			if failure == nil {
				t.Fatalf("%s ADMIT did not stop the exchange", mode)
			}
			p.waitEnd(t)
			tokens, admits := 0, 0
			for _, side := range p.sides {
				if len(side.grantsCopy()) != 1 || side.acceptCount() != 0 {
					t.Fatalf("%s side %d advanced refill: grants=%d accept=%d",
						mode, side.index, len(side.grantsCopy()), side.acceptCount())
				}
				tokens += side.tokenCount()
				admits += len(side.admitFrames())
				if side.tokenCount() == 2 {
					paidFreshPresentation(t, side, byte(0x91+side.index))
				}
			}
			if tokens < 3 || tokens > 4 || admits < 1 || admits > 2 {
				t.Fatalf("%s aggregate: tokens=%d admits=%d", mode, tokens, admits)
			}
			finishPaidFailedPair(t, p, 2*paidInitialReserved, func(side *paidSide, grants []receiving.Grant) {
				if len(grants) != 1 || side.acceptCount() != 0 || side.tokenCount() < 1 || side.tokenCount() > 2 {
					t.Fatalf("%s side %d state: tokens=%d grants=%d accept=%d",
						mode, side.index, side.tokenCount(), len(grants), side.acceptCount())
				}
			})
		})
	}
}

func TestJoinPaidExhaustionAfterSuccess(t *testing.T) {
	p := openPaidPairTokens(t, [2]uint32{2, 8})
	type readResult struct {
		received int
		bad      bool
		err      error
	}
	readDone := make(chan readResult, 1)
	go func() {
		var result readResult
		buf := make([]byte, 64<<10)
		for {
			n, err := p.sides[1].stream.Read(buf)
			for _, b := range buf[:n] {
				if b != 0x5a {
					result.bad = true
				}
				result.received++
			}
			if err != nil {
				result.err = err
				readDone <- result
				return
			}
		}
	}()
	sent := 0
	chunk := bytes.Repeat([]byte{0x5a}, 64<<10)
	var writeErr error
	for range 1200 {
		n, err := p.sides[0].stream.Write(chunk)
		sent += n
		if err != nil {
			writeErr = err
			break
		}
		if n != len(chunk) {
			t.Fatalf("exhaustion short write without error: %d", n)
		}
	}
	if writeErr == nil {
		t.Fatal("final exhaustion did not stop the exchange")
	}
	var shortage *channel.RefillShortage
	if !errors.Is(writeErr, channel.ErrJoinCapacity) || !errors.As(writeErr, &shortage) ||
		shortage.Cause == nil || !errors.Is(writeErr, admission.ErrStockUnavailable) {
		t.Fatalf("exhaustion outcome: %v", writeErr)
	}
	var result readResult
	select {
	case result = <-readDone:
	case <-time.After(20 * time.Second):
		t.Fatal("exhaustion reader did not finish")
	}
	if result.bad || result.received != sent || result.err == nil {
		t.Fatalf("exhaustion delivery: received=%d sent=%d bad=%v err=%v", result.received, sent, result.bad, result.err)
	}
	p.waitEnd(t)
	var refills uint64
	for _, side := range p.sides {
		used, waitErr, wire := paidFailedAccounting(t, side)
		if waitErr == nil || side.serveErr == nil {
			t.Fatalf("exhaustion side %d accounting: wait=%v serve=%v used=%d charged=%d wire=%d",
				side.index, waitErr, side.serveErr, used, side.charged, wire)
		}
		grants := side.grantsCopy()
		if len(grants) < 1 {
			t.Fatalf("exhaustion side %d missing grants", side.index)
		}
		refills += uint64(len(grants) - 1)
		if side.index == 0 {
			if !errors.Is(waitErr, channel.ErrJoinCapacity) || !errors.As(waitErr, &shortage) ||
				shortage.Cause == nil || !errors.Is(waitErr, admission.ErrStockUnavailable) {
				t.Fatalf("exhaustion retained cause: %v", waitErr)
			}
			if side.tokenCount() != 2 || len(grants) != 2 || len(side.admitFrames()) != 1 || side.acceptCount() != 1 {
				t.Fatalf("exhaustion side 0: tokens=%d grants=%d admit=%d accept=%d",
					side.tokenCount(), len(grants), len(side.admitFrames()), side.acceptCount())
			}
			closed := false
			for _, frame := range append(side.holderWire.kindFrames(ardp.KindClose), side.relayWire.kindFrames(ardp.KindClose)...) {
				if len(frame) > ardp.HeaderSize && frame[ardp.HeaderSize] == 2 {
					closed = true
				}
			}
			if !closed {
				t.Fatal("exhaustion did not emit CLOSE(2)")
			}
			hello := paidHelloFor(p.fixture, side.binding, 0xa1, side.deadline)
			present, err := JoinPresentation(side.holder, hello, nil)
			if err != nil {
				t.Fatal(err)
			}
			if raw, err := present(t.Context()); err == nil || len(raw) != 0 || !errors.As(err, &shortage) {
				t.Fatalf("exhaustion retried presentation: raw=%d err=%v", len(raw), err)
			}
		} else if side.tokenCount() > len(grants)+1 {
			t.Fatalf("exhaustion peer side presented too often: tokens=%d grants=%d", side.tokenCount(), len(grants))
		}
	}
	want := 2*paidInitialReserved + refills*paidRefillReserved
	if got := paidReserved(t, p.fixture.Budget); got != want {
		t.Fatalf("exhaustion coverage: got=%d want=%d refills=%d", got, want, refills)
	}
	if err := p.releaseGrants(); err != nil {
		t.Fatal(err)
	}
	if err := p.releaseCapacity(); err != nil {
		t.Fatal(err)
	}
	if got := paidReserved(t, p.fixture.Budget); got != 0 {
		t.Fatalf("exhaustion retained coverage: %d", got)
	}
	for _, side := range p.sides {
		assertPaidBudgetFree(t, side.queue, paidQueueBudget)
	}
	assertPaidBudgetFree(t, p.shared, paidSharedBudget)
}

func TestJoinPaidDurableRootsReopen(t *testing.T) {
	const perDirection = 10 << 20
	p := openPaidPair(t, 4)
	sent := [2]int{}
	first := 0
	const chunk = 1 << 20
	for sent[0] < perDirection || sent[1] < perDirection {
		dir := first
		if sent[dir] >= perDirection {
			dir = 1 - dir
		}
		n := min(perDirection-sent[dir], chunk)
		p.transferOne(t, dir, n)
		sent[dir] += n
		first = 1 - first
	}
	p.waitRefillsSettled(t)
	p.assertStableAccounting(t)
	p.finish(t)
	var want uint64 = 2 * paidInitialReserved
	for _, side := range p.sides {
		want += uint64(len(side.grantsCopy())-1) * paidRefillReserved
	}
	if got := paidReserved(t, p.fixture.Budget); got != want {
		t.Fatalf("durable roots coverage before reopen: got=%d want=%d", got, want)
	}
	side := p.sides[0]
	if err := side.receiver.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := receiving.OpenRetained(side.receiverRoot, side.binding, func() (receiving.Observation, error) {
		return paidObservation(p.fixture.Signed, side.binding)
	})
	if err != nil {
		t.Fatal(err)
	}
	shared := channel.NewBudget(paidSharedBudget)
	capacity, err := pairing.ReserveInitialCapacity(shared, paidInitialLimit)
	if err != nil {
		t.Fatal(err)
	}
	oldToken := side.tokenCopy(0)
	if _, _, err := AcceptJoin(t.Context(), JoinAdmission{
		Owner: reopened, Receiver: side.binding, Hello: side.hello, Budget: p.fixture.Budget, Capacity: capacity,
		Work:        hosting.Traffic{Tx: paidWorkTraffic, Rx: paidWorkTraffic},
		Termination: hosting.Traffic{Tx: paidTerminationTraffic, Rx: paidTerminationTraffic},
	}, oldToken); err == nil {
		t.Fatal("reopened receiver accepted a spent token")
	}
	clear(oldToken)
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	assertPaidBudgetFree(t, shared, paidSharedBudget)
	if got := paidReserved(t, p.fixture.Budget); got != want {
		t.Fatalf("replay changed durable coverage: got=%d want=%d", got, want)
	}
	second, err := hosting.Open(p.fixture.BudgetRoot)
	if err != nil {
		t.Fatal(err)
	}
	view, err := second.Observe(t.Context())
	if err != nil || view.ReservedBytes != want {
		t.Fatalf("reopened Hosting observation: view=%+v err=%v want=%d", view, err, want)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.releaseGrants(); err != nil {
		t.Fatal(err)
	}
	if err := p.releaseCapacity(); err != nil {
		t.Fatal(err)
	}
	if got := paidReserved(t, p.fixture.Budget); got != 0 {
		t.Fatalf("durable roots retained coverage: %d", got)
	}
	for _, side := range p.sides {
		assertPaidBudgetFree(t, side.queue, paidQueueBudget)
	}
	assertPaidBudgetFree(t, p.shared, paidSharedBudget)
}

func TestJoinPaidHostingUncertainWrite(t *testing.T) {
	p := openPaidPair(t, 2)
	if got := paidReserved(t, p.fixture.Budget); got != 2*paidInitialReserved {
		t.Fatalf("uncertain fixture initial coverage: %d", got)
	}
	side := p.sides[0]
	hello := paidHelloFor(p.fixture, side.binding, 0xb2, side.deadline)
	present, err := JoinPresentation(side.holder, hello, nil)
	if err != nil {
		t.Fatal(err)
	}
	token, err := present(t.Context())
	if err != nil || len(token) != joinClosedTokenBytes {
		t.Fatalf("uncertain fixture refill token: len=%d err=%v", len(token), err)
	}
	pending := p.fixture.BudgetRoot + string(os.PathSeparator) + "budget.pending"
	if err := os.WriteFile(pending, []byte("interrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := side.refill.Refill(p.ctx, 1<<20, token); err == nil || !errors.Is(err, hosting.ErrUncertain) {
		t.Fatalf("uncertain JoinRefill: %v", err)
	}
	clear(token)
	if got := side.refill.Current().Allowance().Bytes(); got != paidInitialLimit {
		t.Fatalf("uncertain JoinRefill installed increment: %d", got)
	}
	if len(side.grantsCopy()) != 1 || len(side.admitFrames()) != 0 || side.acceptCount() != 0 {
		t.Fatalf("uncertain JoinRefill changed stream: grants=%d admit=%d accept=%d",
			len(side.grantsCopy()), len(side.admitFrames()), side.acceptCount())
	}
	hello3 := paidHelloFor(p.fixture, side.binding, 0xb3, side.deadline)
	present3, err := JoinPresentation(side.holder, hello3, nil)
	if err != nil {
		t.Fatal(err)
	}
	var shortage *channel.RefillShortage
	if raw, err := present3(t.Context()); err == nil || len(raw) != 0 || !errors.As(err, &shortage) {
		t.Fatalf("uncertain presentation returned: raw=%d err=%v", len(raw), err)
	}
	if err := os.Remove(pending); err != nil {
		t.Fatal(err)
	}
	reopened, err := hosting.Open(p.fixture.BudgetRoot)
	if err != nil {
		t.Fatal(err)
	}
	view, err := reopened.Observe(t.Context())
	if err != nil || view.ReservedBytes != 2*paidInitialReserved {
		t.Fatalf("uncertain reopen observation: view=%+v err=%v want=%d", view, err, 2*paidInitialReserved)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
}
