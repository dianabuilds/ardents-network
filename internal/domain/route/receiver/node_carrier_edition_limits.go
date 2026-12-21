//go:build join_limits && (linux || darwin)

package receiver

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// Each side charges both lane-zero window frames (one sent and one received):
// two exact 20-byte frames on the Node Carrier setup reserve.
const nodeCarrierEditionBytes = 2 * (ardp.HeaderSize + 4)

func nodeCarrierSetupBytes() uint64 { return nodeCarrierEditionBytes }

// A paid forwarding window exchange cannot precede a restricted Bootstrap
// exchange on the same role channel.
func bootstrapAfterPaidWindow(paid bool) error {
	if paid {
		return errors.New("bootstrap after paid forwarding window")
	}
	return nil
}

// Isolated S requires one lane-zero kind 17 and its exact echo after mutual
// TLS, HELLO and ACCEPT and before the first OPEN on every fresh Node
// Carrier. It checks the edition only and grants no credit. The exchange
// uses the caller's existing setup bound without extending it.
func exchangeNodeCarrierEdition(ctx context.Context, conn net.Conn, end time.Time, dialer bool, check func() error) error {
	if ctx == nil || conn == nil || end.IsZero() || !time.Now().Before(end) {
		return context.DeadlineExceeded
	}
	if err := conn.SetDeadline(end); err != nil {
		return err
	}
	checkNow := func() error {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		return ctx.Err()
	}
	if err := checkNow(); err != nil {
		return err
	}
	if dialer {
		if err := ardp.WriteFrame(conn, ardp.ParentWindowFrame()); err != nil {
			return err
		}
		if err := checkNow(); err != nil {
			return err
		}
		answer, err := ardp.ReadFrame(conn)
		if err != nil {
			return err
		}
		if err := checkNow(); err != nil {
			return err
		}
		if err := ardp.CheckParentWindow(answer); err != nil {
			return errors.Join(errors.New("route Node Carrier edition echo refused"), err)
		}
	} else {
		offer, err := ardp.ReadFrame(conn)
		if err != nil {
			return err
		}
		if err := checkNow(); err != nil {
			return err
		}
		if err := ardp.CheckParentWindow(offer); err != nil {
			return errors.Join(errors.New("route Node Carrier edition exchange refused"), err)
		}
		if err := ardp.WriteFrame(conn, ardp.ParentWindowFrame()); err != nil {
			return err
		}
		if err := checkNow(); err != nil {
			return err
		}
	}
	if !time.Now().Before(end) {
		return context.DeadlineExceeded
	}
	return ctx.Err()
}

func restoreNodeCarrierDeadline(r *Receiver, conn net.Conn, end time.Time) error {
	return r.setOuterDeadline(conn, end)
}
