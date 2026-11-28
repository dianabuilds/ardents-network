package receiver

import (
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// ValidateCarrier rejects a receiving Carrier outside the selected set before
// composition acquires Admission, Hosting or a listener. The signed member
// supplies the profile; no other Carrier is selected in its place.
func ValidateCarrier(profile string) error {
	switch transport.CarrierProfile(profile) {
	case transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC:
		return nil
	}
	return errors.New("closed shared carrier profile is unsupported")
}
