package network_test

import (
	"errors"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
)

func TestConfirmedFloorStillRequiresIndependentAgreement(t *testing.T) {
	at := time.Unix(1800000000, 0)
	evidence := network.ClockEvidence{Wall: at, Monotonic: at, Independent: at.Add(-time.Nanosecond)}
	if observed, err := network.ConfirmTime(evidence, at.Unix()+2); !errors.Is(err, network.ErrClockUncertain) || !observed.Instant().IsZero() {
		t.Fatal("floor correction exceeded maximum independent disagreement", err)
	}
}

func TestMissingClockCannotBeReplacedByElapsedTime(t *testing.T) {
	at := time.Unix(1800000000, 0)
	observed, err := network.ConfirmTime(network.ClockEvidence{Monotonic: at, Independent: at}, at.Unix())
	if !errors.Is(err, network.ErrClockUncertain) || !observed.Instant().IsZero() {
		t.Fatal("missing verification clock produced a trusted instant", err)
	}
}
