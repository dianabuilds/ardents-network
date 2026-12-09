//go:build linux && amd64

package durable

import (
	"bufio"
	"bytes"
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
)

// Process-crash evidence for the retained opening on the selected Linux amd64
// filesystem, not power loss. A real SIGKILL stops the owner while it commits;
// which entry that leaves depends on timing, so every assertion holds for
// whatever remains. Odd kills stop the owner the moment its staging appears
// and kill it once it is verified to hold that staging; even kills land after
// a random delay inside the committing loop.

const (
	retainedCrashRoot  = "ARDENTS_STATE_CRASH_ROOT"
	retainedCrashMode  = "ARDENTS_STATE_CRASH_MODE"
	retainedHolderRoot = "ARDENTS_STATE_HOLDER_ROOT"

	// A large Epoch keeps most of an Epoch commit inside its staging window,
	// and fewer than the generation bound of them fit into one kill window.
	retainedCrashEpoch = 8 << 20
	retainedCrashNames = 47
)

func TestRetainedOpenRecoversAfterSIGKILLMidCommit(t *testing.T) {
	if root := os.Getenv(retainedCrashRoot); root != "" {
		retainedCrashOwner(root, os.Getenv(retainedCrashMode))
		return
	}
	limits := retainedCrashLimits()
	rng := rand.New(rand.NewSource(0x5eed))
	kills, rootsWithLeftover := 0, 0
	targeted, insideStaging := 0, 0
	kinds := map[string]int{}
	for _, mode := range []string{"epoch", "control"} {
		for attempt := range 8 {
			directory := t.TempDir()
			root := filepath.Join(directory, "state")
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			owner := startRetainedCrashProcess(t, "TestRetainedOpenRecoversAfterSIGKILLMidCommit",
				[]string{retainedCrashRoot + "=" + root, retainedCrashMode + "=" + mode}, mode)
			if attempt%2 != 0 {
				targeted++
				if owner.killInsideStaging(root) {
					insideStaging++
				}
			} else {
				time.Sleep(time.Duration(1+rng.Intn(24)) * time.Millisecond)
				owner.kill()
			}
			kills++
			found := interruptedStagingBelow(root)
			if len(found) != 0 {
				rootsWithLeftover++
				for _, entry := range found {
					kinds[stagingKind(entry)]++
				}
			}
			// The repair reader reads the committed history below whatever the
			// kill left, removes none of it and needs no full Open first.
			reader, err := OpenRetainedReader(root, limits)
			if err != nil {
				t.Fatalf("%s kill %d: leftovers %v | repair reader below crash-left staging: %v", mode, attempt, found, err)
			}
			if _, _, err := reader.ReadState(); err != nil {
				t.Fatalf("%s kill %d: leftovers %v | repair reader State below crash-left staging: %v", mode, attempt, found, err)
			}
			if _, _, err := reader.ReadControl(); err != nil {
				t.Fatalf("%s kill %d: leftovers %v | repair reader control below crash-left staging: %v", mode, attempt, found, err)
			}
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			if remaining := interruptedStagingBelow(root); !slices.Equal(remaining, found) {
				t.Fatalf("%s kill %d: repair reader changed the crash-left staging %v to %v", mode, attempt, found, remaining)
			}
			retained, err := OpenRetained(root, limits)
			if err != nil {
				t.Fatalf("%s kill %d: leftovers %v | retained open: %v", mode, attempt, found, err)
			}
			current, generations, err := retained.LoadState()
			if err != nil {
				t.Fatalf("%s kill %d: leftovers %v | retained LoadState: %v", mode, attempt, found, err)
			}
			if _, _, err := retained.LoadControl(); err != nil {
				t.Fatalf("%s kill %d: leftovers %v | retained LoadControl: %v", mode, attempt, found, err)
			}
			if remaining := interruptedStagingBelow(root); len(remaining) != 0 {
				t.Fatalf("%s kill %d: retained open left its interrupted staging %v behind", mode, attempt, remaining)
			}
			successor := fmt.Sprintf("%064x", 1_000_000+attempt)
			if err := retained.CommitState(Generation{Name: successor, Epoch: []byte("after crash"), Activate: true}); err != nil {
				t.Fatalf("%s kill %d: leftovers %v | commit Epoch generation after crash: %v", mode, attempt, found, err)
			}
			if err := retained.CommitControl(fmt.Sprintf("%064x", 2_000_000+attempt), []byte("after crash")); err != nil {
				t.Fatalf("%s kill %d: leftovers %v | commit control generation after crash: %v", mode, attempt, found, err)
			}
			if err := retained.Close(); err != nil {
				t.Fatal(err)
			}
			// The repair reader admitted the staging before the retained opening
			// removed it, so no full Open is needed.
			reader, err = OpenRetainedReader(root, limits)
			if err != nil {
				t.Fatalf("%s kill %d: leftovers %v | retained reader after retained open: %v", mode, attempt, found, err)
			}
			if _, _, err := reader.ReadState(); err != nil {
				t.Fatalf("%s kill %d: retained reader LoadState: %v", mode, attempt, err)
			}
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			// The full opening agrees with what the retained one left behind.
			full, err := Open(root, limits)
			if err != nil {
				t.Fatalf("%s kill %d: full open after retained recovery: %v", mode, attempt, err)
			}
			if name, values, err := full.LoadState(); err != nil || name != successor || len(values) != len(generations)+1 {
				t.Fatalf("%s kill %d: full open reads current=%q count=%d err=%v; retained read current=%q count=%d", mode, attempt, name, len(values), err, current, len(generations))
			}
			if _, raw, err := full.LoadControl(); err != nil || !bytes.Equal(raw, []byte("after crash")) {
				t.Fatalf("%s kill %d: full open reads control %q err=%v", mode, attempt, raw, err)
			}
			if err := full.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(directory); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("SIGKILL during %d commit loops: %d roots kept a staging entry, kinds %v; %d of %d targeted kills landed inside a transaction",
		kills, rootsWithLeftover, kinds, insideStaging, targeted)
	if rootsWithLeftover == 0 {
		t.Fatal("no kill left staging behind, so recovery after a crash was not exercised")
	}
}

func TestRetainedOpenLeavesStagingOfALiveHolderProcess(t *testing.T) {
	if root := os.Getenv(retainedHolderRoot); root != "" {
		retainedLeaseHolder(root)
		return
	}
	path, _, _, generation := retainedTestHistory(t)
	live := filepath.Join(path, "generations", ".stage-live")
	holder := startRetainedCrashProcess(t, "TestRetainedOpenLeavesStagingOfALiveHolderProcess", []string{retainedHolderRoot + "=" + path}, "holder")
	if retained, err := OpenRetained(path, testLimits()); err == nil {
		_ = retained.Close()
		t.Fatal("retained open pruned the staging of a live holder process")
	}
	if raw, err := os.ReadFile(filepath.Join(live, "epoch.bin")); err != nil || string(raw) != "being written" {
		t.Fatalf("live staging of the holder process was removed: %q, %v", raw, err)
	}
	// Once its holder is dead the same staging is interrupted, not live.
	holder.kill()
	retained, err := OpenRetained(path, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer retained.Close()
	if _, err := os.Lstat(live); !os.IsNotExist(err) {
		t.Fatalf("staging of the killed holder survived: %v", err)
	}
	if current, _, err := retained.LoadState(); err != nil || current != generation.Name {
		t.Fatalf("State after the holder ended: current=%q err=%v", current, err)
	}
}

func retainedCrashLimits() Limits {
	return Limits{EpochBytes: 4 * retainedCrashEpoch, RecordBytes: 32 << 10, ClosedProfileBytes: 64 << 10}
}

// retainedCrashOwner commits until it is killed. READY follows its first
// durable control generation and, in Epoch mode, Epoch generation.
func retainedCrashOwner(root, mode string) {
	limits := retainedCrashLimits()
	owner, err := Open(root, limits)
	if err != nil {
		os.Exit(3)
	}
	first := fmt.Sprintf("%064x", 0)
	if err := owner.CommitControl(first, []byte("control-0")); err != nil {
		os.Exit(4)
	}
	if mode == "epoch" {
		if err := owner.CommitState(Generation{Name: first, Epoch: []byte("epoch-0"), Activate: true}); err != nil {
			os.Exit(5)
		}
	}
	fmt.Println("READY")
	for index := 1; ; index++ {
		// Later rounds re-commit the last generation, which keeps creating
		// staging without growing beyond the generation bound.
		bounded := min(index, retainedCrashNames)
		name := fmt.Sprintf("%064x", bounded)
		switch mode {
		case "control":
			err = owner.CommitControl(name, []byte(fmt.Sprintf("control-%d", bounded)))
		case "epoch":
			err = owner.CommitState(Generation{Name: name, Epoch: bytes.Repeat([]byte{byte(bounded)}, retainedCrashEpoch), Activate: true})
		default:
			os.Exit(6)
		}
		if err != nil {
			os.Exit(7)
		}
	}
}

// retainedLeaseHolder holds the retained lease above a staging directory of
// its own, as a commit in progress leaves one, until it is killed.
func retainedLeaseHolder(root string) {
	holder, err := OpenRetained(root, testLimits())
	if err != nil {
		os.Exit(3)
	}
	defer holder.Close()
	live := filepath.Join(root, "generations", ".stage-live")
	if err := os.Mkdir(live, 0o700); err != nil {
		os.Exit(4)
	}
	if err := os.WriteFile(filepath.Join(live, "epoch.bin"), []byte("being written"), 0o600); err != nil {
		os.Exit(5)
	}
	fmt.Println("READY")
	time.Sleep(time.Hour)
	os.Exit(6)
}

type retainedCrashProcess struct {
	t    *testing.T
	mode string
	cmd  *exec.Cmd
}

// startRetainedCrashProcess starts this test binary as one owner process and
// returns once the owner reports READY. The owner is killed and reaped by
// kill, or at the end of the test.
func startRetainedCrashProcess(t *testing.T, run string, environment []string, mode string) *retainedCrashProcess {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+run+"$")
	cmd.Env = append(os.Environ(), environment...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	process := &retainedCrashProcess{t: t, mode: mode, cmd: cmd}
	t.Cleanup(process.kill)
	for {
		line, readErr := bufio.NewReader(stdout).ReadString('\n')
		if readErr != nil {
			t.Fatalf("%s process exited before readiness: %v", mode, readErr)
		}
		if strings.TrimSpace(line) == "READY" {
			break
		}
	}
	return process
}

// kill stops and reaps the owner. Repeated calls keep the first result.
func (process *retainedCrashProcess) kill() {
	if process.cmd.ProcessState != nil {
		return
	}
	// A killed owner reports its signal through Wait and nothing else.
	if err := process.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		process.t.Errorf("kill %s process: %v", process.mode, err)
	}
	_ = process.cmd.Wait()
}

// killInsideStaging stops the owner the moment its staging appears and kills
// it once the stopped owner is verified to hold that staging. A stop that took
// effect after its commit had completed is resumed. The result reports whether
// the kill landed inside a transaction; after the deadline the owner is killed
// wherever it is.
func (process *retainedCrashProcess) killInsideStaging(root string) bool {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for time.Now().Before(deadline) && len(interruptedStagingBelow(root)) == 0 {
			runtime.Gosched()
		}
		if err := process.cmd.Process.Signal(syscall.SIGSTOP); err != nil {
			process.t.Fatalf("stop %s process: %v", process.mode, err)
		}
		// A reported stop leaves the owner stopped and waitable for the reaping
		// Wait of kill.
		var status syscall.WaitStatus
		if _, err := syscall.Wait4(process.cmd.Process.Pid, &status, syscall.WUNTRACED, nil); err != nil {
			process.t.Fatalf("await stopped %s process: %v", process.mode, err)
		}
		if !status.Stopped() {
			// The exit status is consumed, so kill has nothing left to reap.
			process.cmd.ProcessState = &os.ProcessState{}
			process.t.Fatalf("%s process ended with status %v before it could be stopped", process.mode, status)
		}
		if len(interruptedStagingBelow(root)) != 0 {
			process.kill()
			return true
		}
		if err := process.cmd.Process.Signal(syscall.SIGCONT); err != nil {
			process.t.Fatalf("resume %s process: %v", process.mode, err)
		}
	}
	process.kill()
	return false
}

// interruptedStagingBelow lists the staging entries below a root.
func interruptedStagingBelow(root string) []string {
	var found []string
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".stage-") || strings.HasPrefix(name, ".current-") || strings.HasPrefix(name, ".closed-profile-") {
			relative, _ := filepath.Rel(root, path)
			found = append(found, filepath.ToSlash(relative))
		}
		return nil
	})
	slices.Sort(found)
	return found
}

func stagingKind(relative string) string {
	for _, kind := range []string{"generations/.stage-", "distribution/generations/.stage-", "distribution/.current-", ".current-", ".closed-profile-"} {
		if strings.HasPrefix(relative, kind) {
			return kind + "*"
		}
	}
	return relative
}
