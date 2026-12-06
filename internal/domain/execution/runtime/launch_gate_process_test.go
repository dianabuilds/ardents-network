package runtime

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/host/worker"
)

func TestLaunchGateProcessRestart(t *testing.T) {
	const scenario = "ARDENTS_TEST_LAUNCH_GATE_PROCESS"
	mode := os.Getenv(scenario)
	if mode == "" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		for _, phase := range []string{"failed", "fresh"} {
			cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestLaunchGateProcessRestart$", "-test.timeout=30s")
			cmd.Env = append(os.Environ(), scenario+"="+phase)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s process: %v\n%s", phase, err, output)
			}
		}
		return
	}
	if mode != "failed" && mode != "fresh" {
		t.Fatalf("unknown process scenario %q", mode)
	}
	if len(launchGate.slot) != 0 {
		t.Fatal("process started with a held worker slot")
	}
	want, wantActivations := errActivationReached, 1
	if mode == "failed" {
		original := newReaderLaunchOwner(t, 1)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		protocol := &canceledReaderActivation{cancel: cancel, instance: worker.Instance{Name: "reader-1"}}
		original.pinCleanup = func(worker.Instance, func(error)) (func() error, error) {
			return func() error { return syscall.EBUSY }, nil
		}
		err := launchTestReader(t, original, ctx, protocol)
		closed := original.Close()
		if !errors.Is(err, syscall.EBUSY) || !errors.Is(closed, syscall.EBUSY) || protocol.initSent {
			t.Fatalf("original cleanup: launch=%v close=%v INIT=%t", err, closed, protocol.initSent)
		}
		want, wantActivations = syscall.EBUSY, 0
	}
	other := newReaderLaunchOwner(t, 2)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	boundary := &readerActivationBoundary{}
	err := launchTestReader(t, other, ctx, boundary)
	if !errors.Is(err, want) || boundary.activations != wantActivations || boundary.inits != 0 || ctx.Err() != nil {
		t.Errorf("%s process: err=%v, context=%v, worker calls=%+v", mode, err, ctx.Err(), boundary)
	}
	if err := other.Close(); err != nil {
		t.Errorf("fresh Owner recorded a cleanup failure: %v", err)
	}
}
