//go:build linux || darwin

package receiver

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

// Pause the next selected writer while it installs its deadline, before Write.
type relayDeadlineGate struct {
	net.Conn
	next chan chan struct{}
}

func (c *relayDeadlineGate) SetWriteDeadline(end time.Time) error {
	select {
	case resume := <-c.next:
		<-resume
	default:
	}
	return c.Conn.SetWriteDeadline(end)
}

type relayFixture struct {
	parent, carrier      *framing.Session
	upstream, downstream net.Conn
	result               chan error
	gate                 *relayDeadlineGate
	end                  time.Time
}

func newRelayFixture(t *testing.T, run func(context.Context, *framing.Lane, *framing.Lane) error) *relayFixture {
	t.Helper()
	end := time.Now().Add(time.Minute)
	sourceConn, upstream := net.Pipe()
	targetConn, downstream := net.Pipe()
	gate := &relayDeadlineGate{targetConn, make(chan chan struct{}, 1)}
	targetParent := framing.PrepareNodeCarrier(t.Context(), gate, end, nil, false, framing.NewBudget(1<<20), framing.Handlers{Relay: true})
	targetParent.Start()
	result := make(chan error, 2)
	open := func(ctx context.Context, source *framing.Lane, body []byte) error {
		target, err := targetParent.Open(ctx, ctx, append(body, byte(ardp.OrdinaryChild)))
		if err == nil {
			defer target.FinishDiscardInput()
			err = run(ctx, source, target)
		}
		result <- err
		return err
	}
	sourceParent := framing.Prepare(t.Context(), sourceConn, end, 1<<20, nil, false, framing.NewBudget(1<<20), framing.Handlers{Relay: true, Open: open})
	sourceParent.Start()
	t.Cleanup(func() {
		_ = upstream.Close()
		_ = downstream.Close()
		_ = sourceParent.Close()
		_ = targetParent.Close()
	})
	return &relayFixture{sourceParent, targetParent, upstream, downstream, result, gate, end}
}

func (r *relayFixture) open(t *testing.T, id uint32) {
	t.Helper()
	r.openPurpose(t, id, ardp.PurposeDataJoin)
}

func (r *relayFixture) openPurpose(t *testing.T, id uint32, purpose ardp.Purpose) {
	t.Helper()
	body := ardp.EncodeOpen(ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: uint8(purpose), Deadline: r.end}, false)
	sendRelayFrame(t, r.upstream, id, ardp.KindOpen, body)
	wantRelayFrame(t, r.downstream, id, ardp.KindOpen, append(body, byte(ardp.OrdinaryChild)))
	synctest.Wait()
}

func ordinaryRelay(ctx context.Context, source, target *framing.Lane) error {
	return relayLanes(ctx, source, target, nil)
}

func (r *relayFixture) finishSibling(t *testing.T) {
	t.Helper()
	sendRelayFrame(t, r.upstream, 3, ardp.KindEOF, nil)
	wantRelayFrame(t, r.downstream, 3, ardp.KindEOF, nil)
	sendRelayFrame(t, r.downstream, 3, ardp.KindBytes, []byte("reply"))
	wantRelayFrame(t, r.upstream, 3, ardp.KindBytes, []byte("reply"))
	sendRelayFrame(t, r.downstream, 3, ardp.KindEOF, nil)
	wantRelayFrame(t, r.upstream, 3, ardp.KindEOF, nil)
	wantRelayFrame(t, r.downstream, 3, ardp.KindClose, []byte{0})
	wantRelayFrame(t, r.upstream, 3, ardp.KindClose, []byte{0})
	if err := <-r.result; err != nil {
		t.Fatal(err)
	}
}

func TestRelayLanesCleanCloseBeforePhysicalEOF(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRelayFixture(t, ordinaryRelay)
		r.open(t, 1)
		r.open(t, 3)
		resume := make(chan struct{})
		r.gate.next <- resume
		sendRelayFrame(t, r.upstream, 1, ardp.KindEOF, nil)
		synctest.Wait()
		if len(r.gate.next) != 0 {
			t.Fatal("forward EOF never reached deadline installation")
		}
		sendRelayFrame(t, r.downstream, 1, ardp.KindClose, []byte{0})
		wantRelayFrame(t, r.upstream, 1, ardp.KindEOF, nil)
		close(resume)
		err := <-r.result
		f, readErr := ardp.ReadFrame(r.upstream)
		if err != nil || readErr != nil || f.Kind != ardp.KindClose || f.Lane != 1 || !bytes.Equal(f.Body, []byte{0}) {
			t.Fatalf("clean peer CLOSE produced relay result %v and terminal %+v (%v)", err, f, readErr)
		}
		r.finishSibling(t)
	})
}

func TestRelayLanesPropagatesPeerRefusal(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		upstreamRefuses, afterEOF bool
	}{
		{name: "downstream"},
		{name: "downstream after forward EOF", afterEOF: true},
		{name: "upstream cancels open handler", upstreamRefuses: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRelayFixture(t, ordinaryRelay)
				r.open(t, 1)
				r.open(t, 3)
				if tc.afterEOF {
					sendRelayFrame(t, r.upstream, 1, ardp.KindEOF, nil)
					wantRelayFrame(t, r.downstream, 1, ardp.KindEOF, nil)
					synctest.Wait()
				}
				refusing, live := r.downstream, r.upstream
				if tc.upstreamRefuses {
					refusing, live = r.upstream, r.downstream
				}
				sendRelayFrame(t, refusing, 1, ardp.KindClose, []byte{1})
				wantRelayFrame(t, live, 1, ardp.KindClose, []byte{1})
				if err := <-r.result; err == nil || !strings.Contains(err.Error(), "route peer refused lane") {
					t.Fatalf("relay lost the peer refusal: %v", err)
				}
				r.finishSibling(t)
			})
		})
	}
}

func TestIssuerRelayReverseEOFWaitsForClose(t *testing.T) {
	for _, cancelWait := range []bool{false, true} {
		name := "clean"
		if cancelWait {
			name = "canceled"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var cancel context.CancelCauseFunc
				r := newRelayFixture(t, func(ctx context.Context, source, target *framing.Lane) error {
					ctx, cancel = context.WithCancelCause(ctx)
					defer cancel(nil)
					return relayLanes(ctx, source, target, target.WaitPeerRetirement)
				})
				r.open(t, 1)
				sendRelayFrame(t, r.upstream, 1, ardp.KindEOF, nil)
				wantRelayFrame(t, r.downstream, 1, ardp.KindEOF, nil)
				sendRelayFrame(t, r.downstream, 1, ardp.KindEOF, nil)
				next := make(chan ardp.Frame, 1)
				go func() { f, _ := ardp.ReadFrame(r.upstream); next <- f }()
				synctest.Wait()
				select {
				case f := <-next:
					t.Fatalf("reverse output before Issuer CLOSE: %+v", f)
				default:
				}
				if cancelWait {
					cause := errors.New("caller canceled waiting for Issuer release")
					cancel(cause)
					wantRelayFrame(t, r.downstream, 1, ardp.KindClose, []byte{1})
					f := <-next
					if f.Kind != ardp.KindClose || f.Lane != 1 || !bytes.Equal(f.Body, []byte{1}) || !errors.Is(<-r.result, cause) {
						t.Fatal("Issuer cancellation lost its refusal or cause", f)
					}
					return
				}
				sendRelayFrame(t, r.downstream, 1, ardp.KindClose, []byte{0})
				if f := <-next; f.Kind != ardp.KindEOF || f.Lane != 1 {
					t.Fatal("expected reverse EOF after Issuer released work", f)
				}
				wantRelayFrame(t, r.upstream, 1, ardp.KindClose, []byte{0})
				if err := <-r.result; err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestRelayRetainsStartedEOFFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRelayFixture(t, ordinaryRelay)
		r.open(t, 1)
		sendRelayFrame(t, r.upstream, 1, ardp.KindEOF, nil)
		var prefix [1]byte
		if _, err := io.ReadFull(r.downstream, prefix[:]); err != nil {
			t.Fatal(err)
		}
		sendRelayFrame(t, r.downstream, 1, ardp.KindClose, []byte{0})
		wantRelayFrame(t, r.upstream, 1, ardp.KindEOF, nil)
		if err := r.downstream.Close(); err != nil {
			t.Fatal(err)
		}
		wantRelayFrame(t, r.upstream, 1, ardp.KindClose, []byte{1})
		if err := <-r.result; !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("lost partial physical write failure: %v", err)
		}
	})
}

func sendRelayFrame(t *testing.T, peer net.Conn, id uint32, kind uint8, body []byte) {
	t.Helper()
	if err := ardp.WriteFrame(peer, ardp.Frame{Kind: kind, Lane: id, Body: body}); err != nil {
		t.Fatal(err)
	}
}

func wantRelayFrame(t *testing.T, peer net.Conn, id uint32, kind uint8, body []byte) {
	t.Helper()
	f, err := ardp.ReadFrame(peer)
	if err != nil || f.Kind != kind || f.Lane != id || !bytes.Equal(f.Body, body) {
		t.Fatalf("got %+v (%v), want kind %d lane %d body %x", f, err, kind, id, body)
	}
}

func TestForwardLaneFitsDestinationFrames(t *testing.T) {
	local, peer := net.Pipe()
	end := time.Now().Add(5 * time.Second)
	if err := peer.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	session, lane, err := framing.PrepareJoined(t.Context(), local, end, 1<<20, nil, framing.NewBudget(1<<20))
	if err != nil {
		t.Fatal(err)
	}
	session.Start()
	t.Cleanup(func() { _ = peer.Close(); _ = session.Close() })

	width := ardp.MaximumBodySize - ardp.HeaderSize
	body := make([]byte, 5*width)
	for i := range body {
		body[i] = byte(i % 251)
	}
	done := make(chan error, 1)
	go func() {
		done <- forwardLane(t.Context(), lane, io.LimitReader(bytes.NewReader(body), int64(len(body))), nil)
	}()
	firstPart := int(framing.Window) - 4*width
	offset := 0
	for i, size := range []int{width, width, width, width, firstPart, width - firstPart} {
		frame, err := ardp.ReadFrame(peer)
		if err != nil || frame.Kind != ardp.KindBytes || !bytes.Equal(frame.Body, body[offset:offset+size]) {
			t.Fatalf("frame %d has kind %d and %d bytes, want %d exact bytes: %v", i, frame.Kind, len(frame.Body), size, err)
		}
		offset += size
		if offset == int(framing.Window) {
			credit := binary.BigEndian.AppendUint32(nil, uint32(width-firstPart))
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindCredit, Lane: frame.Lane, Body: credit}); err != nil {
				t.Fatal(err)
			}
		}
	}
	frame, err := ardp.ReadFrame(peer)
	if err != nil || frame.Kind != ardp.KindEOF {
		t.Fatalf("expected directional EOF, got kind %d: %v", frame.Kind, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
