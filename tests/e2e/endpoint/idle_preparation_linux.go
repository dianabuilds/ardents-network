//go:build linux && endpoint_pair_native && document_worker_installed

package endpoint

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	requestinput "github.com/dianabuilds/ardents-network/internal/domain/endpoint/plan"
	epochfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
)

// The non-root historical preparation process sees only the first signed Epoch.
// Its single clock injection is compiled exclusively into the qualification binary.
func prepareIdleJourney(t testing.TB, base string, plan requestinput.Headless, first epochfixture.ObservedEpoch, credential *syscall.Credential) {
	t.Helper()
	if first.Epoch.Number != 1 || time.Since(first.At) < 48*time.Hour {
		t.Fatal("missing pre-idle genesis")
	}
	// The installed Instance initialization writes its separate credential handover here.
	bootstrap := filepath.Join(base, "bootstrap")
	if err := os.Mkdir(bootstrap, 0755); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(os.Getenv("ARDENTS_JOURNEY_HISTORY_TEST"))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	path := filepath.Join(bootstrap, "prepare-history.test")
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0555)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		t.Fatal(copyErr, closeErr)
	}
	defer os.Remove(path)
	raw, err := json.Marshal(struct {
		Plan  requestinput.Headless
		First epochfixture.ObservedEpoch
	}{plan, first})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), path, "-test.run=^TestNativePreparePreIdleEndpointHistory$", "-test.v")
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: credential, Pdeathsig: syscall.SIGKILL}
	cmd.Stdin = bytes.NewReader(raw)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("historical Endpoint preparation: %v: %s", err, output)
	}
}
