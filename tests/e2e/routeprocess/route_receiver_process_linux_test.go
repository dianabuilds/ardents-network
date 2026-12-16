package routeprocess_test

import (
	"bytes"
	"encoding/json"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

type routeBootstrapPeer struct {
	command    *exec.Cmd
	diagnostic bytes.Buffer
	waited     bool
}

func startRouteBootstrapPeer(t *testing.T, binary, config string) *routeBootstrapPeer {
	t.Helper()
	return startReceiver(t, binary, config, false)
}
func startReceiver(t *testing.T, binary, config string, managed bool) *routeBootstrapPeer {
	t.Helper()
	peer := &routeBootstrapPeer{command: exec.CommandContext(t.Context(), binary, "route", "receive", "--config", config)}
	if managed {
		dup, err := syscall.Dup(4)
		if err != nil {
			t.Fatal(err)
		}
		signal := os.NewFile(uintptr(dup), "line revoke")
		defer signal.Close()
		peer.command.ExtraFiles = []*os.File{signal}
		peer.command.Args = append(peer.command.Args, "--line-stop")
	}
	out, err := peer.command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	peer.command.Stderr = &peer.diagnostic
	if err := peer.command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !peer.waited {
			_ = peer.command.Process.Kill()
			_ = peer.command.Wait()
		}
		if t.Failed() && peer.diagnostic.Len() != 0 {
			t.Log("receiver diagnostics", peer.diagnostic.String())
		}
	})
	var event map[string]string
	if err := json.NewDecoder(out).Decode(&event); err != nil || event["operation"] != "route.receive" || event["phase"] != "listening" {
		t.Fatal("receiver did not listen", err, event, peer.diagnostic.String())
	}
	return peer
}

func admissionLocalConsoleResult(t *testing.T, binary, operation string, config any) (func(any) processfixture.AdmissionReply, func() error) {
	t.Helper()
	return processfixture.OpenAdmissionConsoleResult(t, binary, operation, processfixture.WriteConfig(t, config))
}

func admissionLocalConsoleInterrupt(t *testing.T, binary, operation string, config any) (func(any) processfixture.AdmissionReply, func() error, func() error) {
	t.Helper()
	return processfixture.OpenAdmissionConsoleWithInterrupt(t, binary, operation, processfixture.WriteConfig(t, config))
}
