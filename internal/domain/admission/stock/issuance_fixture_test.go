//go:build linux || darwin

package stock

import "github.com/dianabuilds/ardents-network/internal/domain/admission/quota"

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"

	admissionissuer "github.com/dianabuilds/ardents-network/internal/domain/admission/issuer"
	admissiontoken "github.com/dianabuilds/ardents-network/internal/domain/admission/token"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuance"
	"path/filepath"

	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/attempts"
)

type spendHostFixture struct {
	stockHostFixture
	root                string
	plan                admissionissuer.Plan
	journal             *attempts.Journal
	permissionAuthority ed25519.PrivateKey
}

func (host *spendHostFixture) Journal() (*attempts.Journal, error) {
	if host.journal == nil {
		journal, err := attempts.Open(host.root, host.profile.NetworkID, func() time.Time { return host.now })
		if err != nil {
			return nil, err
		}
		host.journal = journal
	}
	return host.journal, nil
}

// Real request signing, blind preparation, issuer debit, finalization and journal
// are used. accepted State and the offline signing authority are explicit local
// fixtures; Endpoint tests separately exercise Custody and network transport.
func issuedStockFixture(t *testing.T) (*Owner, *spendHostFixture, Presentation) {
	return issuedStockFixtureHours(t, 1)
}

func issuedStockFixtureHours(t *testing.T, hours int) (*Owner, *spendHostFixture, Presentation) {
	t.Helper()
	return issuedStockFixtureAt(t, time.Date(2026, time.January, 2, 3, 30, 0, 0, time.UTC), hours)
}

func issuedStockFixtureAt(t *testing.T, now time.Time, hours int) (*Owner, *spendHostFixture, Presentation) {
	t.Helper()
	owner, host := preparedStockFixtureAt(t, now, hours)
	plan, profile := host.plan, host.profile
	window := now.Truncate(time.Hour)
	challenge := admissiontoken.ClosedTokenContext{NetworkID: profile.NetworkID, ProfileDigest: profile.Digest, IssuerNodeID: profile.IssuerNodeID,
		ReceiverNodeID: fixtureID(6), ReceiverDutyGeneration: 8, Class: 2, WindowStart: window}
	selection := ExchangeBinding{ID: fixtureID(11), ProfileDigest: profile.Digest}
	operation, err := owner.Begin(IssuanceIntent{Challenges: []admissiontoken.ClosedTokenContext{challenge}, Selection: selection, Bootstrap: true, Deadline: profile.NotAfter})
	if err != nil {
		t.Fatal(err)
	}
	requestBytes, _, err := operation.Request()
	if err != nil {
		t.Fatal(err)
	}
	result := admissionissuer.IssueCurrent(context.Background(), plan, requestBytes, quota.Bootstrap, host.ProfileLocked)
	if result.Outcome != "issued-offline" {
		t.Fatalf("issue: phase=%s outcome=%s cleanup=%v", result.Phase, result.Outcome, result.Cleanup)
	}
	repeated := admissionissuer.IssueCurrent(context.Background(), plan, requestBytes, quota.Bootstrap, host.ProfileLocked)
	if repeated.Outcome != "already-issued" || string(result.Response) != string(repeated.Response) {
		t.Fatal("reopened exact retry changed result")
	}
	if err := operation.Complete(result.Response, nil); err != nil {
		t.Fatal(err)
	}
	return owner, host, Presentation{NetworkID: profile.NetworkID, StateGeneration: profile.StateGeneration, StateDigest: profile.StateDigest,
		ProfileDigest: profile.Digest, RecipientNodeID: challenge.ReceiverNodeID, RecipientDutyGeneration: challenge.ReceiverDutyGeneration,
		ChannelNonce: fixtureID(10), Deadline: profile.NotAfter}
}

func TestRequestIntoRetainsExactRetryThroughBoundCompletion(t *testing.T) {
	owner, host, _ := issuedStockFixture(t)
	intent := nextIntent(host)
	intent.Bootstrap = false
	first, err := owner.Begin(intent)
	if err != nil {
		t.Fatal(err)
	}
	raw, end, err := first.Request()
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Clone(raw)
	clear(raw)
	dst := bytes.Repeat([]byte{1}, len(want)+1)
	for _, short := range [][]byte{nil, dst[:len(want)-1]} {
		if n, _, err := first.RequestInto(short); err == nil || n != 0 || !bytes.Equal(dst, bytes.Repeat([]byte{1}, len(dst))) {
			t.Fatal("insufficient space allowed a partial copy")
		}
	}
	n, deadline, err := first.RequestInto(dst)
	if err != nil || deadline != end || !bytes.Equal(dst[:n], want) || dst[n] != 1 {
		t.Fatal("caller copy or deadline differs", err)
	}
	clear(dst)
	cause := errors.New("exchange interrupted")
	if err := first.Complete(nil, cause); !errors.Is(err, cause) {
		t.Fatal("lost original interruption", err)
	}
	retry, err := owner.Begin(intent)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := first.RequestInto(dst); err == nil {
		t.Fatal("completed attempt retained access")
	}
	n, deadline, err = retry.RequestInto(dst)
	if err != nil || deadline != end || !bytes.Equal(dst[:n], want) {
		t.Fatal("caller changed retained retry", err)
	}
	result := admissionissuer.IssueCurrent(t.Context(), host.plan, dst[:n], quota.Admitted, host.ProfileLocked)
	if result.Outcome != "issued-offline" {
		t.Fatal("ordinary issuance failed", result.Outcome)
	}
	checked := false
	err = retry.CompleteBound(result.Response, nil, func() error { checked = true; return nil })
	clear(result.Response)
	if status := owner.Status(); err != nil || !checked || status.Pending || status.Busy {
		t.Fatal("Stock did not complete original issuance", err)
	}
	if _, _, err := retry.RequestInto(dst); err == nil {
		t.Fatal("completed retry retained access")
	}
}

func preparedStockFixtureAt(t *testing.T, now time.Time, hours int) (*Owner, *spendHostFixture) {
	t.Helper()
	window := now.Truncate(time.Hour)
	public, identity, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(identity)
	_, authority, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(authority) })
	profile := admission.AuthorityFacts{NetworkID: fixtureID(1), StateGeneration: fixtureID(2), StateDigest: fixtureID(3),
		Digest: fixtureID(4), IssuerNodeID: fixtureID(5), IssuerDutyGeneration: 7, NotBefore: window, NotAfter: window.Add(time.Duration(hours) * time.Hour)}
	copy(profile.IssuanceAuthorityKey[:], authority.Public().(ed25519.PublicKey))
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	plan := admissionissuer.Plan{
		AdmissionRoot: filepath.Join(root, "quota"), KeyRoot: filepath.Join(root, "keys"), ResultRoot: filepath.Join(root, "results"),
		KeyBinding: issuance.Binding{Network: profile.NetworkID, Issuer: profile.IssuerNodeID, Signer: [32]byte(public), Start: window, End: profile.NotAfter},
	}
	if err := issuance.Initialize(context.Background(), plan.KeyRoot, plan.KeyBinding); err != nil {
		t.Fatal("initialize keys:", err)
	}
	keys, err := issuance.Open(context.Background(), plan.KeyRoot, plan.KeyBinding)
	if err != nil {
		t.Fatal("open keys:", err)
	}
	inventory, err := keys.Inventory()
	if err != nil {
		t.Fatal(err)
	}
	if err := keys.Close(); err != nil {
		t.Fatal(err)
	}
	plan.AdmissionBinding = quota.LedgerBinding{Network: profile.NetworkID, Issuer: profile.IssuerNodeID, Authority: profile.IssuanceAuthorityKey, Profile: profile.Digest, Duty: profile.IssuerDutyGeneration, Start: window, End: profile.NotAfter, Keys: inventory.Keys}
	if err := quota.Initialize(plan.AdmissionRoot, plan.AdmissionBinding); err != nil {
		t.Fatal("initialize quota:", err)
	}
	if r := admissionissuer.Initialize(context.Background(), plan); r.Outcome != "initialized-results" {
		t.Fatalf("initialize: %+v", r)
	}
	profile.TokenKeyCount = uint8(len(inventory.Keys))
	for index, key := range inventory.Keys {
		profile.TokenKeys[index].WindowStart = time.Unix(int64(key.Window), 0).UTC()
		profile.TokenKeys[index].Class = key.Class
		copy(profile.TokenKeys[index].SPKI[:], key.SPKI)
	}
	host := &spendHostFixture{
		stockHostFixture: stockHostFixture{profile: profile, now: now},
		root:             t.TempDir(), plan: plan, permissionAuthority: authority,
	}
	journal, err := host.Journal()
	if err != nil {
		t.Fatal(err)
	}
	owner, err := New(admission.AllocationUser, host.ProfileLocked, journal)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		owner.Close()
		if host.journal != nil {
			if err := host.journal.Close(); err != nil {
				t.Error(err)
			}
		}
	})
	host.approvePermission(t, owner)
	return owner, host
}

func TestIssuerCurrentV2RecoversBeforeSigningExactBatch(t *testing.T) {
	now := time.Date(2026, time.January, 2, 3, 30, 0, 0, time.UTC)
	holder, host := preparedStockFixtureAt(t, now, 1)
	p := host.plan
	intent := nextIntent(host)
	intent.Bootstrap = false
	attempt, err := holder.Begin(intent)
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := attempt.Request()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	ctx := t.Context()
	resultsPin := filepath.Join(p.ResultRoot, "results.pin")
	originalPin, err := os.ReadFile(resultsPin)
	if err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(p.AdmissionRoot, "admission.journal")
	original, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}

	cause := errors.New("test current Network observation lost after debit")
	unavailable := func() (admission.AuthorityFacts, time.Time, error) {
		data, err := os.Stat(journal)
		if err != nil {
			return admission.AuthorityFacts{}, time.Time{}, err
		}
		if data.Size() > int64(len(original)) {
			return admission.AuthorityFacts{}, time.Time{}, cause
		}
		return host.ProfileLocked()
	}
	issuer, started := admissionissuer.OpenCurrent(ctx, p, unavailable)
	if started.Outcome != "opened" {
		t.Fatal(started)
	}
	t.Cleanup(func() { issuer.Close(context.Background()) })
	if issued := issuer.IssueCurrent(ctx, raw, quota.Admitted); issued.Response != nil || issued.Outcome != "authority-unavailable" || !errors.Is(issuer.Err(), cause) {
		t.Fatalf("issuer lost the post-commit authority failure: %+v, %v", issued, issuer.Err())
	}
	issuer.Close(context.Background())
	held, err := os.ReadFile(journal)
	if err != nil || len(held) <= len(original) {
		t.Fatal("issuer lost the committed debit", err)
	}

	host.now = now.Add(9*time.Second + time.Nanosecond)
	reopened, started := admissionissuer.OpenCurrent(ctx, p, host.ProfileLocked)
	if started.Outcome != "opened" {
		t.Fatal(started)
	}
	t.Cleanup(func() { reopened.Close(context.Background()) })
	sealed, err := os.ReadFile(journal)
	if err != nil || len(sealed) <= len(held) || !bytes.HasPrefix(sealed, held) {
		t.Fatal("issuer startup did not seal the retained debit", err)
	}
	issued := reopened.IssueCurrent(ctx, raw, quota.Admitted)
	if issued.Outcome != "issued-offline" || issued.Response == nil {
		t.Fatal(issued)
	}
	retry := reopened.IssueCurrent(ctx, raw, quota.Admitted)
	if retry.Outcome != "already-issued" || !bytes.Equal(retry.Response, issued.Response) {
		t.Fatal("issuer exact retry changed the retained result")
	}
	if err := attempt.Complete(issued.Response, nil); err != nil {
		t.Fatal("the holder could not finalize its original blind request", err)
	}
	if data, err := os.ReadFile(journal); err != nil || !bytes.Equal(data, sealed) {
		t.Fatal("exact retry added another debit or seal", err)
	}
	if data, err := os.ReadFile(resultsPin); err != nil || !bytes.Equal(data, originalPin) {
		t.Fatal("quota transition changed result binding", err)
	}
}

func TestIssuerCurrentV2RequestRefusalAfterCommitKeepsIssuerLive(t *testing.T) {
	for _, tc := range []struct {
		name string
		want string
	}{
		{"canceled", string(admission.Canceled)},
		{"permission expired", string(admission.Validity)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, time.January, 2, 3, 59, 58, 0, time.UTC)
			holder, host := preparedStockFixtureAt(t, now, 2)
			p := host.plan

			begin := func() (Attempt, []byte) {
				t.Helper()
				intent := nextIntent(host)
				intent.Bootstrap = false
				attempt, err := holder.Begin(intent)
				if err != nil {
					t.Fatal(err)
				}
				raw, _, err := attempt.Request()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { clear(raw) })
				return attempt, raw
			}
			read := func(root, name string) []byte {
				t.Helper()
				raw, err := os.ReadFile(filepath.Join(root, name))
				if err != nil {
					t.Fatal(err)
				}
				return raw
			}
			attempt, raw := begin()
			ctx := t.Context()
			request, cancel := context.WithCancel(ctx)
			defer cancel()
			original := read(p.AdmissionRoot, "admission.journal")
			results := read(p.ResultRoot, "results.journal")
			var committed []byte
			observe := func() (admission.AuthorityFacts, time.Time, error) {
				if committed == nil {
					data, err := os.ReadFile(filepath.Join(p.AdmissionRoot, "admission.journal"))
					if err != nil {
						return admission.AuthorityFacts{}, time.Time{}, err
					}
					if len(data) > len(original) {
						committed = data
						if tc.name == "canceled" {
							cancel()
						} else {
							host.now = now.Truncate(time.Hour).Add(time.Hour)
						}
					}
				}
				return host.ProfileLocked()
			}
			issuing, opened := admissionissuer.OpenCurrent(ctx, p, observe)
			if opened.Outcome != "opened" {
				t.Fatal(opened)
			}
			defer issuing.Close(context.Background())
			got := issuing.IssueCurrent(request, raw, quota.Admitted)
			if committed == nil || got.Response != nil || got.Outcome != tc.want {
				t.Fatalf("refusal after commit: committed=%v outcome=%s/%s want=%s, owner=%v",
					committed != nil, got.Phase, got.Outcome, tc.want, issuing.Err())
			}
			sealed := read(p.AdmissionRoot, "admission.journal")
			if len(sealed) <= len(committed) || !bytes.HasPrefix(sealed, committed) ||
				!bytes.Equal(read(p.ResultRoot, "results.journal"), results) {
				t.Fatal("debit was not sealed or the refused request reached signing")
			}
			if err := issuing.Check(); err != nil {
				t.Fatalf("request refusal retired the original Issuer: %v", err)
			}

			if tc.name == "canceled" {
				recovered := issuing.IssueCurrent(ctx, raw, quota.Admitted)
				repeated := issuing.IssueCurrent(ctx, raw, quota.Admitted)
				if recovered.Outcome != "issued-offline" || repeated.Outcome != "already-issued" ||
					!bytes.Equal(repeated.Response, recovered.Response) {
					t.Fatalf("exact retry outcomes changed: %s, %s", recovered.Outcome, repeated.Outcome)
				}
				if err := attempt.Complete(recovered.Response, nil); err != nil {
					t.Fatal(err)
				}
			} else {
				repeated := issuing.IssueCurrent(ctx, raw, quota.Admitted)
				if repeated.Outcome != "authority-unavailable" || repeated.Response != nil ||
					!bytes.Equal(read(p.ResultRoot, "results.journal"), results) {
					t.Fatal("a repeated expired Permission reached signing")
				}
				attempt.Discard()
				host.approvePermission(t, holder)
			}
			if !bytes.Equal(read(p.AdmissionRoot, "admission.journal"), sealed) {
				t.Fatal("retry changed the retained debit or seal")
			}

			later, next := begin()
			if bytes.Equal(raw, next) {
				t.Fatal("success control must be a distinct request")
			}
			ok := issuing.IssueCurrent(ctx, next, quota.Admitted)
			if ok.Outcome != "issued-offline" || issuing.Err() != nil {
				t.Fatalf("the same Issuer could not serve a later valid request: %s, %v", ok.Outcome, issuing.Err())
			}
			if err := later.Complete(ok.Response, nil); err != nil {
				t.Fatal(err)
			}
			final := read(p.AdmissionRoot, "admission.journal")
			if !bytes.HasPrefix(final, sealed) || len(final)-len(sealed) != len(sealed)-len(original) {
				t.Fatal("new live request did not append exactly one debit and seal")
			}
		})
	}
}

func (host *spendHostFixture) approvePermission(t *testing.T, owner *Owner) admission.Permission {
	t.Helper()
	raw, digest, err := owner.Request([3]uint32{0, 4, 0})
	if err != nil {
		t.Fatal(err)
	}
	request, err := admission.DecodePermissionRequest(raw)
	if err != nil {
		t.Fatal(err)
	}
	permission := request.Permission
	copy(permission.Signature[:], ed25519.Sign(host.permissionAuthority, admission.PermissionTranscript(permission)))
	signed, err := admission.EncodePermission(permission)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Import(digest, signed); err != nil {
		t.Fatal(err)
	}
	return permission
}
