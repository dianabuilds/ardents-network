//go:build linux

package worker

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func connectLifetime(ctx context.Context, addr lifetimeAddress, monitorUID, monitorGID uint32) (*net.UnixConn, error) {
	path := filepath.Join(addr.directory, "control")
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		info, err := os.Lstat(path)
		if err == nil {
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok || info.Mode().Type() != os.ModeSocket || stat.Uid != monitorUID || stat.Gid != monitorGID {
				return nil, errLifetime
			}
			// ListenUnix publishes the path before ServeLifetime changes
			// its mode. Only the expected socket may still be getting ready.
			if info.Mode().Perm() == lifetimeSocketMode {
				raw, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
				if err == nil {
					conn, ok := raw.(*net.UnixConn)
					if !ok {
						return nil, errors.Join(errLifetime, raw.Close())
					}
					return conn, nil
				}
				if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ECONNREFUSED) {
					return nil, err
				}
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func retainLifetime(ctx context.Context, instance Instance) (*net.UnixConn, error) {
	addr, ok := workerLifetime(instance.Name, instance.Role)
	if !ok || addr.pid != uint32(os.Getpid()) || addr.uid != uint32(os.Geteuid()) {
		return nil, errLifetime
	}
	endpointUID, monitorUID, monitorGID, err := lifetimeAccounts()
	if err != nil || endpointUID != addr.uid || monitorUID == instance.UID {
		return nil, errLifetime
	}
	// Connecting starts the monitor's independent checks. We retain the
	// connection only when its kernel peer and both manager invocations match.
	conn, err := connectLifetime(ctx, addr, monitorUID, monitorGID)
	if err != nil {
		return nil, err
	}
	accepted := false
	defer func() {
		if !accepted {
			_ = conn.Close()
		}
	}()
	unit, svc, err := readFixedUnitProperties(ctx, addr.unit, "Service", managerCall)
	var invocation [16]byte
	if err != nil {
		return nil, err
	}
	if !unit.exact("Id", "s", addr.unit) || !unit.exact("LoadState", "s", "loaded") || !unit.exact("ActiveState", "s", "active") || !unit.exact("SubState", "s", "running") ||
		!unit.exact("FragmentPath", "s", "/etc/systemd/system/ardents-"+instance.Role+"-lifetime@.service") || !unit.exact("DropInPaths", "as", []string{}) ||
		!unit.exact("StopWhenUnneeded", "b", true) || !unitDependencyList(unit, "BindsTo", addr.worker) || !unitDependencyList(unit, "BoundBy", addr.worker) ||
		!unitDependencyList(unit, "PartOf", addr.worker) || !decodeInvocation(unit["InvocationID"], &invocation) {
		return nil, errors.New("worker lifetime unit binding differs")
	}
	if !svc.exact("User", "s", lifetimeAccount) || !svc.exact("Group", "s", lifetimeAccount) || !svc.exact("NoNewPrivileges", "b", true) ||
		!svc.exact("CapabilityBoundingSet", "t", uint64(0)) || !svc.exact("AmbientCapabilities", "t", uint64(0)) || !svc.exact("Restart", "s", "no") {
		return nil, errors.New("worker lifetime service identity differs")
	}
	peer, err := lifetimePeer(conn)
	if err != nil || peer.Pid <= 0 || peer.Uid != monitorUID || peer.Gid != monitorGID || !svc.exact("MainPID", "u", uint32(peer.Pid)) {
		return nil, errLifetime
	}
	if err := verifyServiceExec(svc, lifetimeProgram, []string{lifetimeProgram, instance.Role, addr.instance}, uint32(peer.Pid)); err != nil {
		return nil, err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return nil, errLifetime
	}
	if err := conn.SetReadDeadline(deadline); err != nil {
		return nil, err
	}
	var proof [32]byte
	if _, err := io.ReadFull(conn, proof[:]); err != nil || !bytes.Equal(proof[:16], invocation[:]) || !bytes.Equal(proof[16:], instance.Invocation[:]) {
		return nil, errLifetime
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		return nil, err
	}
	accepted = true
	return conn, nil
}
