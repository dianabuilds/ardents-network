package receive_test

import (
	"bytes"
	"crypto/tls"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	node "github.com/dianabuilds/ardents-network/internal/domain/node/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
)

func TestNodeIssuerExhaustedResultBothCarriers(t *testing.T) {
	for _, carrier := range receivingFixtureCarriers {
		t.Run(string(carrier), func(t *testing.T) {
			var holder *stock.Owner
			var original *node.Issuer
			budgetRoot := processfixture.ProcessBudget(t)
			start := func(f *issuerReceivingNetwork, authority role.Authority, cert tls.Certificate) {
				holder = routePermissionStock(t, f, admission.AllocationUser, [3]uint32{4, 0, 0})
				// Seed one real debit against the Issuer's two bootstrap slots.
				// Stock prepares this batch offline, so it can still originate
				// both live requests without its local bootstrap limit intervening.
				challenges, err := fundingChallenges(t, f, uint8(admission.ControlClass), [][32]byte{f.profile.IssuerNodeID})
				if err != nil {
					t.Fatal(err)
				}
				attempt, err := holder.Begin(stock.IssuanceIntent{Challenges: challenges, Deadline: f.profile.NotAfter,
					Selection: stock.ExchangeBinding{ID: [32]byte{1}, ProfileDigest: f.profile.Digest}})
				if err != nil {
					t.Fatal(err)
				}
				raw, _, err := attempt.Request()
				if err != nil {
					t.Fatal(err)
				}
				seed := issuer.IssueCurrent(t.Context(), f.Plan, raw, quota.Bootstrap, f.ObserveIssuer)
				clear(raw)
				if err := attempt.Complete(seed.Response, nil); err != nil {
					t.Fatal("seed Issuer quota", seed.Outcome, err)
				}
				clear(seed.Response)
				certificate, key := processfixture.WriteNativeCredential(t, cert)
				original, err = node.ListenIssuer(t.Context(), node.IssuerConfig{Authority: authority, Issuance: f.Plan,
					ParticipationRoot: filepath.Join(t.TempDir(), "participation"), SpendRoot: t.TempDir(), HostingRoot: budgetRoot,
					Certificate: certificate, PrivateKey: key, Work: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10},
					BootstrapWork: hosting.Traffic{Tx: 128 << 10, Rx: 128 << 10}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = original.Close() })
			}
			f := openRouteIssuerFixture(t, carrier, nil, nil, nil, nil, start, false).network
			selected, err := selection.Open(t.Context(), selection.Config{EntryRoot: filepath.Join(t.TempDir(), "entry"),
				InteriorRoot: filepath.Join(t.TempDir(), "interior"), Domain: 1, Current: f.current})
			if err != nil {
				t.Fatal(err)
			}
			defer selected.Close()
			leg, err := selected.SelectContext(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			plan := funding.Plan{Deadline: time.Now().Add(9 * time.Second).UTC().Truncate(time.Second), HostingRoot: processfixture.ProcessBudget(t),
				Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
			budget, err := plan.OpenBudget()
			if err != nil {
				t.Fatal(err)
			}
			defer budget.Close()
			held, err := plan.ReserveTraffic(t.Context(), budget, plan.Deadline)
			if err != nil {
				t.Fatal(err)
			}
			defer held.ReleaseJoined()
			route, err := prefix.OpenBootstrap(t.Context(), prefix.BootstrapConfig{Leg: leg, Current: f.current, Deadline: plan.Deadline, Release: held.ReleaseJoined})
			if err != nil {
				t.Fatal(err)
			}
			defer route.Close()
			readQuota := func() []byte {
				raw, err := os.ReadFile(filepath.Join(f.Plan.AdmissionRoot, "admission.journal"))
				if err != nil {
					t.Fatal(err)
				}
				return raw
			}
			issue := func(h *stock.Owner, want admission.ClosedTokenBatchStatus) {
				t.Helper()
				begin := funding.IssuerPreparation(t.Context(), fundingAuthority(f.authority), h, leg, uint8(admission.ControlClass), nil, nil, nil)
				var status admission.ClosedTokenBatchStatus
				var size int
				var transportErr error
				err := route.Issue(t.Context(), plan.Deadline, func(b prefix.IssuerBinding) (prefix.IssuerBatch, error) {
					batch, err := begin(b)
					complete := batch.Complete
					batch.Complete = func(raw []byte, exchangeErr error, check func() error) error {
						transportErr, size = exchangeErr, len(raw)
						if exchangeErr == nil {
							decoded, parseErr := admission.DecodeClosedTokenBatchResult(raw)
							if parseErr != nil {
								t.Error(parseErr)
							}
							status = decoded.Status
							for _, signature := range decoded.Signatures {
								clear(signature)
							}
						}
						return complete(raw, exchangeErr, check)
					}
					return batch, err
				})
				s := h.Status()
				t.Logf("RESULT status=%d bytes=%d exchange=%v Holder=%v pending=%t remaining=%v", status, size, transportErr, err, s.Pending, s.Remaining)
				if status != want || transportErr != nil || s.Pending || s.Busy {
					t.Fatalf("want completed RESULT %d, got %d; Holder %v, Stock %+v", want, status, err, s)
				}
				if want == admission.ClosedTokenIssued && err != nil || want == admission.ClosedTokenExhausted && (err == nil || err.Error() != "closed token batch is unavailable") {
					t.Fatal("unexpected Holder result", err)
				}
			}
			before := readQuota()
			issue(holder, admission.ClosedTokenIssued)
			debited := readQuota()
			if len(debited) <= len(before) || !bytes.HasPrefix(debited, before) {
				t.Fatal("first exchange did not append a debit")
			}
			issue(holder, admission.ClosedTokenExhausted)
			if !bytes.Equal(debited, readQuota()) || holder.Status().Remaining[0] != 1 {
				t.Fatal("quota changed or Holder allocation refunded after exhaustion")
			}
			// A different permission can still use the same live Issuer.
			issue(routePermissionStock(t, f, admission.AllocationUser, [3]uint32{1, 0, 0}), admission.ClosedTokenIssued)
			if err := route.Close(); err != nil {
				t.Fatal(err)
			}
			if err := original.Close(); err != nil {
				t.Fatal(err)
			}
			b, err := hosting.Open(budgetRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			observed, err := b.Observe(t.Context())
			if err != nil || observed.ReservedBytes != 0 {
				t.Fatal("joined Issuer Hosting", observed.ReservedBytes, err)
			}
			t.Logf("retained debit bytes=%d Issuer Hosting reserved=%d", len(debited)-len(before), observed.ReservedBytes)
		})
	}
}
