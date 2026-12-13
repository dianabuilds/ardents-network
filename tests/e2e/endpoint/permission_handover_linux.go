//go:build linux && (document_worker_installed || endpoint_launch_native)

package endpoint

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// GrantOriginalPermissions synchronizes the two responses with the original
// participant invocation and its reported acceptance of each role.
func GrantOriginalPermissions(t testing.TB, base, invocation string, uid, gid uint32, bound time.Duration, approve func(base, role string, request []byte) []byte) {
	t.Helper()
	for _, entry := range []struct{ role, directory string }{
		{"reader", "permission"},
		{"publisher", "publisher-permission"},
	} {
		waitPermissionEvent(t, invocation, "permission-pending", entry.role, bound)
		directory := filepath.Join(base, entry.directory)
		request, err := os.ReadFile(filepath.Join(directory, "request"))
		if err != nil {
			t.Fatalf("read original %s permission request: %v", entry.role, err)
		}
		response := approve(base, entry.role, request)
		if err := PublishPermissionResponse(t, filepath.Join(directory, "response"), response, uid, gid); err != nil {
			t.Fatal(err)
		}
		waitPermissionEvent(t, invocation, "permission-accepted", entry.role, bound)
	}
}

func waitPermissionEvent(t testing.TB, invocation, phase, role string, bound time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), bound)
	defer cancel()
	// Include existing entries and then follow the same invocation. Respawning
	// journalctl while the Endpoint starts competes with the launch being timed.
	command := exec.CommandContext(ctx, "journalctl", "--follow", "--lines=all", "--no-pager", "-o", "cat", "_SYSTEMD_INVOCATION_ID="+invocation)
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatalf("open original %s %s journal: %v", role, phase, err)
	}
	events := bufio.NewScanner(output)
	for events.Scan() {
		if hasPermissionEvent(events.Bytes(), phase, role) && ctx.Err() == nil {
			cancel()
			_ = command.Wait()
			return
		}
	}
	readErr := events.Err()
	cause := ctx.Err()
	cancel()
	waitErr := command.Wait()
	t.Fatalf("original %s %s journal ended before the event: context=%v read=%v process=%v", role, phase, cause, readErr, waitErr)
}
