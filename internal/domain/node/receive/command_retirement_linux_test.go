//go:build linux

package receive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"syscall"
	"testing"
	"time"

	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

func TestJoinedRouteReceiveReport(t *testing.T) {
	independent := errors.New("independent cleanup")
	for _, tc := range []struct {
		name              string
		canceled, peer    bool
		terminal, cleanup error
		code              int
		outcome           string
	}{
		{"ordinary cancellation", true, false, nil, nil, 130, "canceled"},
		{"accepted peer on cancellation", true, true, syscall.EPIPE, nil, 130, "canceled"},
		{"independent physical failure", true, false, independent, nil, 1, "failed"},
		{"mixed peer and failure", true, false, errors.Join(syscall.EPIPE, independent), nil, 1, "failed"},
		{"cleanup after accepted peer", true, true, syscall.EPIPE, independent, 1, "failed"},
		{"peer without cancellation", false, true, syscall.EPIPE, nil, 1, "failed"},
		{"unchanged nil without cancellation", false, false, nil, nil, 130, "canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			if tc.canceled {
				cancel()
			} else {
				defer cancel()
			}
			var output bytes.Buffer
			if got := reportJoinedRouteReceive(ctx, &output, tc.terminal, tc.cleanup, tc.peer); got != tc.code {
				t.Fatalf("code = %d", got)
			}
			var event map[string]string
			decoder := json.NewDecoder(&output)
			if err := decoder.Decode(&event); err != nil || event["phase"] != "joined" || event["outcome"] != tc.outcome || event["operation"] != "route.receive" {
				t.Fatalf("report %v: %v", event, err)
			}
			if decoder.Decode(&event) == nil {
				t.Fatal("duplicate report")
			}
		})
	}
}

// The fixture controls a physical Carrier; framing still owns and joins its
// actual writer and close. It grants no Network or Admission authority.
type routeReceiveFaultConn struct {
	closed             chan struct{}
	once               sync.Once
	writeErr, closeErr error
}

func (c *routeReceiveFaultConn) Read([]byte) (int, error)  { <-c.closed; return 0, net.ErrClosed }
func (c *routeReceiveFaultConn) Write([]byte) (int, error) { return 0, c.writeErr }
func (c *routeReceiveFaultConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.closeErr
}
func (*routeReceiveFaultConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (*routeReceiveFaultConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (*routeReceiveFaultConn) SetDeadline(time.Time) error      { return nil }
func (*routeReceiveFaultConn) SetReadDeadline(time.Time) error  { return nil }
func (*routeReceiveFaultConn) SetWriteDeadline(time.Time) error { return nil }

func TestJoinedRouteReceivePhysicalCloseReport(t *testing.T) {
	independent := errors.New("independent physical close")
	for _, tc := range []struct {
		name               string
		writeErr, closeErr error
		canceled           bool
		code               int
		outcome            string
	}{
		{"peer cancellation", syscall.EPIPE, nil, true, 130, "canceled"},
		{"independent write", independent, nil, true, 1, "failed"},
		{"peer and independent close", syscall.EPIPE, independent, true, 1, "failed"},
		{"peer without cancellation", syscall.EPIPE, nil, false, 1, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := &routeReceiveFaultConn{closed: make(chan struct{}), writeErr: tc.writeErr, closeErr: tc.closeErr}
			s, lane, err := framing.PrepareJoined(context.Background(), conn, time.Now().Add(time.Minute), 32<<20, nil, framing.NewBudget(64<<20))
			if err != nil {
				t.Fatal(err)
			}
			s.Start()
			if err := lane.Close(); !errors.Is(err, tc.writeErr) {
				t.Fatal("terminal CLOSE lost write cause", err)
			}
			joined := s.Close()
			physical := s.PhysicalFailure()
			if !errors.Is(joined, tc.writeErr) || tc.closeErr != nil && !errors.Is(joined, tc.closeErr) {
				t.Fatal("joined physical causes lost", joined)
			}
			ctx, cancel := context.WithCancel(context.Background())
			if tc.canceled {
				cancel()
			} else {
				defer cancel()
			}
			var output bytes.Buffer
			code := reportJoinedRouteReceive(ctx, &output, physical, nil, s.OwnsPeerPhysicalFailure(physical))
			var event map[string]string
			if err := json.NewDecoder(&output).Decode(&event); err != nil || code != tc.code || event["phase"] != "joined" || event["outcome"] != tc.outcome {
				t.Fatalf("joined report code=%d event=%v error=%v", code, event, err)
			}
		})
	}
}
