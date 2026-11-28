package route

import "testing"

func TestClosedReleaseCarrierAdmission(t *testing.T) {
	for _, profile := range []string{"ardents-carrier-tcp-tls-v2", "ardents-carrier-quic-v2"} {
		if !CarrierPermitted(profile) {
			t.Fatalf("selected Carrier profile %q refused", profile)
		}
	}
	for _, profile := range []string{"", "ardents-carrier-quic-v1", "ardents-carrier-tcp-tls-v1", "other"} {
		if CarrierPermitted(profile) {
			t.Fatalf("unselected profile %q admitted", profile)
		}
	}
}
