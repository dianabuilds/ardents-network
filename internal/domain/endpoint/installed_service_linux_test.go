//go:build linux && document_worker_installed

package endpoint_test

import (
	endpointfixture "github.com/dianabuilds/ardents-network/tests/e2e/endpoint"

	"crypto/tls"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	"path/filepath"
	"testing"
	"time"

	descriptorstore "github.com/dianabuilds/ardents-network/internal/domain/reachability/store"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

func installedServiceNetwork(t *testing.T, carrier string, evidence ...*installedReceiverEvidence) (*networkAdmissionFixture, *descriptorstore.Store) {
	var f *networkAdmissionFixture
	var reservations map[[32]byte]func()
	var certificates map[[32]byte]tls.Certificate
	if len(evidence) == 1 && evidence[0].enrollment != nil {
		f, reservations, certificates = newRoleRouteFixtureConfigured(t, transport.CarrierProfile(carrier), 1, false, true, func(f *networkAdmissionFixture, r map[[32]byte]func(), c map[[32]byte]tls.Certificate) {
			processfixture.AddPublicationFixtureNodes(t, &f.spec, r, c, routeFixtureBindHost, carrier, carrier == string(transport.ClosedCarrierTCP), false)
			evidence[0].enrollment.configure(t, f, carrier)
		})
	} else {
		f, reservations, certificates = publicationRouteNetwork(t, transport.CarrierProfile(carrier), true)
	}
	store, err := descriptorstore.Open(descriptorstore.Config{Root: t.TempDir(), Network: f.profile.NetworkID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	var observed *installedReceiverEvidence
	if len(evidence) == 1 {
		observed = evidence[0]
	}
	if observed != nil && observed.fileLoss != nil {
		loss := observed.fileLoss
		installedPublisherReceiversObserved(t, f, reservations, certificates, store, observed, loss.expectedClose, loss.observe)
	} else {
		installedPublisherReceiversObserved(t, f, reservations, certificates, store, observed, nil, nil)
	}
	return f, store
}

// Approval stays with the fixture authority. A participant receives only the
// signed response to its actual qualified request, never this signing key.
func installedServiceApproval(t *testing.T, base, role string, request []byte, f *networkAdmissionFixture) []byte {
	t.Helper()
	return endpointfixture.ApproveFixturePermission(t, filepath.Join(base, "allocation-"+role), request, f.profile, f.spec.Authority, time.Now(), false)
}
