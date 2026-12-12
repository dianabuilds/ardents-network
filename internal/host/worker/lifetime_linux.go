//go:build linux

package worker

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/dianabuilds/ardents-network/internal/host/process/account"
)

const lifetimeAccount = "ardents-worker-lifetime"
const lifetimeProgram = "/usr/lib/ardents/worker-lifetime"

var errLifetime = errors.New("worker lifetime binding unavailable")

type lifetimeAddress struct {
	worker, unit, directory, instance string
	pid, uid                          uint32
}

func workerLifetime(name, role string) (lifetimeAddress, bool) {
	pidText, uidText, ok := unitPeer(applicationInventory, name, role)
	if !ok {
		return lifetimeAddress{}, false
	}
	pid, _ := strconv.ParseUint(pidText, 10, 32)
	uid, _ := strconv.ParseUint(uidText, 10, 32)
	instance := strings.TrimSuffix(strings.TrimPrefix(name, applicationInventory.prefix+"-"+role+"@"), ".service")
	return lifetimeAddress{
		worker: name, instance: instance, unit: "ardents-" + role + "-lifetime@" + instance + ".service",
		directory: "/run/ardents-" + role + "-lifetime-" + instance, pid: uint32(pid), uid: uint32(uid),
	}, true
}

func lifetimePeer(conn *net.UnixConn) (*syscall.Ucred, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return nil, err
	}
	var peer *syscall.Ucred
	var readErr error
	err = raw.Control(func(fd uintptr) {
		peer, readErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	return peer, errors.Join(err, readErr)
}

func lifetimeAccounts() (endpointUID, monitorUID, monitorGID uint32, err error) {
	passwd, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return 0, 0, 0, err
	}
	group, err := os.ReadFile("/etc/group")
	if err != nil {
		return 0, 0, 0, err
	}
	e, _, ok := account.DedicatedIDs(passwd, group, "ardents-endpoint")
	if !ok {
		return 0, 0, 0, errLifetime
	}
	m, g, ok := account.DedicatedIDs(passwd, group, lifetimeAccount)
	if !ok || e == m {
		return 0, 0, 0, errLifetime
	}
	return e, m, g, nil
}

func unitDependencyList(unit properties, key string, expected ...string) bool {
	v := unit[key]
	var names []string
	if v.Type != "as" || json.Unmarshal(v.Data, &names) != nil || len(names) != len(expected) {
		return false
	}
	for _, name := range expected {
		if !slices.Contains(names, name) {
			return false
		}
	}
	return true
}

func hasUnitDependency(unit properties, key, name string) bool {
	v := unit[key]
	var names []string
	return v.Type == "as" && json.Unmarshal(v.Data, &names) == nil && slices.Contains(names, name)
}
