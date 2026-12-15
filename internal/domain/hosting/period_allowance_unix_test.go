//go:build linux || darwin

package hosting

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
)

func TestSampleRechecksPeriodAtTransfer(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	end := now.Add(time.Hour)
	*now = end.Add(-time.Millisecond)
	if view, err := owner.Observe(t.Context()); err != nil || view.Protect {
		t.Fatal(view, err)
	}
	// Both the lease observation and the post-commit observation precede
	// expiry. The same measurement is still fresh at transfer.
	owner.now = func() time.Time {
		current := *now
		*now = now.Add(time.Millisecond / 2)
		return current
	}
	sample, err := owner.Sample(t.Context(), time.Second)
	want := Observation{UsedBytes: 100, Protect: true, Drain: true}
	if err != nil || sample.Observation() != want || !sample.ValidUntil().Equal(end) {
		t.Fatal(sample, err)
	}
}

func TestReservationsUpdatePressureOnEveryRead(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	ctx := t.Context()
	check := func(want Observation) {
		t.Helper()
		got, err := owner.Sample(ctx, time.Second)
		if err != nil || got.Observation() != want {
			t.Fatalf("got %+v, %v, want %+v", got.Observation(), err, want)
		}
	}
	request := ReservationRequest{Work: Traffic{Tx: 200}, Termination: Traffic{Rx: 10}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)}
	reading.Interfaces[0].Tx += 40
	held, err := owner.Reserve(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	check(Observation{UsedBytes: 140, ReservedBytes: 210, RemainingBytes: 650})
	reading.Interfaces[0].Rx += 50
	add := AdditionalReservationRequest{Work: JointTraffic{Tx: 500, Total: 500}}
	extra, err := owner.ReserveAdditionalJoint(ctx, held, add)
	if err != nil {
		t.Fatal(err)
	}
	check(Observation{UsedBytes: 190, ReservedBytes: 710, RemainingBytes: 100, Protect: true})
	add.Work = JointTraffic{Tx: 1, Total: 1}
	if h, err := owner.ReserveAdditionalJoint(ctx, held, add); h != nil || !errors.Is(err, ErrCapacity) {
		t.Fatal(h, err)
	}
	reading.Interfaces[0].Tx++
	if h, err := owner.Reserve(ctx, request); h != nil || !errors.Is(err, ErrCapacity) {
		t.Fatal(h, err)
	}
	check(Observation{UsedBytes: 191, ReservedBytes: 710, RemainingBytes: 99, Protect: true})
	if err := extra.Release(ctx); err != nil {
		t.Fatal(err)
	}
	check(Observation{UsedBytes: 191, ReservedBytes: 210, RemainingBytes: 599})
	if err := held.Release(ctx); err != nil {
		t.Fatal(err)
	}
	check(Observation{UsedBytes: 191, RemainingBytes: 809})
}

func TestFreshJournalRevalidatesPolicyBeforeMeasurement(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	ctx := t.Context()
	request := ReservationRequest{Work: Traffic{Tx: 20}, Termination: Traffic{Rx: 10}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)}
	held, err := owner.Reserve(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	period, err := owner.readState(true)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the checksum, policy pin and reading consistent. Only policy
	// validation can reject the duplicate interface before measurement.
	state := period.hostingState
	state.Policy.Interfaces = append(state.Policy.Interfaces, state.Policy.Interfaces[0])
	state.Reading.Interfaces = append(state.Reading.Interfaces, state.Reading.Interfaces[0])
	raw, err := json.Marshal(state.Policy)
	if err != nil {
		t.Fatal(err)
	}
	pin := sha256.Sum256(raw)
	if err := os.WriteFile(filepath.Join(root, periodPolicyPinFile), []byte(hex.EncodeToString(pin[:])), 0600); err != nil {
		t.Fatal(err)
	}
	if err := owner.writeState(state); err != nil {
		t.Fatal(err)
	}
	owner.measure = func([]string) (counters.Reading, error) {
		t.Fatal("measured against invalid policy")
		return counters.Reading{}, nil
	}
	if s, err := owner.Sample(ctx, time.Second); err == nil || s != (Snapshot{}) {
		t.Fatal(s, err)
	}
	if h, err := owner.Reserve(ctx, request); err == nil || h != nil {
		t.Fatal(h, err)
	}
	add := AdditionalReservationRequest{Work: JointTraffic{Tx: 1, Total: 1}}
	if h, err := owner.ReserveAdditionalJoint(ctx, held, add); err == nil || h != nil {
		t.Fatal(h, err)
	}
	if err := held.Release(ctx); err == nil {
		t.Fatal("returned capacity against invalid policy")
	}
}

func TestOrdinaryBudgetRejectsManagedSchemaBeforeEffects(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	ctx := t.Context()
	req := ReservationRequest{Work: Traffic{Tx: 20}, Termination: Traffic{Rx: 10},
		WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)}
	held, err := owner.Reserve(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	period, err := owner.readState(true)
	if err != nil {
		t.Fatal(err)
	}
	// Isolate the discriminator. Keep the original policy pin, canonical
	// fields, checksum and fresh reading so no other check can hide a fallback.
	period.Schema = "ardents-hosting-managed-v1"
	if err := owner.writeState(period.hostingState); err != nil {
		t.Fatal(err)
	}
	before, original := periodFile(t, root)
	owner.measure = func([]string) (counters.Reading, error) {
		t.Fatal("ordinary reader measured a managed period")
		return counters.Reading{}, nil
	}
	if b, err := openHosting(root, owner.measure, owner.now); err == nil {
		_ = b.Close()
		t.Fatal("ordinary reopen accepted a managed period")
	}
	if result, err := SampleRoot(ctx, root, time.Second); err == nil || result.Sampled {
		t.Fatal("ordinary root yielded a managed observation", err)
	}
	if snapshot, err := owner.Sample(ctx, time.Second); err == nil || snapshot != (Snapshot{}) {
		t.Fatal("retained owner reused a fresh observation", err)
	}
	if grant, err := owner.Reserve(ctx, req); err == nil || grant != nil {
		t.Fatal("ordinary work charged against a managed period", err)
	}
	if err := held.ReleaseJoined(); err == nil {
		t.Fatal("ordinary handle returned managed coverage")
	}
	after, current := periodFile(t, root)
	if !os.SameFile(before, after) || string(original) != string(current) {
		t.Fatal("refusal rewrote the managed journal")
	}
}
