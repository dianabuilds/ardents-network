//go:build linux

package processfixture

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"testing"
)

// StartRouteReceiver joins the exact development receiver process after its
// original readiness and refuses unclean cancellation at the owning command.
func StartRouteReceiver(t testing.TB, binary, plan string) {
	t.Helper()
	cmd := exec.Command(binary, "route", "receive", "--config", plan)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			t.Error("signal original receiver", err)
		}
		err := cmd.Wait()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 130 {
			t.Error("receiver did not complete original retirement", err)
		}
	})
	var ready struct{ Operation, Phase string }
	if err := json.NewDecoder(out).Decode(&ready); err != nil || ready.Operation != "route.receive" || ready.Phase != "listening" {
		t.Fatal("original receiver readiness unavailable", err)
	}
}
