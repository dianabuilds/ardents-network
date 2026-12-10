//go:build linux

package endpoint

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
)

func TestInstalledPermissionRenewsOnlyWithFreshAuthority(t *testing.T) {
	for _, outcome := range []string{"fresh", "expired", "canceled", "preparing", "report-failed"} {
		t.Run(outcome, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { verifyPermissionRenewal(t, outcome) })
		})
	}
}

func verifyPermissionRenewal(t *testing.T, outcome string) {
	t.Helper()
	facts, originalStart := participantStockFactsAt(t, time.Now(), 2)
	boundary := originalStart.Add(time.Hour)
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	copy(facts.IssuanceAuthorityKey[:], public)
	local := time.FixedZone("fixture-local", 19800)
	observe := func() (admission.AuthorityFacts, time.Time, error) { return facts, time.Now().In(local), nil }
	root := t.TempDir()
	holder, err := stock.Open(root, admission.AllocationUser, observe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := holder.Close(); err != nil {
			t.Error(err)
		}
	}()
	journal := func() []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, "attempts"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := journal()
	parent := filepath.Join(t.TempDir(), "handover")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	plan := PermissionPlan{RequestPath: filepath.Join(parent, "request"), ResponsePath: filepath.Join(parent, "response"), Maxima: [3]uint32{4, 4, 0}}
	grant := participantPermission{plan: plan, holder: holder, name: "reader"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var previous []byte
	var pending, accepted, refused int
	wantFresh := outcome == "fresh" || outcome == "preparing" || outcome == "report-failed"
	report := func(_ context.Context, progress Progress) error {
		switch progress.Phase {
		case "permission-pending":
			pending++
			if pending == 2 && outcome == "canceled" {
				cancel()
				return nil
			}
			raw, err := os.ReadFile(plan.RequestPath)
			if err != nil {
				return err
			}
			request, err := admission.DecodePermissionRequest(raw)
			if err != nil {
				return err
			}
			if pending == 2 && !request.Permission.NotBefore.Equal(boundary) {
				return errors.New("fresh handover used the prior window")
			}
			if pending == 2 && outcome == "preparing" {
				if prep, err := holder.Prepare(ctx); err == nil {
					_ = prep.Close()
					return errors.New("preparation interrupted the retained handover")
				}
				retained, digest, err := holder.Request(plan.Maxima)
				if err != nil || digest != progress.Digest || !bytes.Equal(retained, raw) {
					t.Errorf("exact permission request retry: %v", err)
					return errors.New("retry did not retain the original permission request")
				}
			}
			response := previous
			if pending == 1 || wantFresh {
				grant := request.Permission
				copy(grant.Signature[:], ed25519.Sign(key, admission.PermissionTranscript(grant)))
				response, err = admission.EncodePermission(grant)
				if err != nil {
					return err
				}
				if pending == 1 {
					previous = response
				}
			}
			return os.WriteFile(plan.ResponsePath, response, 0600)
		case "permission-accepted":
			accepted++
			if accepted == 2 && outcome == "report-failed" {
				return errors.New("progress output failed after commit")
			}
		case "permission-renewal":
			refused++
		}
		return nil
	}
	if _, err := grant.exchange(ctx, observe, ctx.Err, report); err != nil {
		t.Fatal("initial original holder", err)
	}
	var originalPreparation *stock.Preparation
	if outcome == "preparing" {
		originalPreparation, err = holder.Prepare(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer originalPreparation.Close()
	}
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		grant.renew(ctx, observe, ctx.Err, report)
	}()
	time.Sleep(time.Until(boundary) + time.Second)
	synctest.Wait()
	if originalPreparation != nil {
		if pending != 1 || accepted != 1 || refused != 0 {
			t.Fatal("renewal did not wait for the original preparation to join")
		}
		if err := originalPreparation.Close(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
	}
	wantAccepted, wantRefused := 1, 0
	if wantFresh {
		wantAccepted++
	}
	if outcome == "expired" {
		wantRefused++
	}
	if pending != 2 || accepted != wantAccepted || refused != wantRefused {
		t.Fatalf("handover outcomes: pending=%d accepted=%d refused=%d", pending, accepted, refused)
	}
	if err := holder.CheckPermission(context.Background(), facts, time.Now()); (err == nil) != wantFresh {
		t.Fatalf("original Stock's fresh authority: %v", err)
	}
	cancel()
	<-joined
	if !bytes.Equal(before, journal()) {
		t.Fatal("handover changed the original presentation journal")
	}
}
