package command

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	epochfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	"github.com/dianabuilds/ardents-network/tests/networkfixture"
)

func TestForwardingCancellationBeforeStateOpen(t *testing.T) {
	spec, _, _ := networkfixture.PrepareNetworkGenesis(t, t.TempDir())
	member := &spec.Nodes[1]
	endpoint, release := processfixture.ReserveCarrierAddress(t, "127.0.0.1", member.Carrier)
	member.Endpoint = endpoint
	bundle, err := epochfixture.BuildClosed(spec)
	if err != nil {
		t.Fatal(err)
	}
	clock, stopClock := networkfixture.StartObservedClock(t)
	defer stopClock()
	network := networkfixture.SeedNetworkState(t, spec.NetworkID, [32]byte(spec.Authority[32:]), bundle, clock)
	cert, key := processfixture.WriteNativeCredential(t, processfixture.RoleCertificate(t, member.PrivateKey))
	plan := map[string]any{
		"network": network, "node_id": member.NodeID, "process_profile": "ardents-forwarding-process-v1",
		"participation_root": filepath.Join(t.TempDir(), "participation"), "spend_root": t.TempDir(),
		"certificate": cert, "private_key": key, "retirement_wait_ms": 5000,
	}
	path := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(path, networkfixture.PlanJSON(t, plan), 0600); err != nil {
		t.Fatal(err)
	}
	release()

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, flag := range []string{"--config", "--retained-config"} {
		args := []string{flag, path}
		t.Run(flag+"/pre-canceled", func(t *testing.T) {
			before := stateContents(t, network.Root)
			events := watchStateMutations(t, network.Root, before)
			var out, diagnostic bytes.Buffer
			code := RunRole(canceled, "forwarding", args, &out, &diagnostic)
			mutations := events()
			equal := maps.Equal(before, stateContents(t, network.Root))
			t.Logf("code=%d State entries=%d contents equal=%t inotify=%v", code, len(before), equal, mutations)
			if code != 130 || len(mutations) != 0 || !equal {
				t.Fatalf("pre-canceled Forwarding changed startup outcome or State: stdout=%q stderr=%q", &out, &diagnostic)
			}
		})
		// The fresh launch prepares the other role histories. Both it and the
		// retained relaunch must reach the real listener with this same plan.
		t.Run(flag+"/live", func(t *testing.T) {
			events := watchStateMutations(t, network.Root, stateContents(t, network.Root))
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			out := &cancelOnForwardingReport{cancel: cancel}
			var diagnostic bytes.Buffer
			code := RunRole(ctx, "forwarding", args, out, &diagnostic)
			if code != 130 || !strings.Contains(out.String(), `"phase":"listening"`) || !strings.Contains(diagnostic.String(), `"outcome":"canceled"`) {
				t.Fatalf("live Forwarding did not listen and join: code=%d stdout=%q stderr=%q", code, out, &diagnostic)
			}
			mutations := events()
			t.Logf("listened and joined: code=%d inotify=%v", code, mutations)
			for path, mask := range mutations {
				const probe = syscall.IN_CREATE | syscall.IN_MODIFY | syscall.IN_CLOSE_WRITE | syscall.IN_DELETE
				if strings.HasPrefix(path, ".current-durability-") && mask&probe == probe {
					return
				}
			}
			t.Fatal("did not observe creation, write, writer close and deletion of the same durability probe")
		})
	}
	duplicatePin := network
	duplicatePin.Authorities = [][32]byte{network.Authorities[0], network.Authorities[0]}
	for field, value := range map[string]any{"network": duplicatePin, "process_profile": "invalid"} {
		t.Run("invalid-"+field, func(t *testing.T) {
			invalid := maps.Clone(plan)
			invalid[field] = value
			if err := os.WriteFile(path, networkfixture.PlanJSON(t, invalid), 0600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if code := RunRole(canceled, "forwarding", []string{"--config", path}, &out, &out); code != 2 {
				t.Fatalf("invalid Forwarding input under cancellation: code=%d, want 2", code)
			}
		})
	}
}

func TestIssuerCancellationBeforeStateOpen(t *testing.T) {
	base := t.TempDir()
	spec, _, _ := networkfixture.PrepareNetworkGenesis(t, base)
	bundle, err := epochfixture.BuildClosed(spec)
	if err != nil {
		t.Fatal(err)
	}
	clock, stopClock := networkfixture.StartObservedClock(t)
	defer stopClock()
	network := networkfixture.SeedNetworkState(t, spec.NetworkID, [32]byte(spec.Authority[32:]), bundle, clock)

	// Only the CLI declaration is exercised. Issuer startup requires separate
	// private roots, which this before-State test does not initialize.
	identifier := strings.Repeat("cd", 32)
	start, end := "2026-01-01T00:00:00Z", "2026-01-01T01:00:00Z"
	keys := make([]map[string]string, 0, 3)
	for _, class := range []string{"1", "2", "3"} {
		keys = append(keys, map[string]string{"window": start, "class": class, "spki": strings.Repeat("ab", 346)})
	}
	plan := map[string]any{
		"network": network, "node_id": spec.Nodes[0].NodeID, "process_profile": "ardents-issuer-process-v1",
		"participation_root": filepath.Join(base, "participation"), "spend_root": filepath.Join(base, "spend"),
		"hosting_root": filepath.Join(base, "hosting"), "certificate": filepath.Join(base, "cert.pem"),
		"private_key": filepath.Join(base, "key.pem"), "retirement_wait_ms": 5000,
		"issuance": map[string]any{
			"admission_root": filepath.Join(base, "admission"), "key_root": filepath.Join(base, "issuer-keys"),
			"result_root": filepath.Join(base, "results"),
			"admission_binding": map[string]any{
				"network": identifier, "issuer": identifier, "authority": identifier, "profile": identifier,
				"duty": "1", "start": start, "end": end, "keys": keys,
			},
			"key_binding": map[string]string{
				"network": identifier, "issuer": identifier, "signer": identifier, "start": start, "end": end,
			},
		},
	}
	run := func(t *testing.T, ctx context.Context, declaration map[string]any) (int, string) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "issuer.json")
		if err := os.WriteFile(path, networkfixture.PlanJSON(t, declaration), 0600); err != nil {
			t.Fatal(err)
		}
		var out, diag bytes.Buffer
		code := RunRole(ctx, "issuer", []string{"--config", path}, &out, &diag)
		return code, out.String() + diag.String()
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	t.Run("valid plan and pre-canceled caller", func(t *testing.T) {
		before := stateContents(t, network.Root)
		events := watchStateMutations(t, network.Root, before)
		code, output := run(t, ctx, plan)
		if mutations := events(); code != 130 || output != "" || len(mutations) != 0 || !maps.Equal(before, stateContents(t, network.Root)) {
			t.Fatalf("pre-canceled issuer: code=%d output=%q State events=%v", code, output, mutations)
		}
	})
	t.Run("invalid plan under cancellation", func(t *testing.T) {
		invalid := maps.Clone(plan)
		invalid["process_profile"] = "invalid"
		if code, output := run(t, ctx, invalid); code != 2 {
			t.Fatalf("invalid issuer plan: code=%d output=%q", code, output)
		}
	})
	t.Run("unavailable State without cancellation", func(t *testing.T) {
		missing := network
		missing.Root = filepath.Join(base, "missing-state")
		unavailable := maps.Clone(plan)
		unavailable["network"] = missing
		if code, output := run(t, t.Context(), unavailable); code != 1 || !strings.Contains(output, "state-unavailable") {
			t.Fatalf("unavailable State: code=%d output=%q", code, output)
		}
	})
}

type cancelOnForwardingReport struct {
	bytes.Buffer
	cancel context.CancelFunc
}

func (w *cancelOnForwardingReport) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	w.cancel()
	return n, err
}

type stateEntry struct {
	mode fs.FileMode
	hash [32]byte
}

func stateContents(t *testing.T, root string) map[string]stateEntry {
	t.Helper()
	entries := make(map[string]stateEntry)
	tree := os.DirFS(root)
	err := fs.WalkDir(tree, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := stateEntry{mode: info.Mode()}
		if !d.IsDir() {
			raw, err := fs.ReadFile(tree, path)
			if err != nil {
				return err
			}
			entry.hash = sha256.Sum256(raw)
		}
		entries[path] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// Install the watches before dispatch. The synchronous command has joined
// before the nonblocking drain, so an empty queue needs no polling timeout.
func watchStateMutations(t *testing.T, root string, entries map[string]stateEntry) func() map[string]uint32 {
	t.Helper()
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(fd) })
	dirs := make(map[int32]string)
	const mask = syscall.IN_MODIFY | syscall.IN_CLOSE_WRITE | syscall.IN_CREATE | syscall.IN_DELETE |
		syscall.IN_ATTRIB | syscall.IN_MOVE | syscall.IN_MOVE_SELF | syscall.IN_DELETE_SELF
	for path, entry := range entries {
		if entry.mode.IsDir() {
			wd, err := syscall.InotifyAddWatch(fd, filepath.Join(root, path), mask)
			if err != nil {
				t.Fatal(err)
			}
			dirs[int32(wd)] = path
		}
	}
	return func() map[string]uint32 {
		t.Helper()
		mutations := make(map[string]uint32)
		var buf [4096]byte
		for {
			n, err := syscall.Read(fd, buf[:])
			if err == syscall.EINTR {
				continue
			}
			if err == syscall.EAGAIN {
				return mutations
			}
			if err != nil || n == 0 {
				t.Fatalf("read inotify events: n=%d err=%v", n, err)
			}
			batch := bytes.NewBuffer(buf[:n])
			for batch.Len() > 0 {
				var event syscall.InotifyEvent
				if err := binary.Read(batch, binary.NativeEndian, &event); err != nil {
					t.Fatal(err)
				}
				dir, ok := dirs[event.Wd]
				if !ok || event.Mask&syscall.IN_IGNORED != 0 || event.Len > uint32(batch.Len()) {
					t.Fatalf("lost inotify watch or incomplete event: %+v", event)
				}
				name := string(bytes.TrimRight(batch.Next(int(event.Len)), "\x00"))
				mutations[filepath.Join(dir, name)] |= event.Mask
			}
		}
	}
}
