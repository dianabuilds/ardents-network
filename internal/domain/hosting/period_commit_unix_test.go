//go:build linux || darwin

package hosting

import (
	"context"
	"errors"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
	"os"
	"testing"
	"testing/synctest"
)

// Hold a separate lease until every goroutine is blocked. This forces
// real independent handles to queue in a known order without sleeps.
func TestPeriodGroupLastCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root, reading, now := hostingFixture(t)
		first := openHostingFixture(t, root, reading, now)
		held, err := acquireTransactionLease(t.Context(), first.root)
		if err != nil {
			t.Fatal(err)
		}
		const n = 64
		done := make(chan error, n)
		var commits int
		for range n {
			b, err := bindBudget(root, first.measure, first.now)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := b.Close(); err != nil {
					t.Error(err)
				}
			})
			b.syncFile = func(f *os.File) error {
				info, err := f.Stat()
				if err != nil {
					return err
				}
				if info.IsDir() {
					commits++
				}
				return f.Sync()
			}
			go func() { _, err := b.Reserve(t.Context(), confirmationRequest(*now, 10)); done <- err }()
			synctest.Wait()
		}
		if err := held.close(); err != nil {
			t.Fatal(err)
		}
		var accepted int
		for range n {
			err := <-done
			if err == nil {
				accepted++
			} else if !errors.Is(err, ErrCapacity) {
				t.Fatal(err)
			}
		}
		if accepted != 40 || commits != n/maxPeriodGroup {
			t.Fatalf("accepted %d commits %d", accepted, commits)
		}
		state, err := readCommittedHostingState(first.root)
		if err != nil || state.Reserved != 800 {
			t.Fatal(state.Reserved, err)
		}
	})
}

func TestPeriodGroupSettlement(t *testing.T) {
	for _, fault := range []string{"clean", "cancel", "pending", "renamed", "discontinuity", "traffic"} {
		t.Run(fault, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root, reading, now := hostingFixture(t)
				a := openHostingFixture(t, root, reading, now)
				b := openHostingFixture(t, root, reading, now)
				other := openHostingFixture(t, root, reading, now)
				old, err := a.Reserve(t.Context(), confirmationRequest(*now, 50))
				if err != nil {
					t.Fatal(err)
				}
				live, err := other.Reserve(t.Context(), confirmationRequest(*now, 110))
				if err != nil {
					t.Fatal(err)
				}
				held, err := acquireTransactionLease(t.Context(), a.root)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				reading.Interfaces[0].Tx += 7
				if fault == "traffic" || fault == "discontinuity" {
					measure := b.measure
					b.measure = func(names []string) (counters.Reading, error) {
						if fault == "traffic" {
							reading.Interfaces[0].Tx += 650
						} else {
							reading.Interfaces[0].Tx -= 8
						}
						return measure(names)
					}
				}
				entered, resume := make(chan struct{}), make(chan struct{})
				a.syncFile = func(f *os.File) error {
					info, err := f.Stat()
					if err != nil {
						return err
					}
					if !info.IsDir() {
						close(entered)
						<-resume
					}
					if info.IsDir() && fault == "renamed" || !info.IsDir() && fault == "pending" {
						return context.DeadlineExceeded
					}
					return f.Sync()
				}
				released, reserved := make(chan error, 1), make(chan error, 1)
				go func() { released <- old.ReleaseJoined() }()
				synctest.Wait()
				go func() {
					h, err := b.Reserve(ctx, confirmationRequest(*now, 30))
					if (err == nil) != (h != nil) {
						t.Error("invalid handoff")
					}
					reserved <- err
				}()
				synctest.Wait()
				if err := held.close(); err != nil {
					t.Fatal(err)
				}
				<-entered
				if fault == "cancel" {
					cancel()
				}
				synctest.Wait()
				if len(released)+len(reserved) != 0 {
					t.Fatal("handoff before disk confirmation")
				}
				close(resume)
				left, right := <-released, <-reserved
				a.syncFile = (*os.File).Sync
				state, err := readCommittedHostingState(other.root)
				if err != nil {
					t.Fatal(err)
				}
				switch fault {
				case "pending", "renamed":
					if !errors.Is(left, ErrUncertain) || !errors.Is(right, ErrUncertain) || old.ReleaseJoined() != left || context.Cause(a.Uncertainty()) == nil || context.Cause(b.Uncertainty()) == nil {
						t.Fatal(left, right)
					}
					if fault == "pending" {
						if _, err := other.Observe(t.Context()); !errors.Is(err, ErrUncertain) || state.Reserved != 180 {
							t.Fatal("pending write admitted", err)
						}
						return
					}
				case "discontinuity":
					if left == nil || right == nil || state.Reserved != 180 || state.Used != 107 {
						t.Fatal("partial mutation", state, left, right)
					}
					return
				case "cancel", "traffic":
					if left != nil || !errors.Is(right, ErrCapacity) || state.Reserved != 120 {
						t.Fatal(state, left, right)
					}
					if fault == "traffic" && state.Used != 757 {
						t.Fatal(state.Used)
					}
				case "clean":
					if left != nil || right != nil || old.ReleaseJoined() != nil {
						t.Fatal(left, right)
					}
				}
				if err := live.ReleaseJoined(); err != nil {
					t.Fatal(err)
				}
				view, err := other.Observe(t.Context())
				want := uint64(40)
				if fault == "cancel" || fault == "traffic" {
					want = 0
				}
				if err != nil || view.ReservedBytes != want {
					t.Fatal(view, err)
				}
			})
		})
	}
}
