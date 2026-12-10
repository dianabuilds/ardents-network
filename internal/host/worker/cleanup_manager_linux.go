//go:build linux

package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

func sameCleanupInstance(instance Instance, unit, service properties) bool {
	var invocation [16]byte
	if !cgroupPath(instance.inv, instance.cleanupScope, instance.Name, instance.Role) || instance.PID == 0 ||
		!unit.exact("Id", "s", instance.Name) || !unit.exact("LoadState", "s", "loaded") ||
		!decodeInvocation(unit["InvocationID"], &invocation) || invocation != instance.Invocation {
		return false
	}
	pid, group := service["MainPID"], service["ControlGroup"]
	currentPID, pidErr := strconv.ParseUint(strings.TrimSpace(string(pid.Data)), 10, 32)
	var currentGroup string
	if pid.Type != "u" || group.Type != "s" || pidErr != nil || strings.TrimSpace(string(group.Data)) == "null" ||
		json.Unmarshal(group.Data, &currentGroup) != nil ||
		(currentPID != 0 && currentPID != uint64(instance.PID)) || (currentGroup != "" && currentGroup != instance.cleanupScope) {
		return false
	}
	return service.exact("Restart", "s", "no") && service.exact("KillMode", "s", "control-group") &&
		service.exact("Delegate", "b", false) && service.exact("TimeoutStopUSec", "t", uint64(2_000_000)) &&
		service.exact("ExecStop", "a(sasbttttuii)", []any{}) && service.exact("ExecStopPost", "a(sasbttttuii)", []any{})
}

func stopInstance(ctx context.Context, inv inventory, name, role string) error {
	if ctx == nil || ctx.Err() != nil || inv != streamInventory || !validUnit(inv, name, role) {
		return errors.New("document worker stop identity is invalid")
	}
	// systemctl waits for the manager's stop job by default. The fixed command
	// inherits the unprivileged Endpoint account; it cannot request a password,
	// accept a shell fragment, choose another operation or install authority.
	command := exec.CommandContext(ctx, "/usr/bin/systemctl", "--system", "--no-ask-password", "--no-pager", "stop", name)
	command.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	command.Stdout, command.Stderr = io.Discard, io.Discard
	if runOriginalCommand(command) != nil || ctx.Err() != nil {
		return errors.New("document worker system manager stop failed")
	}
	return nil
}
