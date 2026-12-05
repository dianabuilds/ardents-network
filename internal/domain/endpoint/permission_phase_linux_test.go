package endpoint

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
)

func TestSelectedPermissionPhase(t *testing.T) {
	window := time.Now().UTC().Truncate(time.Hour)
	now := window.Add(59 * time.Minute)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(private)
	profile, _ := participantStockFactsAt(t, now, 2)
	copy(profile.IssuanceAuthorityKey[:], public)
	var observationErr error
	observe := func() (admission.AuthorityFacts, time.Time, error) { return profile, now, observationErr }
	accept := func(role admission.AllocationRole) *stock.Owner {
		t.Helper()
		holder, err := stock.Open(t.TempDir(), role, observe)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := holder.Close(); err != nil {
				t.Error(err)
			}
		})
		raw, digest, err := holder.Request([3]uint32{0, 1, 0})
		if err != nil {
			t.Fatal(err)
		}
		request, err := admission.DecodePermissionRequest(raw)
		if err != nil {
			t.Fatal(err)
		}
		permission := request.Permission
		copy(permission.Signature[:], ed25519.Sign(private, admission.PermissionTranscript(permission)))
		signed, err := admission.EncodePermission(permission)
		if err != nil {
			t.Fatal(err)
		}
		if err := holder.Import(digest, signed); err != nil {
			t.Fatal(err)
		}
		return holder
	}
	reader := accept(admission.AllocationUser)
	holders := map[string]*stock.Owner{"reader": reader}
	if err := checkSelectedPermissions(t.Context(), observe, holders, "reader"); err != nil {
		t.Fatalf("reader-only current: %v", err)
	}
	publisher := accept(admission.AllocationPublisher)
	holders["publisher"] = publisher
	if err := checkSelectedPermissions(t.Context(), observe, holders, ""); err != nil {
		t.Fatalf("both current: %v", err)
	}
	phase, phaseAt := profile, now
	profile.Digest[0]++
	if err := reader.CheckPermission(t.Context(), phase, phaseAt); err == nil {
		t.Fatal("Stock accepted a changed independently observed profile")
	}
	profile = phase
	observationErr = errors.New("authority unavailable")
	if err := reader.CheckPermission(t.Context(), phase, phaseAt); !errors.Is(err, observationErr) {
		t.Fatalf("Stock observation failure: %v", err)
	}
	observationErr = nil
	now = phaseAt.Add(-time.Second)
	if err := reader.CheckPermission(t.Context(), phase, now); err == nil {
		t.Fatal("Stock accepted a time below its observation floor")
	}
	now = phaseAt
	count := 0
	crossing := func() (admission.AuthorityFacts, time.Time, error) {
		count++
		if count == 2 {
			return profile, window.Add(time.Hour), nil
		}
		return observe()
	}
	if err := checkSelectedPermissions(t.Context(), crossing, holders, ""); err == nil {
		t.Fatal("hour change during check accepted while authority remains current")
	}
	count = 0
	changed := func() (admission.AuthorityFacts, time.Time, error) {
		count++
		if count == 2 {
			other := profile
			other.Digest[0]++
			return other, now, nil
		}
		return observe()
	}
	if err := checkSelectedPermissions(t.Context(), changed, holders, ""); err == nil {
		t.Fatal("authority changed during check")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := checkSelectedPermissions(ctx, observe, holders, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	// Both retained Accepted flags survive expiry, but cannot authorize a listener.
	now = window.Add(time.Hour)
	publisher = accept(admission.AllocationPublisher)
	holders["publisher"] = publisher
	if !reader.Status().Accepted || !publisher.Status().Accepted {
		t.Fatal("expected both retained permissions")
	}
	if err := checkSelectedPermissions(t.Context(), observe, holders, ""); err == nil {
		t.Fatal("accepted permissions from different hours opened admission")
	}
	// Refresh Reader for the new hour.
	reader = accept(admission.AllocationUser)
	holders["reader"] = reader
	if err := checkSelectedPermissions(t.Context(), observe, holders, ""); err != nil {
		t.Fatalf("both in next hour: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if err := checkSelectedPermissions(t.Context(), observe, holders, ""); err == nil {
		t.Fatal("closed holder accepted")
	}
}
