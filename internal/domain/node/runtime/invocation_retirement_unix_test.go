//go:build linux || darwin

package runtime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

func TestInvocationTimesAutonomousRetirement(t *testing.T) {
	for _, mode := range []string{"announced", "announcement-pending", "late-supervisor", "timely-join"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const wait = 10 * time.Millisecond
				f := &forwarding{nodeLifetime: newNodeLifetime(t.Context(), role.Authority{}, "forwarding", "", "", "")}
				f.hooks = f
				handle := &Forwarding{original: f}
				cause := errors.New("original State observation failed")
				var deadline time.Time
				deny := func() {
					deadline = time.Now().Add(wait)
					f.deny(cause, "network")
				}

				if mode == "late-supervisor" {
					deny()
					time.Sleep(wait / 2)
				}
				notices := make(chan time.Time, 2)
				released := false
				completed := make(chan InvocationCompletion, 1)
				output := make(chan struct{})
				unblock := sync.OnceFunc(func() { close(output) })
				finish := sync.OnceFunc(f.finish)
				defer func() {
					handle.Stop()
					unblock()
					finish()
				}()
				var announcement context.Context
				go func() {
					completed <- SuperviseInvocation(t.Context(), handle, wait, func(ctx context.Context) error {
						announcement = ctx
						if mode == "announcement-pending" {
							<-output
						}
						return ctx.Err()
					}, func(context.Context) { notices <- time.Now() }, func() error {
						released = true
						return nil
					})
				}()
				synctest.Wait()
				if mode != "late-supervisor" {
					time.Sleep(3 * wait)
					synctest.Wait()
					if len(notices) != 0 || announcement.Err() != nil {
						t.Fatal("listening time counted as retirement")
					}
					deny()
				}
				if announcement.Err() != context.Canceled || t.Context().Err() != nil {
					t.Fatal("autonomous denial did not cancel listening with a live caller")
				}
				time.Sleep(time.Until(deadline) - time.Nanosecond)
				synctest.Wait()
				if len(notices) != 0 {
					t.Fatal("retirement reported before its deadline")
				}
				if mode != "timely-join" {
					time.Sleep(time.Nanosecond)
					synctest.Wait()
					if len(notices) != 1 || !(<-notices).Equal(deadline) {
						t.Fatal("missing notice at the original retirement deadline")
					}
					time.Sleep(2 * wait)
					synctest.Wait()
					if released || len(completed) != 0 || len(notices) != 0 {
						t.Fatal("timeout released State, returned from the invocation or repeated the notice")
					}
				}
				unblock()
				finish()
				got := <-completed
				if !released || got.TimedOut != (mode != "timely-join") || got.Outcome != "failed" || got.FirstOwner != "network" || got.AnnouncementError != nil || !errors.Is(handle.Close(), cause) {
					t.Fatalf("lost original completion: %+v", got)
				}
			})
		})
	}
}
