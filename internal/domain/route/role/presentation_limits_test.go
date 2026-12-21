//go:build join_limits

package role

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

type refusedWindowIO struct {
	writes int
}

func (r *refusedWindowIO) Read([]byte) (int, error)         { return 0, net.ErrClosed }
func (r *refusedWindowIO) Write(p []byte) (int, error)      { r.writes++; return 0, net.ErrClosed }
func (r *refusedWindowIO) Close() error                     { return nil }
func (r *refusedWindowIO) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (r *refusedWindowIO) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (r *refusedWindowIO) SetDeadline(time.Time) error      { return nil }
func (r *refusedWindowIO) SetReadDeadline(time.Time) error  { return nil }
func (r *refusedWindowIO) SetWriteDeadline(time.Time) error { return nil }

// The holder reserves the paid window before sending its offer or waiting for
// the echo: an unavailable or already released reservation performs no I/O
// and never reaches presentation.
func TestJoinLimitPresentForwardingRequiresReservedWindowBeforeIO(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	hello := ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: now.Add(time.Minute)}
	for _, released := range []bool{false, true} {
		t.Run(fmt.Sprint("released-", released), func(t *testing.T) {
			observations, presentations := 0, 0
			authority := Authority{Current: func() (network.RuntimeView, error) {
				observations++
				return network.RuntimeView{}, errors.New("unexpected observation")
			}}
			var receive *channel.ForwardingReceive
			if released {
				var err error
				receive, err = channel.NewBudget(uint64(ardp.ForwardingWindow)).ReserveForwardingReceive()
				if err != nil {
					t.Fatal(err)
				}
				receive.Release()
			}
			conn := &refusedWindowIO{}
			err := PresentForwarding(t.Context(), t.Context(), conn, authority, hello, func(context.Context, ardp.Hello) ([]byte, error) {
				presentations++
				return nil, errors.New("unexpected presentation")
			}, receive)
			if err == nil || conn.writes != 0 || observations != 0 || presentations != 0 {
				t.Fatalf("unreserved forwarding reached I/O or presentation: err=%v writes=%d observations=%d presentations=%d", err, conn.writes, observations, presentations)
			}
		})
	}
}

// Isolated S requires lane-zero kind 17 with the exact window before holder
// presentation. Wrong kind, value, lane, direction or an unrelated answer is
// refused without calling the token owner or emitting ADMIT.
func TestJoinLimitPresentForwardingRefusesInvalidWindowBeforePresentation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		response []byte
	}{
		{"lane-zero-kind-13", forwardWindowRaw(13, 0, []byte{0, 0x18, 0, 0})},
		{"wrong-window-value", forwardWindowRaw(17, 0, []byte{0, 0x18, 0, 1})},
		{"child-lane-kind-17", forwardWindowRaw(17, 1, []byte{0, 0x18, 0, 0})},
		{"child-kind-13-on-parent", forwardWindowRaw(13, 1, []byte{0, 0x18, 0, 0})},
		{"unrelated-accept", acceptRoleFrame(t)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server, interrupt := presentationTLS(t)
			now := time.Now().UTC().Truncate(time.Second)
			view := authorityObservation(t, now, 1, [32]byte{104})
			duty, err := view.RetainDuty([32]byte{1}, now)
			if err != nil {
				t.Fatal(err)
			}
			a := Authority{Duty: duty, Profile: view.Profile().ProfileBinding, Current: func() (network.RuntimeView, error) { return view, nil }}
			hello, err := a.FreshHello(now.Add(time.Minute), ardp.PurposeForwarding, false)
			if err != nil {
				t.Fatal(err)
			}
			receive, err := channel.NewBudget(uint64(ardp.ForwardingWindow)).ReserveForwardingReceive()
			if err != nil {
				t.Fatal(err)
			}
			defer receive.Release()
			presentations := 0
			peerDone := make(chan error, 1)
			go func() {
				got, err := channel.ReadHello(server)
				if err != nil {
					peerDone <- err
					return
				}
				if got != hello {
					peerDone <- errors.New("HELLO changed")
					return
				}
				offer, err := ardp.ReadFrame(server)
				if err != nil || offer.Kind != ardp.KindParentWindow || offer.Lane != 0 || !bytes.Equal(offer.Body, []byte{0, 0x18, 0, 0}) {
					peerDone <- errors.Join(errors.New("missing exact isolated offer"), err)
					return
				}
				if _, err := server.Write(tc.response); err != nil {
					peerDone <- err
					return
				}
				frame, readErr := ardp.ReadFrame(server)
				if readErr == nil && frame.Kind == ardp.KindAdmit {
					peerDone <- errors.New("ADMIT emitted after refused window")
					return
				}
				peerDone <- nil
			}()
			err = PresentForwarding(t.Context(), t.Context(), client, a, hello, func(context.Context, ardp.Hello) ([]byte, error) {
				presentations++
				return bytes.Repeat([]byte{9}, 354), nil
			}, receive)
			if err == nil || presentations != 0 {
				t.Fatalf("invalid window reached presentation: err=%v count=%d", err, presentations)
			}
			interrupt()
			if err := <-peerDone; err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The valid isolated exchange reserves, offers, waits for the echo, then
// presents the token and waits for ACCEPT.
func TestJoinLimitPresentForwardingEchoPrecedesPresentation(t *testing.T) {
	client, server, interrupt := presentationTLS(t)
	defer interrupt()
	now := time.Now().UTC().Truncate(time.Second)
	view := authorityObservation(t, now, 1, [32]byte{104})
	duty, err := view.RetainDuty([32]byte{1}, now)
	if err != nil {
		t.Fatal(err)
	}
	a := Authority{Duty: duty, Profile: view.Profile().ProfileBinding, Current: func() (network.RuntimeView, error) { return view, nil }}
	hello, err := a.FreshHello(now.Add(time.Minute), ardp.PurposeForwarding, false)
	if err != nil {
		t.Fatal(err)
	}
	receive, err := channel.NewBudget(uint64(ardp.ForwardingWindow)).ReserveForwardingReceive()
	if err != nil {
		t.Fatal(err)
	}
	defer receive.Release()
	presentations := 0
	offerSeen := make(chan struct{})
	allowEcho := make(chan struct{})
	peerDone := make(chan error, 1)
	go func() {
		if got, err := channel.ReadHello(server); err != nil || got != hello {
			peerDone <- errors.Join(errors.New("HELLO changed"), err)
			return
		}
		offer, err := ardp.ReadFrame(server)
		if err != nil || offer.Kind != ardp.KindParentWindow || offer.Lane != 0 || !bytes.Equal(offer.Body, []byte{0, 0x18, 0, 0}) {
			peerDone <- errors.Join(errors.New("missing exact isolated offer"), err)
			return
		}
		close(offerSeen)
		<-allowEcho
		if err := ardp.WriteFrame(server, ardp.ParentWindowFrame()); err != nil {
			peerDone <- err
			return
		}
		admit, err := ardp.ReadFrame(server)
		if err != nil || admit.Kind != ardp.KindAdmit || admit.Lane != 0 || len(admit.Body) != 355 || admit.Body[0] != 2 {
			peerDone <- errors.Join(errors.New("invalid ADMIT after echo"), err)
			return
		}
		if err := channel.Accept(server); err != nil {
			peerDone <- err
			return
		}
		peerDone <- nil
	}()
	result := make(chan error, 1)
	go func() {
		result <- PresentForwarding(t.Context(), t.Context(), client, a, hello, func(context.Context, ardp.Hello) ([]byte, error) {
			presentations++
			return bytes.Repeat([]byte{7}, 354), nil
		}, receive)
	}()
	<-offerSeen
	if presentations != 0 {
		t.Fatal("presentation occurred before the matching echo")
	}
	select {
	case err := <-result:
		t.Fatalf("presentation returned before echo: %v", err)
	default:
	}
	close(allowEcho)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := <-peerDone; err != nil {
		t.Fatal(err)
	}
	if presentations != 1 {
		t.Fatalf("presentation count = %d", presentations)
	}
}

func forwardWindowRaw(kind uint8, lane uint32, body []byte) []byte {
	raw := []byte{'A', 'R', 'D', 'P', 0, 3, kind, 0}
	raw = binary.BigEndian.AppendUint32(raw, lane)
	raw = binary.BigEndian.AppendUint32(raw, uint32(len(body)))
	return append(raw, body...)
}

func acceptRoleFrame(t *testing.T) []byte {
	t.Helper()
	frame, err := ardp.AcceptFrame(0, channel.Window)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := ardp.EncodeFrame(frame)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
