//go:build join_limits

package receiver

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

func editionPoolAuthority() role.Authority {
	now := time.Now().UTC().Truncate(time.Second)
	return role.Authority{
		Duty: network.RetainedDuty{
			Epoch:            network.EpochFacts{Network: [32]byte{1}, Digest: [32]byte{2}, Number: 3, ValidFrom: now.Add(-time.Hour), ValidUntil: now.Add(time.Hour)},
			Generation:       [32]byte{4},
			NodeID:           [32]byte{5},
			PublicKey:        [32]byte{6},
			FamilyID:         [32]byte{7},
			RecordGeneration: 8,
			RecordValidFrom:  now.Add(-time.Hour),
			RecordValidUntil: now.Add(time.Hour),
			Assignment:       "initiator",
			Endpoint:         "127.0.0.1:2000",
			CarrierProfile:   "ardents-carrier-tcp-tls-v2",
		},
		Profile: network.ProfileBinding{
			Network: [32]byte{1}, Generation: [32]byte{4}, EpochDigest: [32]byte{2}, Digest: [32]byte{9}, Epoch: 3,
			NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		},
	}
}

type editionPoolOpen struct {
	count int
}

func (o *editionPoolOpen) open(t *testing.T) func(context.Context) (*framing.Session, <-chan struct{}, func(), error) {
	t.Helper()
	return func(context.Context) (*framing.Session, <-chan struct{}, func(), error) {
		o.count++
		physical := newLifecycleConn(false)
		closed := make(chan struct{})
		close(closed)
		s := framing.PrepareNodeCarrier(context.Background(), physical, time.Now().Add(time.Minute), nil, false, framing.NewBudget(1<<20), framing.Handlers{})
		t.Cleanup(func() { _ = s.Close(); _ = physical.Close() })
		return s, closed, func() {}, nil
	}
}

// Reuse is limited to the checked directed pair with the exact original peer,
// duty, profile, selected Carrier and current Epoch activation. Any changed
// original fact retires the ready Carrier and opens a fresh one after the
// previous borrower joins.
func TestJoinLimitCarrierPoolReuseRequiresExactOriginalFacts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*role.Authority)
	}{
		{"peer", func(a *role.Authority) { a.Duty.NodeID[0]++ }},
		{"duty", func(a *role.Authority) { a.Duty.RecordGeneration++ }},
		{"carrier", func(a *role.Authority) { a.Duty.CarrierProfile = "ardents-carrier-quic-v2" }},
		{"endpoint", func(a *role.Authority) { a.Duty.Endpoint = "127.0.0.1:2001" }},
		{"activation-digest", func(a *role.Authority) { a.Duty.Epoch.Digest[0]++ }},
		{"activation-window", func(a *role.Authority) { a.Duty.Epoch.ValidUntil = a.Duty.Epoch.ValidUntil.Add(-time.Minute) }},
		{"profile", func(a *role.Authority) { a.Profile.Digest[0]++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pool nodePool
			opened := &editionPoolOpen{}
			validate := func() error { return nil }
			a := editionPoolAuthority()
			first, err := pool.borrow(t.Context(), a, validate, opened.open(t))
			if err != nil {
				t.Fatal(err)
			}
			if opened.count != 1 {
				t.Fatal("first borrow did not open")
			}
			again, err := pool.borrow(t.Context(), a, validate, opened.open(t))
			if err != nil || again != first || opened.count != 1 {
				t.Fatalf("unchanged checked Carrier was not reused: %v %d", err, opened.count)
			}
			if err := again.release(); err != nil {
				t.Fatal(err)
			}
			changed := a
			tc.mutate(&changed)
			type result struct {
				entry *pooledCarrier
				err   error
			}
			done := make(chan result, 1)
			go func() {
				entry, err := pool.borrow(t.Context(), changed, validate, opened.open(t))
				done <- result{entry, err}
			}()
			if err := first.release(); err != nil && !strings.Contains(err.Error(), "route pooled binding changed") {
				t.Fatal(err)
			}
			var next result
			select {
			case next = <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("changed duty/profile did not retire the pooled Carrier")
			}
			if next.err != nil || next.entry == first || opened.count != 2 {
				t.Fatalf("changed original fact reused a Carrier: %v count=%d", next.err, opened.count)
			}
			if err := next.entry.release(); err != nil {
				t.Fatal(err)
			}
			if err := pool.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Rejected current-authority validation neither dials nor touches a ready
// checked entry; a later valid observation may still reuse that exact entry.
func TestJoinLimitCarrierPoolValidationFailureDoesNotTouchReadyCarrier(t *testing.T) {
	var pool nodePool
	opened := &editionPoolOpen{}
	a := editionPoolAuthority()
	first, err := pool.borrow(t.Context(), a, func() error { return nil }, opened.open(t))
	if err != nil {
		t.Fatal(err)
	}
	lost := errors.New("original peer authority changed")
	if _, err := pool.borrow(t.Context(), a, func() error { return lost }, opened.open(t)); !errors.Is(err, lost) {
		t.Fatalf("validation failure = %v", err)
	}
	if opened.count != 1 {
		t.Fatal("failed validation dialed or replaced a ready Carrier")
	}
	again, err := pool.borrow(t.Context(), a, func() error { return nil }, opened.open(t))
	if err != nil || again != first || opened.count != 1 {
		t.Fatal("validation failure disturbed the checked ready Carrier", err, opened.count)
	}
	if err := again.release(); err != nil {
		t.Fatal(err)
	}
	if err := first.release(); err != nil {
		t.Fatal(err)
	}
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
}
