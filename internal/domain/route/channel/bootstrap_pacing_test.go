package channel

import (
	"errors"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestBootstrapPacingRetainsOneBoundedFrame(t *testing.T) {
	for _, mode := range []string{"success", "cancel", "deadline", "authority", "late"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				conn := newLifecycleConn(false)
				expired := errors.New("authority expired")
				var revoked atomic.Bool
				s := New(t.Context(), conn, time.Now().Add(10*time.Second), 32<<20, func() error {
					if revoked.Load() {
						return expired
					}
					return nil
				}, false, &Budget{maximum: 64 << 20}, nil)
				defer s.Close()
				l := lifecycleLane(t, s, 1)
				sibling := lifecycleLane(t, s, 3)
				start := time.Now()
				charges := 0
				l.chargeOutput = func(cost uint64, terminal bool) (time.Time, error) {
					if terminal {
						return time.Time{}, nil
					}
					charges++
					if mode == "late" {
						return s.end, errors.New("too late")
					}
					if charges == 1 {
						return start.Add(time.Second), errors.New("insufficient credit")
					}
					return time.Time{}, nil
				}
				done := make(chan error, 1)
				go func() { _, err := l.Write([]byte("first")); done <- err }()
				synctest.Wait()
				if mode == "late" {
					if err := <-done; err == nil || len(conn.writes) != 0 {
						t.Fatal("expired attempt sent")
					}
					return
				}
				if charges != 1 || s.writing || l.queuedOutput != 21 || s.outbound != 21 || len(conn.writes) != 0 || l.credit != Window {
					t.Fatal("blocked frame lost ownership or spent", charges, s.writing, l.queuedOutput, s.outbound, l.credit)
				}
				if _, err := sibling.Write([]byte("next")); err != nil || len(conn.writes) != 1 || time.Since(start) != 0 {
					t.Fatal("sibling held", err)
				}
				switch mode {
				case "cancel":
					l.Seal()
				case "deadline":
					if err := l.SetWriteDeadline(start.Add(time.Millisecond)); err != nil {
						t.Fatal(err)
					}
				case "authority":
					revoked.Store(true)
				}
				err := <-done
				if mode == "success" {
					if err != nil || len(conn.writes) != 2 || charges != 2 || time.Since(start) != time.Second {
						t.Fatal("did not pay once", err, charges, time.Since(start))
					}
				} else {
					want := map[string]error{"cancel": net.ErrClosed, "deadline": os.ErrDeadlineExceeded, "authority": expired}[mode]
					if !errors.Is(err, want) || charges != 1 || len(conn.writes) != 1 {
						t.Fatal("wait escaped original bounds", err, charges)
					}
				}
				synctest.Wait()
				if l.queuedOutput != 0 || s.outbound != 0 || s.writing || len(l.waiters) != 0 {
					t.Fatal("retained frame or waiter")
				}
			})
		})
	}
}
