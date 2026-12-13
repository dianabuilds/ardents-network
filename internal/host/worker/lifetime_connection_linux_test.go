//go:build linux

package worker

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLifetimeConnectionWaitsForReadySocketMode(t *testing.T) {
	addr := lifetimeAddress{directory: t.TempDir()}
	path := filepath.Join(addr.directory, "control")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Millisecond)
	defer cancel()
	conn, err := connectLifetime(ctx, addr, uid, gid)
	if conn != nil {
		_ = conn.Close()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("socket connected before the monitor finished setting its mode: %v", err)
	}
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	ready, cancelReady := context.WithTimeout(t.Context(), time.Second)
	defer cancelReady()
	conn, err = connectLifetime(ready, addr, uid, gid)
	if err != nil {
		t.Fatalf("ready socket refused: %v", err)
	}
	_ = conn.Close()
}
