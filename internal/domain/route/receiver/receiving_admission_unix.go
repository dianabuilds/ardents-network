//go:build linux || darwin

package receiver

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

// Channel is observed only after exact peer TLS and HELLO validation. Binding
// remains local to this channel and is never a token challenge or hop label.
type Channel struct {
	Hello    ardp.Hello
	Binding  [32]byte
	capacity *admissionRetirement
}

// Admit is application composition over the actual receiving Admission owner.
// A successful Grant transfers its reservation to this physical work owner.
type Admit func(context.Context, Channel, []byte) (receiving.Grant, error)

// ErrSuccessorCapacity denotes a definite pre-spend refusal. The original
// live grant can still acknowledge a sequenced no-effect decision.
var ErrSuccessorCapacity = errors.New("capacity for the requested successor is unavailable")

// Refill composes genuine receiving Admission with additional Hosting capacity
// for the exact original admitted forwarding parent. remaining excludes ADMIT.
type Refill func(context.Context, Channel, receiving.Grant, uint64, []byte, receiving.ForwardRenewal) (receiving.Grant, error)

// An observation may return after the absolute bound, even before the
// context's timer callback has run. Check both before starting another effect.
func admissionWaitErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if end, ok := ctx.Deadline(); ok && !time.Now().Before(end) {
		return context.DeadlineExceeded
	}
	return nil
}

func observeAdmissionHello(ctx context.Context, a role.Authority, h ardp.Hello) error {
	if err := admissionWaitErr(ctx); err != nil {
		return err
	}
	_, err := a.Hello(h, false)
	return errors.Join(err, admissionWaitErr(ctx))
}

// readChannelStart authenticates the common channel binding before selecting
// ordinary Admission or narrowly bounded bootstrap. It grants neither mode.
func readChannelStart(ctx context.Context, conn net.Conn, a role.Authority, opened *ardp.Open, capacity *admissionRetirement) (Channel, error) {
	if err := admissionWaitErr(ctx); err != nil {
		return Channel{}, err
	}
	h, err := framing.ReadHello(conn)
	if err != nil {
		return Channel{}, err
	}
	if err := observeAdmissionHello(ctx, a, h); err != nil {
		return Channel{}, err
	}
	if opened != nil && (h.RecipientNodeID != opened.RecipientNodeID || h.RecipientDutyGeneration != opened.RecipientDutyGeneration || uint8(h.Purpose) != opened.Purpose || h.Deadline.After(opened.Deadline)) {
		return Channel{}, errors.New("route inner HELLO differs from OPEN")
	}
	hash, err := role.Binding(conn, h)
	if err != nil {
		return Channel{}, err
	}
	return Channel{Hello: h, Binding: hash, capacity: capacity}, nil
}

func readPendingFrame(ctx context.Context, conn net.Conn) (ardp.Frame, error) {
	if err := admissionWaitErr(ctx); err != nil {
		return ardp.Frame{}, err
	}
	f, err := ardp.ReadFrame(conn)
	if err = errors.Join(err, admissionWaitErr(ctx)); err != nil {
		clear(f.Body)
		return ardp.Frame{}, err
	}
	return f, nil
}

func readAdmissionFrame(ctx context.Context, conn net.Conn, a role.Authority, binding Channel, restricted bool) (ardp.Frame, error) {
	f, err := readPendingFrame(ctx, conn)
	if err != nil {
		return ardp.Frame{}, err
	}
	h := binding.Hello
	if h.Purpose == ardp.PurposeForwarding && f.Kind != ardp.KindBootstrap {
		if restricted || f.Kind != ardp.KindForwardingCredit || f.Lane != 0 {
			clear(f.Body)
			return ardp.Frame{}, errors.New("route forwarding window offer required")
		}
		if err := observeAdmissionHello(ctx, a, h); err != nil {
			return ardp.Frame{}, err
		}
		capacity := binding.capacity
		capacity.forwarding, err = capacity.joinQueues.ReserveForwardingReceive()
		if err != nil {
			return ardp.Frame{}, err
		}
		if err := observeAdmissionHello(ctx, a, h); err != nil {
			return ardp.Frame{}, err
		}
		if err := ardp.WriteFrame(conn, ardp.ForwardingCredit(0)); err != nil {
			return ardp.Frame{}, err
		}
		return readPendingFrame(ctx, conn)
	}
	return f, nil
}

func receiveAdmission(ctx context.Context, a role.Authority, admit Admit, binding Channel, f ardp.Frame) (receiving.Grant, error) {
	h := binding.Hello
	defer clear(f.Body)
	class, classErr := role.AdmissionClass(h.Purpose)
	if classErr != nil || f.Kind != ardp.KindAdmit || f.Lane != 0 || f.Body[0] != byte(class) {
		return receiving.Grant{}, errors.New("route purpose-bound admission required")
	}
	if h.Purpose == ardp.PurposeForwarding {
		if binding.capacity == nil || !binding.capacity.forwarding.Available() {
			return receiving.Grant{}, errors.New("route forwarding reservation absent before spend")
		}
		if err := observeAdmissionHello(ctx, a, h); err != nil {
			return receiving.Grant{}, err
		}
	}
	if err := admissionWaitErr(ctx); err != nil {
		return receiving.Grant{}, err
	}
	grant, err := admit(ctx, binding, f.Body[1:])
	if err != nil {
		return receiving.Grant{}, err
	}
	// The caller receives the Grant even on post-spend/ACK failure and joins
	// its transport before releasing it. Admission never owns that join.
	if grant.Allowance().Deadline() != h.InitialEnd() {
		return grant, errors.New("route admitted horizon differs")
	}
	return grant, observeAdmissionHello(ctx, a, h)
}
