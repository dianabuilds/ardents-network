//go:build linux && amd64

package state_test

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
)

// Process-crash evidence for the retained State opening on the selected Linux
// amd64 filesystem, not power loss. A real SIGKILL stops a child while it
// accepts signed Epochs through state.OpenRetained. The parent then opens the
// root the way an installed role does and accepts the successor of whatever
// became current. Odd kills stop the child the moment its staging appears and
// kill it once it is verified to hold that staging; even kills land after a
// random delay. Every assertion holds for whatever the kill left behind.

const retainedAcceptCrashRoot = "ARDENTS_STATE_ACCEPT_CRASH_ROOT"

func TestRetainedStateRecoversAfterSIGKILLMidAcceptance(t *testing.T) {
	if root := os.Getenv(retainedAcceptCrashRoot); root != "" {
		retainedAcceptingOwner(t, root)
		return
	}
	genesis := newFixture(t)
	chain := retainedFixtureChain(t, genesis, 40)
	rng := rand.New(rand.NewSource(0xc0ffee))
	kills, rootsWithLeftover := 0, 0
	targeted, insideStaging := 0, 0
	for attempt := range 8 {
		directory := t.TempDir()
		root := filepath.Join(directory, "state")
		if err := os.Mkdir(root, 0o700); err != nil {
			t.Fatal(err)
		}
		child := retainedCrashChild(t, "^TestRetainedStateRecoversAfterSIGKILLMidAcceptance$", []string{retainedAcceptCrashRoot + "=" + root})
		if attempt%2 != 0 {
			targeted++
			// Let the child pass the durability probe of its own opening, so
			// the targeted kill meets the commits of an acceptance.
			time.Sleep(time.Duration(1+rng.Intn(40)) * time.Millisecond)
			if child.killInsideStaging(root) {
				insideStaging++
			}
		} else {
			time.Sleep(time.Duration(1+rng.Intn(120)) * time.Millisecond)
			child.kill()
		}
		kills++
		found := retainedStateStaging(root)
		if len(found) != 0 {
			rootsWithLeftover++
		}
		owner, err := state.OpenRetained(fixtureConfig(genesis, root, time.Unix(genesis.now, 0)))
		if err != nil {
			t.Fatalf("kill %d: leftovers %v | retained open: %v", attempt, found, err)
		}
		view, err := owner.Current()
		if err != nil {
			t.Fatalf("kill %d: leftovers %v | retained Current: %v", attempt, found, err)
		}
		current := slices.IndexFunc(chain, func(value fixture) bool { return value.epochDigest == view.Digest })
		if current < 0 {
			t.Fatalf("kill %d: leftovers %v | current Epoch %x is outside the signed chain", attempt, found, view.Digest)
		}
		accepted := "the last Epoch of the chain was already current"
		if current+1 < len(chain) {
			successor := chain[current+1]
			if _, err := owner.AcceptEpoch(t.Context(), successor.epoch, successor.inputs, successor.materializations); err != nil {
				t.Fatalf("kill %d: leftovers %v | accepting Epoch %d after the crash: %v", attempt, found, current+2, err)
			}
			if view, err := owner.Current(); err != nil || view.Digest != successor.epochDigest {
				t.Fatalf("kill %d: Epoch %d was not current after its acceptance: %x err=%v", attempt, current+2, view.Digest, err)
			}
			accepted = fmt.Sprintf("Epoch %d", current+2)
		}
		if err := owner.Close(); err != nil {
			t.Fatal(err)
		}
		if remaining := retainedStateStaging(root); len(remaining) != 0 {
			t.Fatalf("kill %d: retained open left its interrupted staging %v behind", attempt, remaining)
		}
		t.Logf("kill %d: leftovers %v | Epoch %d current | accepted %s", attempt, found, current+1, accepted)
		if err := os.RemoveAll(directory); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("SIGKILL during %d accepting processes: %d roots kept a staging entry; %d of %d targeted kills landed inside a transaction",
		kills, rootsWithLeftover, insideStaging, targeted)
	if rootsWithLeftover == 0 {
		t.Fatal("no kill left staging behind, so recovery after a crash was not exercised")
	}
}

// retainedAcceptingOwner accepts the signed chain through the retained open
// until it is killed. READY follows its fresh acceptance of the first Epoch.
func retainedAcceptingOwner(t *testing.T, root string) {
	genesis := newFixture(t)
	chain := retainedFixtureChain(t, genesis, 40)
	cfg := fixtureConfig(genesis, root, time.Unix(genesis.now, 0))
	owner, err := state.OpenFresh(cfg)
	if err != nil {
		os.Exit(3)
	}
	if _, err := owner.AcceptEpoch(t.Context(), genesis.epoch, genesis.inputs, genesis.materializations); err != nil {
		os.Exit(4)
	}
	if err := owner.Close(); err != nil {
		os.Exit(5)
	}
	fmt.Println("READY")
	owner, err = state.OpenRetained(cfg)
	if err != nil {
		os.Exit(6)
	}
	for _, next := range chain[1:] {
		if _, err := owner.AcceptEpoch(t.Context(), next.epoch, next.inputs, next.materializations); err != nil {
			os.Exit(7)
		}
	}
	time.Sleep(time.Hour)
	os.Exit(8)
}

// retainedFixtureChain continues a genesis with signed successor Epochs. The
// fixtures are deterministic, so a child process rebuilds the same chain. The
// chain stays below the generation bound of one State root.
func retainedFixtureChain(t *testing.T, genesis fixture, count int) []fixture {
	t.Helper()
	chain := []fixture{genesis}
	now := time.Unix(fixtureNow, 0).UTC()
	for index := 1; index <= count; index++ {
		previous := chain[len(chain)-1]
		chain = append(chain, buildFixtureEpoch(t, previous, uint64(1+index), previous.epochDigest,
			sha256.Sum256([]byte(fmt.Sprintf("retained-chain-%d", index))), now.Add(-30*time.Second), now.Add(time.Hour)))
	}
	return chain
}

type retainedCrashOwner struct {
	t   *testing.T
	cmd *exec.Cmd
}

// retainedCrashChild starts this test binary as one accepting process and
// returns once it reports READY. The process is killed and reaped by kill, or
// at the end of the test.
func retainedCrashChild(t *testing.T, run string, environment []string) *retainedCrashOwner {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run="+run)
	cmd.Env = append(os.Environ(), environment...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	owner := &retainedCrashOwner{t: t, cmd: cmd}
	t.Cleanup(owner.kill)
	for {
		line, readErr := bufio.NewReader(stdout).ReadString('\n')
		if readErr != nil {
			t.Fatalf("accepting process exited before readiness: %v", readErr)
		}
		if strings.TrimSpace(line) == "READY" {
			break
		}
	}
	return owner
}

// kill stops and reaps the accepting process. Repeated calls keep the first
// result; a killed owner reports its signal through Wait and nothing else.
func (owner *retainedCrashOwner) kill() {
	if owner.cmd.ProcessState != nil {
		return
	}
	if err := owner.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		owner.t.Errorf("kill accepting process: %v", err)
	}
	_ = owner.cmd.Wait()
}

// killInsideStaging stops the accepting process the moment its staging appears
// and kills it once the stopped process is verified to hold that staging. A
// stop that took effect after its commit had completed is resumed. The result
// reports whether the kill landed inside a transaction; once the chain is
// accepted or three seconds pass, the process is killed wherever it is.
func (owner *retainedCrashOwner) killInsideStaging(root string) bool {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for time.Now().Before(deadline) && len(retainedStateStaging(root)) == 0 {
			runtime.Gosched()
		}
		if err := owner.cmd.Process.Signal(syscall.SIGSTOP); err != nil {
			owner.t.Fatalf("stop accepting process: %v", err)
		}
		// A reported stop leaves the process stopped and waitable for the
		// reaping Wait of kill.
		var status syscall.WaitStatus
		if _, err := syscall.Wait4(owner.cmd.Process.Pid, &status, syscall.WUNTRACED, nil); err != nil {
			owner.t.Fatalf("await stopped accepting process: %v", err)
		}
		if !status.Stopped() {
			// The exit status is consumed, so kill has nothing left to reap.
			owner.cmd.ProcessState = &os.ProcessState{}
			owner.t.Fatalf("accepting process ended with status %v before it could be stopped", status)
		}
		if len(retainedStateStaging(root)) != 0 {
			owner.kill()
			return true
		}
		if err := owner.cmd.Process.Signal(syscall.SIGCONT); err != nil {
			owner.t.Fatalf("resume accepting process: %v", err)
		}
	}
	owner.kill()
	return false
}
