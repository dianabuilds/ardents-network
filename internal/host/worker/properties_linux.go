//go:build linux

package worker

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// verifyWorkerProperties is only one input to a qualified launch receipt.
// The caller must separately establish the pinned artifact, accepted socket's
// kernel credentials, live process/cgroup identity and joined cleanup owner.
func verifyPropertiesVersion(inv inventory, unit, service properties, name, role, cgroup string, pid uint32, version uint16) error {
	if version < 249 {
		return errors.New("worker manager version unavailable")
	}
	if !cgroupPath(inv, cgroup, name, role) || pid == 0 {
		return errors.New("document worker process binding is invalid")
	}
	if !workerUnitBindingVerified(inv, unit, service, name, role, cgroup) {
		return errors.New("document worker unit binding is unavailable")
	}
	dependencies := []string{"ardents-endpoint.service"}
	if inv == applicationInventory {
		lifetime, ok := workerLifetime(name, role)
		if !ok || !hasUnitDependency(unit, "After", lifetime.unit) {
			return errLifetime
		}
		dependencies = append(dependencies, lifetime.unit)
	}
	if !unitDependencyList(unit, "BindsTo", dependencies...) || !unitAfterEndpoint(unit) {
		return errors.New("document worker Endpoint lifetime binding is unavailable")
	}
	if !service.exact("Delegate", "b", false) || !unit.exact("DropInPaths", "as", []string{}) || !unit.exact("JoinsNamespaceOf", "as", []string{}) || !service.exact("MainPID", "u", pid) {
		return errors.New("document worker unit composition is unavailable")
	}
	for _, key := range []string{"DynamicUser", "NoNewPrivileges", "PrivateNetwork", "PrivateIPC", "PrivateDevices", "PrivateTmp",
		"ProtectControlGroups", "ProtectKernelTunables", "ProtectKernelModules", "ProtectKernelLogs", "RestrictSUIDSGID", "LockPersonality", "MemoryDenyWriteExecute"} {
		if !service.exact(key, "b", true) {
			return errors.New("document worker required hardening is unavailable")
		}
	}
	user := inv.user(role) + strings.TrimSuffix(strings.TrimPrefix(name, inv.prefix+"-"+role+"@"), ".service")
	for key, want := range map[string]string{"User": user, "Group": user, "RootDirectory": inv.root, "WorkingDirectory": "/",
		"ProtectSystem": "strict", "ProtectHome": "yes", "Restart": "no", "KillMode": "control-group",
		"StandardInput": "socket", "StandardOutput": "socket", "StandardError": "null", "NotifyAccess": "none",
		"RootImage": "", "NetworkNamespacePath": "", "IPCNamespacePath": "", "PAMName": ""} {
		if !service.exact(key, "s", want) {
			return errors.New("document worker required boundary is unavailable")
		}
	}
	for key, want := range map[string]uint64{"CapabilityBoundingSet": 0, "AmbientCapabilities": 0, "RestrictNamespaces": 0,
		"MemoryMax": 128 << 20, "TasksMax": 32, "LimitCORE": 0, "LimitCORESoft": 0, "TimeoutStopUSec": 2_000_000} {
		if !service.exact(key, "t", want) {
			return errors.New("document worker resource or privilege bound is unavailable")
		}
	}
	for key, signature := range map[string]string{"SupplementaryGroups": "as", "ReadWritePaths": "as", "BindPaths": "a(ssbt)",
		"BindReadOnlyPaths": "a(ssbt)",
		"EnvironmentFiles":  "a(sb)",
		"PassEnvironment":   "as", "ExecStartPre": "a(sasbttttuii)", "ExecStartPost": "a(sasbttttuii)",
		"ExecStop": "a(sasbttttuii)", "ExecStopPost": "a(sasbttttuii)", "ExecCondition": "a(sasbttttuii)", "ExecReload": "a(sasbttttuii)"} {
		if !service.exact(key, signature, []any{}) {
			return errors.New("document worker inherited resources are unavailable")
		}
	}
	if !noCredentialInputs(service, version) {
		return errors.New("document worker inherited resources are unavailable")
	}
	if !sliceVerified(inv, service) {
		return errors.New("document worker owner slice is unavailable")
	}
	if !service.exact("Environment", "as", []string{"GOMAXPROCS=2", "GOMEMLIMIT=96MiB"}) ||
		!service.exact("SystemCallArchitectures", "as", []string{"native"}) ||
		!service.exact("RestrictAddressFamilies", "(bas)", []any{true, []string{"AF_UNIX"}}) {
		return errors.New("document worker execution policy is unavailable")
	}
	if err := verifyExec(inv, service, role, pid); err != nil {
		return err
	}
	return verifySyscalls(service)
}

func sliceVerified(inv inventory, service properties) bool {
	return service.exact("Slice", "s", inv.slice)
}

func verifyExec(inv inventory, service properties, role string, pid uint32) error {
	program := "/" + inv.prefix
	return verifyServiceExec(service, program, []string{program, "worker-" + role}, pid)
}

func verifyServiceExec(service properties, executable string, argv []string, pid uint32) error {
	value, ok := service["ExecStartEx"]
	var entries [][]json.RawMessage
	if !ok || value.Type != "a(sasasttttuii)" || json.Unmarshal(value.Data, &entries) != nil || len(entries) != 1 || len(entries[0]) != 10 {
		return errors.New("document worker executable binding is unavailable")
	}
	parts := entries[0]
	var program string
	var arguments []string
	var observedPID uint32
	if json.Unmarshal(parts[0], &program) != nil || program != executable || json.Unmarshal(parts[1], &arguments) != nil ||
		!slices.Equal(arguments, argv) ||
		strings.TrimSpace(string(parts[2])) != "[]" || json.Unmarshal(parts[7], &observedPID) != nil || observedPID != pid {
		return errors.New("document worker executable binding is unavailable")
	}
	// A populated monotonic start observation excludes an unstarted template.
	started, err := strconv.ParseUint(string(parts[4]), 10, 64)
	if err != nil || started == 0 {
		return errors.New("document worker executable has not started")
	}
	return nil
}

func workerUnitBindingVerified(inv inventory, unit, service properties, name, role, cgroup string) bool {
	for key, want := range map[string]string{"Id": name, "LoadState": "loaded", "ActiveState": "active", "SubState": "running",
		"FragmentPath": "/etc/systemd/system/" + inv.prefix + "-" + role + "@.service", "ControlGroup": cgroup, "CollectMode": "inactive-or-failed"} {
		// ControlGroup is a Service property; Unit owns the remaining identity.
		properties := unit
		if key == "ControlGroup" {
			properties = service
		}
		if !properties.exact(key, "s", want) {
			return false
		}
	}
	return true
}

func verifySyscalls(service properties) error {
	value, ok := service["SystemCallFilter"]
	var parts []json.RawMessage
	var names []string
	if !ok || value.Type != "(bas)" || json.Unmarshal(value.Data, &parts) != nil || len(parts) != 2 ||
		strings.TrimSpace(string(parts[0])) != "false" || json.Unmarshal(parts[1], &names) != nil {
		return errors.New("document worker syscall policy is unavailable")
	}
	denied := make(map[string]bool, len(names))
	for _, name := range names {
		denied[name] = true
	}
	// The selected deny groups are checked after systemd expands them for the
	// native architecture. Merely finding a group name in a unit file is not
	// evidence of effective seccomp. Do not require foreign-architecture-only
	// syscalls: systemd 249 correctly omits s390 PCI calls from amd64 output.
	for _, name := range strings.Fields("add_key bpf chroot delete_module finit_module fsconfig fsmount fsopen fspick init_module io_uring_enter io_uring_register io_uring_setup ioperm iopl kexec_file_load kexec_load keyctl mount mount_setattr move_mount open_tree pciconfig_iobase pciconfig_read pciconfig_write perf_event_open pivot_root process_vm_readv process_vm_writev ptrace reboot request_key swapoff swapon umount umount2 userfaultfd") {
		if !denied[name] {
			return errors.New("document worker syscall denial is unavailable")
		}
	}
	return nil
}

func noCredentialInputs(service properties, version uint16) bool {
	for _, property := range []struct {
		name, signature string
		since           uint16
	}{
		{"LoadCredential", "a(ss)", 249}, {"SetCredential", "a(say)", 249},
		{"LoadCredentialEncrypted", "a(ss)", 250}, {"SetCredentialEncrypted", "a(say)", 250},
		{"ImportCredential", "as", 254},
	} {
		if _, present := service[property.name]; !present && version < property.since {
			continue
		}
		if !service.exact(property.name, property.signature, []any{}) {
			return false
		}
	}
	return true
}
