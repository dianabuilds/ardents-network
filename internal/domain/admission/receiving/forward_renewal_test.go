package receiving

import (
	"errors"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

// Genuine class-2 tokens and receiver-local journal, controlled Network time.
// The reservation callback here measures transfer and rollback ordering only.
func TestForwardRenewalPreservesBytesAcrossOriginalDeadline(t *testing.T) {
	window := time.Unix(1_800_000_000, 0).UTC().Truncate(time.Hour)
	view, tokens := receivingTokensForProfile(t, window, true)
	owner, err := Open(t.TempDir(), view.Receiver, func() (Observation, error) { return view, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	var holds, returns int
	reserve := func() (func() error, error) {
		holds++
		return func() error { returns++; return nil }, nil
	}
	originalEnd := view.Now.Add(admission.ForwardClass.Lifetime())
	first, err := owner.Accept(t.Context(), admission.ForwardClass, tokens[0], originalEnd, reserve)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release()
	view.Now = originalEnd.Add(-120 * time.Second)
	request := ForwardRenewal{Until: view.Now.Add(admission.ForwardClass.Lifetime())}
	refused := errors.New("no successor capacity")
	if _, err := owner.Renew(t.Context(), first, 12345, tokens[1], request, func() (func() error, error) { return nil, refused }); !errors.Is(err, refused) {
		t.Fatal("capacity refusal lost", err)
	}
	next, err := owner.Renew(t.Context(), first, 12345, tokens[1], request, reserve)
	if err != nil {
		t.Fatal("refusal consumed the successor", err)
	}
	defer next.Release()
	if holds != 2 || returns != 0 || next.Allowance().Bytes() != 12345 || next.Allowance().Deadline() != request.Until {
		t.Fatalf("successor=%+v holds=%d returns=%d", next.Allowance(), holds, returns)
	}
	view.Now = originalEnd.Add(time.Second)
	if _, err := owner.Renew(t.Context(), first, 12345, tokens[2], request, reserve); err == nil || holds != 2 {
		t.Fatal("predecessor acquired a second successor")
	}
	last, err := owner.Refill(t.Context(), next, 10000, tokens[2], reserve)
	if err != nil {
		t.Fatal("live successor failed beyond original boundary", err)
	}
	defer last.Release()
	if last.Allowance().Deadline() != request.Until || last.Allowance().Bytes() != admission.ForwardClass.ByteLimit() {
		t.Fatal("wrong byte refill effect")
	}
	if err := errors.Join(last.Release(), next.Release(), first.Release()); err != nil || holds != 3 || returns != holds {
		t.Fatal("reservations not returned exactly once", holds, returns, err)
	}
}

func TestForwardRenewalRacesOriginalExpiry(t *testing.T) {
	window := time.Unix(1_800_000_000, 0).UTC().Truncate(time.Hour)
	fixture, tokens := receivingTokensForProfile(t, window, true)
	for _, boundary := range []string{"before spend", "after spend"} {
		t.Run(boundary, func(t *testing.T) {
			view := fixture
			rechecks := 0
			oldEnd := view.Now.Add(time.Minute)
			owner, err := Open(t.TempDir(), view.Receiver, func() (Observation, error) {
				if rechecks > 0 {
					rechecks--
					if rechecks == 0 {
						view.Now = oldEnd
					}
				}
				return view, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close()
			reserve := func() (func() error, error) { return func() error { return nil }, nil }
			first, err := owner.Accept(t.Context(), admission.ForwardClass, tokens[0], oldEnd, reserve)
			if err != nil {
				t.Fatal(err)
			}
			defer first.Release()
			returns := 0
			_, err = owner.Renew(t.Context(), first, 900, tokens[1], ForwardRenewal{Until: oldEnd.Add(time.Minute)}, func() (func() error, error) {
				rechecks = 1
				if boundary == "after spend" {
					rechecks = 2
				}
				return func() error { returns++; return nil }, nil
			})
			if err == nil || returns != 1 || first.Allowance().Deadline() != oldEnd {
				t.Fatal("renewed past live authority", err, returns)
			}
			other, err := owner.Accept(t.Context(), admission.ForwardClass, tokens[1], oldEnd.Add(time.Minute), reserve)
			defer other.Release()
			if (err == nil) != (boundary == "before spend") {
				t.Fatal("unexpected durable spend state", err)
			}
		})
	}
}
