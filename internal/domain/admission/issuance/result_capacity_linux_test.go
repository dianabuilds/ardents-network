package issuance

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
)

func TestResultJournalCapacity(t *testing.T) {
	ctx := t.Context()
	store, v, root := resultOwners(t)
	raw, f, b, verify := resultFixture(t, v, 1, 1, 1)
	path := filepath.Join(t.TempDir(), "quota")
	if err := quota.Initialize(path, b); err != nil {
		t.Fatal(err)
	}
	ledger, err := quota.Open(path, b)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	observe := func() (time.Time, error) { return f.Now, nil }
	outcome, c := ledger.DebitObserved(ctx, raw, f, quota.Bootstrap, observe)
	if outcome != quota.Debited {
		t.Fatal(outcome)
	}
	if err := InitializeResults(ctx, root, store, b); err != nil {
		t.Fatal(err)
	}
	r, err := OpenResults(ctx, root, store, b)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s := r.state
	// Model prior occupancy with a sparse prefix. Only the appended pair is
	// valid here. TestConfirmedIssuanceRoundTrip reopens a complete journal.
	journal := filepath.Join(root, "results.journal")
	occupy := func(n int64) {
		t.Helper()
		if err := os.Truncate(journal, n); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(journal)
		if err != nil {
			t.Fatal(err)
		}
		s.files["results.journal"] = info
		s.size = info.Size()
	}
	const limit = 256 << 20
	// Independent on-disk grammar: kind, checked time, raw request and
	// padded ARDIOR01 response, each frame with u32 length and SHA-256.
	start := int64(limit - (1 + 8 + len(raw) + 16347 + 2*(4+32)))
	occupy(start + 1)
	now := f.Now.Add(time.Second)
	if reply, replay, err := r.Issue(ctx, c, now); !errors.Is(err, ErrCapacity) || reply != nil || replay {
		t.Fatal("one byte short", err, replay)
	}
	if err := r.Check(); err != nil || s.size != start+1 || s.floor != uint64(f.Now.Unix()) || s.tail != s.header || s.signatures != 0 || len(s.records) != 0 {
		t.Fatal("capacity refusal changed results", err)
	}
	if got, _ := ledger.DebitObserved(ctx, raw, f, quota.Bootstrap, observe); got != quota.AlreadyDebited {
		t.Fatal("lost debit", got)
	}
	occupy(start)
	response, replay, err := r.Issue(ctx, c, now)
	if err != nil || replay {
		t.Fatal("exact fit", err, replay)
	}
	verify(response)
	for range 2 {
		repeated, replay, err := r.Issue(ctx, c, now)
		if err != nil || !replay || !bytes.Equal(response, repeated) {
			t.Fatal("full journal replay", err, replay)
		}
		clear(repeated)
	}
	info, err := os.Stat(journal)
	if err != nil || info.Size() != limit || s.size != limit || s.signatures != 1 {
		t.Fatal("unexpected journal size or signature count", err, s.size, s.signatures)
	}

	// An independent quota history can confirm the same request under a
	// different kind. Even a full journal must reject it as a conflict.
	otherPath := filepath.Join(t.TempDir(), "other")
	if err := quota.Initialize(otherPath, b); err != nil {
		t.Fatal(err)
	}
	other, err := quota.Open(otherPath, b)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	got, changed := other.DebitObserved(ctx, raw, f, quota.Admitted, observe)
	if got != quota.Debited {
		t.Fatal(got)
	}
	if reply, replay, err := r.Issue(ctx, changed, now); !errors.Is(err, ErrConflict) || reply != nil || replay {
		t.Fatal("kind conflict", err, replay)
	}
	s.fault = func(phase string) error {
		if phase == "floor-rename" {
			return errors.New("injected replay floor failure")
		}
		return nil
	}
	for _, at := range []time.Time{now.Add(time.Second), now} {
		if reply, replay, err := r.Issue(ctx, c, at); !errors.Is(err, ErrUncertain) || reply != nil || replay {
			t.Fatal("uncertain replay", err, replay)
		}
	}
}
