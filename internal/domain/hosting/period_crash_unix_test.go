//go:build linux || darwin

package hosting

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
)

func TestPeriodGroupProcessExit(t *testing.T) {
	const childRoot = "ARDENTS_HOSTING_GROUP_TEST_ROOT"
	const childPhase = "ARDENTS_HOSTING_GROUP_TEST_PHASE"
	if root := os.Getenv(childRoot); root != "" {
		synctest.Test(t, func(t *testing.T) {
			reading := &counters.Reading{Boot: "boot-one", Interfaces: []counters.Interface{{Name: "eth0", Index: 2, Tx: 500, Rx: 800}}}
			now := time.Date(2026, 9, 14, 0, 0, 0, 0, time.UTC)
			a := openHostingFixture(t, root, reading, &now)
			b := openHostingFixture(t, root, reading, &now)
			held, err := acquireTransactionLease(t.Context(), a.root)
			if err != nil {
				t.Fatal(err)
			}
			a.syncFile = func(f *os.File) error {
				info, e := f.Stat()
				if e != nil {
					return e
				}
				if e = f.Sync(); e != nil {
					return e
				}
				if info.IsDir() == (os.Getenv(childPhase) == "renamed") {
					os.Exit(72)
				}
				return nil
			}
			for _, owner := range []*Budget{a, b} {
				go func() {
					_, err := owner.Reserve(t.Context(), confirmationRequest(now, 40))
					t.Error("unexpected response", err)
				}()
				synctest.Wait()
			}
			if err := held.close(); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		})
		return
	}
	for _, stage := range []string{"pending", "renamed"} {
		t.Run(stage, func(t *testing.T) {
			root, reading, now := hostingFixture(t)
			original := openHostingFixture(t, root, reading, now)
			live, err := original.Reserve(t.Context(), confirmationRequest(*now, 50))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPeriodGroupProcessExit$")
			cmd.Env = append(os.Environ(), childRoot+"="+root, childPhase+"="+stage)
			out, err := cmd.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != 72 {
				t.Fatalf("unexpected child %v %s", err, out)
			}
			reopened, err := openHosting(root, original.measure, original.now)
			if stage == "pending" {
				if reopened != nil || !errors.Is(err, ErrUncertain) {
					t.Fatal("reopened unconfirmed group", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			view, err := reopened.Observe(t.Context())
			if err != nil || view.ReservedBytes != 160 {
				t.Fatal("partial group", view, err)
			}
			if err := live.ReleaseJoined(); err != nil {
				t.Fatal(err)
			}
			view, err = reopened.Observe(t.Context())
			if err != nil || view.ReservedBytes != 100 {
				t.Fatal("lost crash coverage", view, err)
			}
		})
	}
}
