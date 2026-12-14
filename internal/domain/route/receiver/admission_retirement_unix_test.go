//go:build linux || darwin

package receiver

import (
	"bytes"
	"context"
	"errors"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/introduction"
	"sync/atomic"
	"testing"
	"time"
)

func TestSubmissionReservationCannotConsumeRegistrationPosition(t *testing.T) {
	// An incomplete Registry supplies no capacity or successful claim. If a
	// purpose-5 channel incorrectly asks it for a slot, this cannot pass.
	lifetime := &admissionRetirement{registry: &introduction.Registry{}}
	returned := 0
	release, err := (Channel{Hello: ardp.Hello{Purpose: ardp.PurposeSubmission}, capacity: lifetime}).HoldReservation(func() error { returned++; return nil })
	if err != nil || lifetime.registration != nil {
		t.Fatal("submission borrowed a registration position", err)
	}
	if err := release(); err != nil || returned != 0 {
		t.Fatal("submission reservation returned before physical join", err)
	}
	if err := lifetime.finish(); err != nil || returned != 1 {
		t.Fatal("joined original reservation unavailable", err)
	}
}

func TestAdmissionRollbackRetainsCapacityUntilPhysicalJoin(t *testing.T) {
	physical := newLifecycleConn(false)
	physical.readGate = make(chan struct{})
	s := framing.Prepare(context.Background(), physical, time.Now().Add(5*time.Second), 32<<20, nil, false, framing.NewBudget(64<<20), framing.Handlers{})
	s.Start()
	lifetime := &admissionRetirement{}
	releaseFailure := errors.New("retained capacity release failed")
	var releases atomic.Int32
	rollback, err := (Channel{capacity: lifetime}).HoldReservation(func() error {
		select {
		case <-s.Done():
		default:
			t.Error("capacity released before physical reader joined")
		}
		releases.Add(1)
		return releaseFailure
	})
	if err != nil {
		t.Fatal(err)
	}
	// Receiving Admission has refused after acquiring capacity; no successful
	// Grant is invented by this lifecycle oracle.
	if err := rollback(); err != nil {
		t.Fatal(err)
	}
	if releases.Load() != 0 {
		t.Fatal("rollback bypassed physical retirement")
	}
	result := make(chan error, 1)
	go func() { result <- errors.Join(s.Close(), lifetime.finish()) }()
	<-physical.closed
	if releases.Load() != 0 {
		t.Fatal("socket Close substituted for reader join")
	}
	close(physical.readGate)
	if err := lifecycleResult(t, result); !errors.Is(err, releaseFailure) {
		t.Fatal("joined release failure lost", err)
	}
	if err := rollback(); !errors.Is(err, releaseFailure) || releases.Load() != 1 {
		t.Fatal("repeated release changed result or retried mutation", err)
	}
}

func TestAdmissionRetirementReturnsAdditionsBeforeOriginal(t *testing.T) {
	lifetime := &admissionRetirement{}
	channel := Channel{capacity: lifetime}
	var order []int
	var releases []func() error
	for i := range 3 {
		release, err := channel.HoldReservation(func() error {
			order = append(order, i)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	for _, release := range releases {
		if err := release(); err != nil {
			t.Fatal(err)
		}
	}
	if len(order) != 0 {
		t.Fatal("capacity returned before join", order)
	}
	if err := lifetime.finish(); err != nil {
		t.Fatal(err)
	}
	if len(order) != 3 || order[0] != 2 || order[1] != 1 || order[2] != 0 {
		t.Fatal("original termination returned before additions", order)
	}
	if err := lifetime.finish(); err != nil || len(order) != 3 {
		t.Fatal("repeat join returned capacity twice", order, err)
	}
}

func TestUnmeteredRefillRequiresLiveChannelWithoutAccumulatingReleases(t *testing.T) {
	c := Channel{Hello: ardp.Hello{Purpose: ardp.PurposeForwarding}, capacity: &admissionRetirement{}}
	if err := c.CheckRefillCapacity(); err == nil {
		t.Fatal("refill before admission")
	}
	release, err := c.HoldReservation(func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := c.CheckRefillCapacity(); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.capacity.returns) != 1 {
		t.Fatal("unmetered refill retained a release")
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if err := c.capacity.finish(); err != nil {
		t.Fatal(err)
	}
	if err := c.CheckRefillCapacity(); err == nil {
		t.Fatal("refill after physical join")
	}
}

func TestPaymentWaitsForLastPhysicalWriter(t *testing.T) {
	physical := newLifecycleConn(true)
	physical.writeIgnoresClose = true
	request, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindAdmit, Body: append([]byte{2}, make([]byte, 354)...)})
	if err != nil {
		t.Fatal(err)
	}
	physical.input = bytes.NewReader(request)
	o := &admissionRetirement{}
	c := Channel{Hello: ardp.Hello{Purpose: ardp.PurposeForwarding}, capacity: o}
	var returns atomic.Int32
	failed := errors.New("reservation return failed")
	undo, err := c.HoldForwardReservation(func() error { return nil }, func() error { returns.Add(1); return failed })
	if err != nil {
		t.Fatal(err)
	}
	var s *framing.Session
	s = framing.Prepare(t.Context(), physical, time.Now().Add(10*time.Second), 32<<20, nil, false, framing.NewBudget(64<<20), framing.Handlers{
		ParentControl: func(ctx context.Context, _ ardp.Frame, witness, _ uint64) error {
			if err := c.HoldRefillReservation(func() error { returns.Add(1); return nil }, true); err != nil {
				return err
			}
			return s.AcceptParent(ctx, witness, 32<<20)
		},
	})
	s.Start()
	select {
	case <-physical.writes:
	case <-time.After(5 * time.Second):
		close(physical.writeGate)
		_ = s.Close()
		t.Fatal("receipt writer missing")
	}
	done := make(chan error, 1)
	go func() { done <- errors.Join(s.Close(), undo(), o.finish()) }()
	<-physical.closed
	if err := c.CheckRefillCapacity(); err == nil || returns.Load() != 0 {
		t.Error("third generation admitted or release before physical join")
	}
	close(physical.writeGate)
	if err := lifecycleResult(t, done); !errors.Is(err, failed) || returns.Load() != 2 {
		t.Fatal("missing joined returns", err, returns.Load())
	}
	if err := o.finish(); !errors.Is(err, failed) || returns.Load() != 2 {
		t.Fatal("repeat close changed release", err)
	}
}

func TestPaidCoverageAlternatesWithoutGrowing(t *testing.T) {
	for _, purpose := range []ardp.Purpose{ardp.PurposeForwarding, ardp.PurposeDataJoin} {
		o := &admissionRetirement{joinQueues: framing.NewBudget(64 << 20)}
		c := Channel{Hello: ardp.Hello{Purpose: purpose}, capacity: o}
		work, bytes := 0, 0
		acquire := func(count *int) func() error { *count++; return func() error { *count--; return nil } }
		undo, err := c.HoldForwardReservation(func() error { return nil }, acquire(&work))
		if err != nil {
			t.Fatal(err)
		}
		for i := range 300 {
			if err := o.joinPrevious(); err != nil {
				t.Fatal(err)
			}
			if work != 1 || bytes > 1 || len(o.returns) != 1 {
				t.Fatal("retained predecessor", i, work, bytes, len(o.returns))
			}
			if err := c.CheckRefillCapacity(); err != nil {
				t.Fatal(err)
			}
			if i%3 == 2 {
				if err := c.HoldRefillReservation(acquire(&work), true); err != nil {
					t.Fatal(err)
				}
				if work != 2 || bytes != 1 {
					t.Fatal("termination or byte dependency lost")
				}
			} else if err := c.HoldRefillReservation(acquire(&bytes), false); err != nil {
				t.Fatal(err)
			}
			if work > 2 || bytes > 2 {
				t.Fatal("extra generation")
			}
			if i%3 != 0 && c.CheckRefillCapacity() == nil {
				t.Fatal("another generation before join")
			}
		}
		if err := errors.Join(undo(), o.finish(), o.finish()); err != nil || work != 0 || bytes != 0 {
			t.Fatal("unjoined coverage", work, bytes, err)
		}
	}
}

func TestFailedPreviousReturnBlocksNextPayment(t *testing.T) {
	o := &admissionRetirement{}
	c := Channel{Hello: ardp.Hello{Purpose: ardp.PurposeForwarding}, capacity: o}
	failed := errors.New("previous work return failed")
	var old, current, detached int
	undo, err := c.HoldForwardReservation(func() error { detached++; return nil }, func() error { old++; return failed })
	if err != nil {
		t.Fatal(err)
	}
	if err := c.HoldRefillReservation(func() error { current++; return nil }, true); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := o.joinPrevious(); !errors.Is(err, failed) || old != 1 || current != 0 || detached != 0 || c.CheckRefillCapacity() == nil {
			t.Fatal("failed return lost or retried", err, old, current, detached)
		}
	}
	if err := errors.Join(undo(), o.finish()); !errors.Is(err, failed) || old != 1 || current != 1 || detached != 1 {
		t.Fatal("incorrect final return", err)
	}
}
