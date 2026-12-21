//go:build !join_limits && (linux || darwin)

package receiver

import (
	"context"
	"net"
	"time"
)

// Serving A has no isolated Node Carrier edition exchange and charges no
// edition frames to the Carrier setup reserve.
func bootstrapAfterPaidWindow(bool) error { return nil }

func exchangeNodeCarrierEdition(context.Context, net.Conn, time.Time, bool, func() error) error {
	return nil
}

func restoreNodeCarrierDeadline(*Receiver, net.Conn, time.Time) error { return nil }

func nodeCarrierSetupBytes() uint64 { return 0 }
