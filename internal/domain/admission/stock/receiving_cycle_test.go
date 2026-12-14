//go:build linux || darwin

package stock

import (
	"bytes"
	"context"
	"errors"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func receiverFixture(h *spendHostFixture, p Presentation) receiving.Observation {
	return receiving.Observation{Profile: h.profile, Receiver: receiving.Receiver{NetworkID: p.NetworkID, StateGeneration: p.StateGeneration, StateDigest: p.StateDigest, ProfileDigest: p.ProfileDigest, NodeID: p.RecipientNodeID, DutyGeneration: p.RecipientDutyGeneration}, Now: h.now, NotAfter: h.profile.NotAfter}
}

func TestReceivingAllowanceCannotOutliveProfile(t *testing.T) {
	stock, h, p := issuedStockFixture(t)
	raw, err := stock.Take(context.Background(), p, 2)
	if err != nil {
		t.Fatal(err)
	}
	v := receiverFixture(h, p)
	v.Now = v.Profile.NotAfter.Add(-time.Minute)
	v.NotAfter = v.Profile.NotAfter.Add(time.Hour)
	owner, err := receiving.Open(t.TempDir(), v.Receiver, func() (receiving.Observation, error) { return v, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	grant, err := owner.Accept(context.Background(), admission.ForwardClass, raw, v.NotAfter, func() (func() error, error) { return func() error { return nil }, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer grant.Release()
	if grant.Allowance().Deadline() != v.Profile.NotAfter {
		t.Fatal("allowance outlived profile", grant.Allowance().Deadline())
	}
}

func TestReceivingShrinkingBoundRefusesBeforeAndAfterSpend(t *testing.T) {
	for _, afterSpend := range []bool{false, true} {
		t.Run(map[bool]string{false: "reservation", true: "spend"}[afterSpend], func(t *testing.T) {
			// Keep the initial bound beyond Now+1s even in the final second
			// of a token hour, so this observation always shortens it.
			stock, h, p := issuedStockFixtureHours(t, 2)
			raw, err := stock.Take(context.Background(), p, 2)
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			initial := receiverFixture(h, p)
			reserved, released := false, 0
			observe := func() (receiving.Observation, error) {
				v := initial
				shorten := reserved
				if afterSpend {
					info, err := os.Stat(filepath.Join(root, "closed-token-spends"))
					shorten = err == nil && info.Size() > 112
				}
				if shorten {
					v.NotAfter = v.Now.Add(time.Second)
				}
				return v, nil
			}
			owner, err := receiving.Open(root, initial.Receiver, observe)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close()
			reserve := func() (func() error, error) { reserved = true; return func() error { released++; return nil }, nil }
			if _, err := owner.Accept(context.Background(), admission.ForwardClass, raw, initial.Now.Add(time.Minute), reserve); err == nil {
				t.Fatal("shortened terminal bound accepted")
			}
			if released != 1 {
				t.Fatal("reservation not released", released)
			}
			info, err := os.Stat(filepath.Join(root, "closed-token-spends"))
			if err != nil || (info.Size() > 112) != afterSpend {
				t.Fatal("unexpected spend boundary", err)
			}
		})
	}
}
func TestReceivingAuthorityFailureAfterSpendRetainsBurnAndReleasesCapacity(t *testing.T) {
	stock, h, p := issuedStockFixture(t)
	raw, err := stock.Take(context.Background(), p, 2)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	initial := receiverFixture(h, p)
	invalidate := true
	observe := func() (receiving.Observation, error) {
		v := initial
		info, err := os.Stat(filepath.Join(root, "closed-token-spends"))
		if err == nil && info.Size() > 112 && invalidate {
			return v, errors.New("authority lost after durable spend")
		}
		return v, nil
	}
	owner, err := receiving.Open(root, initial.Receiver, observe)
	if err != nil {
		t.Fatal(err)
	}
	reserved, released := 0, 0
	reserve := func() (func() error, error) { reserved++; return func() error { released++; return nil }, nil }
	if _, err := owner.Accept(context.Background(), admission.ForwardClass, raw, h.now.Add(time.Minute), reserve); err == nil {
		t.Fatal("post-commit authority loss accepted")
	}
	if reserved != 1 || released != 1 {
		t.Fatal("reservation leaked", reserved, released)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	invalidate = false
	owner, err = receiving.Open(root, initial.Receiver, observe)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if _, err := owner.Accept(context.Background(), admission.ForwardClass, raw, h.now.Add(time.Minute), reserve); err == nil {
		t.Fatal("post-commit failure refunded token")
	}
	if reserved != 2 || released != 2 {
		t.Fatal("repeat refusal leaked reservation")
	}
}

func TestReceivingRefillPreservesDeadlineAndTransferredReservations(t *testing.T) {
	// Advance within the admitted hour. Crossing its end tests expiry instead
	// of reservation transfer and preservation of the original allowance.
	now := time.Date(2026, time.January, 2, 3, 30, 0, 0, time.UTC)
	stock, h, p := issuedStockFixtureAt(t, now, 1)
	a, err := stock.Begin(nextIntent(h))
	if err != nil {
		t.Fatal(err)
	}
	request, _, err := a.Request()
	if err != nil {
		t.Fatal(err)
	}
	result := issuer.IssueCurrent(context.Background(), h.plan, request, quota.Bootstrap, h.ProfileLocked)
	if result.Outcome != "issued-offline" {
		t.Fatal(result.Outcome)
	}
	if err := a.Complete(result.Response, nil); err != nil {
		t.Fatal(err)
	}
	first, err := stock.Take(context.Background(), p, 2)
	if err != nil {
		t.Fatal(err)
	}
	second, err := stock.Take(context.Background(), p, 2)
	if err != nil {
		t.Fatal(err)
	}
	observation := receiverFixture(h, p)
	owner, err := receiving.Open(t.TempDir(), observation.Receiver, func() (receiving.Observation, error) { return observation, nil })
	if err != nil {
		t.Fatal(err)
	}
	released := 0
	reserve := func() (func() error, error) { return func() error { released++; return nil }, nil }
	original, err := owner.Accept(context.Background(), admission.ForwardClass, first, h.now.Add(time.Minute), reserve)
	if err != nil {
		t.Fatal(err)
	}
	observation.Now = observation.Now.Add(time.Second)
	refill, err := owner.Refill(context.Background(), original, 1, second, reserve)
	if err != nil {
		t.Fatal(err)
	}
	if refill.Allowance().Deadline() != original.Allowance().Deadline() || refill.Allowance().Bytes() != admission.ForwardClass.ByteLimit()+1 {
		t.Fatal("refill changed deadline/allowance")
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	if released != 0 {
		t.Fatal("closing authority released admitted work")
	}
	if err := original.Release(); err != nil {
		t.Fatal(err)
	}
	if err := original.Release(); err != nil {
		t.Fatal(err)
	}
	if released != 1 {
		t.Fatal("copied grant release not idempotent")
	}
	if err := refill.Release(); err != nil {
		t.Fatal(err)
	}
	if released != 2 {
		t.Fatal("refill release lost")
	}
}

func TestPermissionHourRolloverPreservesOriginalGrant(t *testing.T) {
	ctx := t.Context()
	boundary := time.Date(2026, time.January, 2, 4, 0, 0, 0, time.UTC)
	holder, host, presentation := issuedStockFixtureAt(t, boundary.Add(-2*time.Second), 2)
	presentation.Deadline = boundary.Add(time.Minute)

	prepare := func(id byte) (Attempt, []byte) {
		t.Helper()
		intent := nextIntent(host)
		intent.Selection.ID = fixtureID(id)
		intent.Bootstrap = false
		trial, err := holder.Begin(intent)
		if err != nil {
			t.Fatal(err)
		}
		request, _, err := trial.Request()
		if err != nil {
			t.Fatal(err)
		}
		return trial, request
	}
	issue := func(request []byte) []byte {
		t.Helper()
		result := issuer.IssueCurrent(ctx, host.plan, request, quota.Admitted, host.ProfileLocked)
		response, err := result.BatchResponse(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	take := func(id byte) []byte {
		t.Helper()
		presentation.ChannelNonce = fixtureID(id)
		raw, err := holder.Take(ctx, presentation, uint8(admission.ForwardClass))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { clear(raw) })
		return raw
	}

	initialToken := take(20)
	expiring, raw := prepare(21)
	if err := expiring.Complete(issue(raw), nil); err != nil {
		t.Fatal(err)
	}
	unspent := take(22)
	oldAttempt, oldRequest := prepare(23)

	root := t.TempDir()
	observation := receiverFixture(host, presentation)
	if window, err := receiving.VerifyToken(observation.Profile, observation.Receiver, admission.ForwardClass, unspent, observation.Now); err != nil || !window.Equal(boundary.Add(-time.Hour)) {
		t.Fatal("unspent refill token was never valid before the boundary", window, err)
	}
	receiver, err := receiving.Open(root, observation.Receiver, func() (receiving.Observation, error) {
		return receiverFixture(host, presentation), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := receiver.Close(); err != nil {
			t.Error(err)
		}
	})
	reserved, reserveCalls := 0, 0
	reserve := func() (func() error, error) {
		reserved++
		reserveCalls++
		return func() error { reserved--; return nil }, nil
	}
	initial, err := receiver.Accept(ctx, admission.ForwardClass, initialToken, presentation.Deadline, reserve)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = initial.Release() })
	if allowance := initial.Allowance(); allowance.Deadline() != presentation.Deadline || allowance.Bytes() != admission.ForwardClass.ByteLimit() {
		t.Fatal("initial allowance differs from the paid grant", allowance)
	}

	journals := [...]string{
		filepath.Join(host.root, "attempts"),
		filepath.Join(host.plan.AdmissionRoot, "admission.journal"),
		filepath.Join(host.plan.ResultRoot, "results.journal"),
		filepath.Join(root, "closed-token-spends"),
	}
	read := func(path string) []byte {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	snapshots := make([][]byte, len(journals))
	for i, path := range journals {
		snapshots[i] = read(path)
	}

	host.now = boundary
	if reserved != 1 || !host.now.Before(initial.Allowance().Deadline()) {
		t.Fatal("token expiry retired the original paid reserve")
	}
	presentation.ChannelNonce = fixtureID(24)
	if _, err := holder.Take(ctx, presentation, uint8(admission.ForwardClass)); TransferFailureStage(err) != "permission" {
		t.Fatal("expired holder failed outside the pre-presentation Permission gate", err)
	}
	rejected, err := admission.DecodeClosedTokenBatchResult(issue(oldRequest))
	if err != nil || rejected.Status != admission.ClosedTokenUnavailable || len(rejected.Signatures) != 0 {
		t.Fatal("Issuer did not return a canonical refusal without signatures", rejected.Status, err)
	}
	if _, err := receiver.Refill(ctx, initial, 1<<20, unspent, reserve); err == nil || err.Error() != "admission token is unavailable" {
		t.Fatal("expired token failed outside current-hour verification", err)
	}
	for i, path := range journals {
		if !bytes.Equal(snapshots[i], read(path)) {
			t.Fatalf("refused rights changed %s", filepath.Base(path))
		}
	}
	if reserved != 1 || reserveCalls != 1 {
		t.Fatal("expired token attempted to reserve additional work")
	}

	if err := oldAttempt.Complete(nil, nil); err == nil {
		t.Fatal("previous hour's pending attempt completed")
	}
	permission := host.approvePermission(t, holder)
	if !permission.NotBefore.Equal(boundary) || !permission.NotAfter.Equal(boundary.Add(time.Hour)) {
		t.Fatal("fresh approval did not bind exactly the next UTC hour")
	}
	current, raw := prepare(25)
	if err := current.Complete(issue(raw), nil); err != nil {
		t.Fatal(err)
	}
	currentToken := take(26)
	if window, err := receiving.VerifyToken(observation.Profile, observation.Receiver, admission.ForwardClass, currentToken, host.now); err != nil || !window.Equal(boundary) {
		t.Fatal("refill token did not bind the new hour", window, err)
	}
	refilled, err := receiver.Refill(ctx, initial, 1<<20, currentToken, reserve)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = refilled.Release() })
	if refilled.Allowance().Deadline() != initial.Allowance().Deadline() || refilled.Allowance().Bytes() != initial.Allowance().Bytes()+(1<<20) || reserved != 2 || reserveCalls != 2 ||
		bytes.Equal(snapshots[1], read(journals[1])) || bytes.Equal(snapshots[3], read(journals[3])) {
		t.Fatal("current-hour refill changed the deadline or lacked its own reserve and durable debits")
	}
	if err := refilled.Release(); err != nil {
		t.Fatal(err)
	}
	if err := initial.Release(); err != nil {
		t.Fatal(err)
	}
	if reserved != 0 {
		t.Fatal("joined grants retained reservation", reserved)
	}
	t.Logf("Permission %s expired at %s; current-hour refill retained the original deadline %s and returned all reservations",
		boundary.Add(-time.Hour), boundary, presentation.Deadline)
}
