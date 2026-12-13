//go:build linux

package worker

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

const lifetimeSocketMode = 0666

// ServeLifetime accepts one local Endpoint attachment for the manager-created
// activation. Its exit lets PID 1 stop only the worker bound to this service.
func ServeLifetime(ctx context.Context, role, instance string) error {
	addr, ok := workerLifetime("ardents-text-"+role+"@"+instance+".service", role)
	if !ok || ctx == nil || ctx.Err() != nil {
		return errLifetime
	}
	endpointUID, monitorUID, monitorGID, err := lifetimeAccounts()
	if err != nil || addr.uid != endpointUID || monitorUID != uint32(os.Geteuid()) || monitorGID != uint32(os.Getegid()) {
		return errLifetime
	}
	var invocation [16]byte
	id := os.Getenv("INVOCATION_ID")
	if len(id) != 32 {
		return errLifetime
	}
	n, err := hex.Decode(invocation[:], []byte(id))
	if err != nil || n != 16 || hex.EncodeToString(invocation[:]) != id || invocation == [16]byte{} {
		return errLifetime
	}
	socket := filepath.Join(addr.directory, "control")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	// The listener belongs to the monitor account. Kernel peer credentials
	// and Endpoint MainPID authenticate the caller before the first reply.
	if err := os.Chmod(socket, lifetimeSocketMode); err != nil {
		return err
	}
	if err := listener.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return err
		}
		peer, err := lifetimePeer(conn)
		if err != nil || peer.Pid <= 0 || uint32(peer.Pid) != addr.pid || peer.Uid != addr.uid {
			_ = conn.Close()
			continue
		}
		err = serveOriginalLifetime(ctx, addr, invocation, conn)
		return errors.Join(err, conn.Close())
	}
}

func serveOriginalLifetime(ctx context.Context, addr lifetimeAddress, invocation [16]byte, conn *net.UnixConn) error {
	// The manager supplied the original AF_UNIX activation's peer PID and UID.
	// Also require that PID to be its currently running Endpoint service main.
	unit, svc, err := readFixedUnitProperties(ctx, "ardents-endpoint.service", "Service", managerCall)
	if err != nil || !unit.exact("Id", "s", "ardents-endpoint.service") || !unit.exact("ActiveState", "s", "active") ||
		!svc.exact("MainPID", "u", addr.pid) || !svc.exact("User", "s", "ardents-endpoint") || !svc.exact("Group", "s", "ardents-endpoint") {
		return errLifetime
	}
	unit, err = interfaceProperties(ctx, liveUnitPath(addr.worker), "Unit", managerCall)
	var original [16]byte
	if err != nil || !unit.exact("Id", "s", addr.worker) || !unit.exact("LoadState", "s", "loaded") || !decodeInvocation(unit["InvocationID"], &original) || !unitDependencyList(unit, "BindsTo", "ardents-endpoint.service", addr.unit) {
		return errLifetime
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := conn.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	proof := append(invocation[:], original[:]...)
	if n, err := conn.Write(proof); err != nil || n != len(proof) {
		return errLifetime
	}
	var input [1]byte
	n, err := conn.Read(input[:])
	if n != 0 || err != io.EOF {
		return errLifetime
	}
	return nil
}
