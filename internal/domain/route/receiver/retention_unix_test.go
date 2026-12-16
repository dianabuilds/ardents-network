//go:build linux || darwin

package receiver

import (
	"context"
	"errors"
	"runtime"
	"syscall"
	"testing"
	"time"
	"weak"

	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

func TestReceiverRetainsCausesWithoutPhysicalOwners(t *testing.T) {
	independent := errors.New("independent close")
	for _, tc := range []struct {
		name            string
		write, closeErr error
		carrier, peer   bool
		stage           string
	}{
		{"write", syscall.EPIPE, nil, false, true, "peer-retired-write"},
		{"close", nil, syscall.EPIPE, false, true, "terminal"},
		{"same owner", syscall.EPIPE, syscall.EPIPE, false, true, "peer-retired-write"},
		{"mixed", syscall.EPIPE, independent, false, false, "terminal"},
		{"accepted carrier", nil, syscall.EPIPE, true, true, "terminal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Receiver{listener: retiredReceiverListener{}, done: make(chan struct{})}
			r.ctx, r.cancel = context.WithCancel(t.Context())
			close(r.done)
			defer r.Close()
			var session weak.Pointer[framing.Session]
			conn := newLifecycleConn(false)
			carrier := weak.Make(conn)
			conn.partial, conn.closeFailure = tc.write, tc.closeErr
			if tc.carrier {
				r.recordAcceptedClose(conn, conn.Close())
			} else {
				s, l, err := newJoinedSession(r.ctx, conn, time.Now().Add(time.Minute), 32<<20, nil, framing.NewBudget(64<<20))
				if err != nil {
					t.Fatal(err)
				}
				session = weak.Make(s)
				untrack := r.trackAcceptedSession(s)
				if err := l.Close(); !errors.Is(err, tc.write) {
					t.Fatal(err)
				}
				first := r.finishSession(s)
				untrack()
				if first == nil || first != s.Close() {
					t.Fatal("session result changed")
				}
			}
			// Keep both Receiver trees live while the joined owners become unreachable.
			runtime.GC()
			runtime.GC()
			if session.Value() != nil || carrier.Value() != nil {
				t.Error("retired physical owner still reachable")
			}
			result := r.Close()
			if !errors.Is(result, syscall.EPIPE) || tc.closeErr != nil && !errors.Is(result, tc.closeErr) || result != r.Close() {
				t.Fatal("lost or replaced result", result)
			}
			if r.PeerRetirementOnly() != tc.peer || framing.TerminalFailureStage(result) != tc.stage {
				t.Fatal("wrong retirement classification", result)
			}
			runtime.KeepAlive(r)
		})
	}
}
