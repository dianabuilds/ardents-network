package lineguard

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"syscall"
	"time"
)

// The launcher creates a subordinate user namespace owning the private
// network namespace. Only NET_ADMIN can survive exec inside that boundary.
func operatorNamespace() (uint64, error) {
	if os.Getuid() == 0 || os.Getgid() == 0 || os.Getuid() != os.Geteuid() || os.Getgid() != os.Getegid() {
		return 0, errUnavailable
	}
	groups, e := os.Getgroups()
	if e != nil || len(groups) != 0 {
		return 0, errUnavailable
	}
	status, e := os.ReadFile("/proc/self/status")
	if e != nil || !bytes.Contains(status, []byte("\nNoNewPrivs:\t1\n")) {
		return 0, errUnavailable
	}
	for _, key := range []string{"CapEff", "CapInh", "CapPrm", "CapBnd", "CapAmb"} {
		if !bytes.Contains(status, []byte("\n"+key+":\t0000000000001000\n")) {
			return 0, errUnavailable
		}
	}
	var self, user syscall.Stat_t
	if syscall.Stat("/proc/self/ns/net", &self) != nil || syscall.Stat("/proc/self/ns/user", &user) != nil || !separatePair() {
		return 0, errUnavailable
	}
	// NS_GET_USERNS must identify our own namespace. NS_GET_PARENT cannot
	// establish containment for an unprivileged process, so compare with
	// the original user namespace descriptor supplied by the launcher.
	var original syscall.Stat_t
	target, e := os.Readlink("/proc/self/fd/6")
	if e != nil || len(target) < 7 || target[:6] != "user:[" || syscall.Fstat(6, &original) != nil || original.Ino == user.Ino {
		return 0, errUnavailable
	}
	_ = syscall.Close(6)
	f, e := os.Open("/proc/self/ns/net")
	if e != nil {
		return 0, errUnavailable
	}
	defer f.Close()
	owner, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), 0xb701, 0)
	if errno != 0 {
		return 0, errUnavailable
	}
	defer syscall.Close(int(owner))
	var ns syscall.Stat_t
	if syscall.Fstat(int(owner), &ns) != nil || ns.Ino != user.Ino || ns.Dev != user.Dev {
		return 0, errUnavailable
	}
	return self.Ino, nil
}

func packet(c net.Conn, b []byte) error {
	n, e := c.Write(b)
	if e != nil || n != len(b) {
		return errUnavailable
	}
	return nil
}
func receive(c net.Conn, b []byte) error {
	var buf [32]byte
	n, e := c.Read(buf[:])
	if e != nil || n != len(b) || n >= len(buf) {
		return errUnavailable
	}
	copy(b, buf[:n])
	return nil
}

// Operate consumes only pre-provisioned chains. A failed transition
// never restarts. Closing the control channel also fences the guard.
func Operate(ctx context.Context) error {
	ns, err := operatorNamespace()
	if err != nil || ctx == nil || ctx.Err() != nil {
		return errUnavailable
	}
	budget, err := packetChannel(3)
	if err != nil {
		return err
	}
	defer budget.Close()
	guard, err := packetChannel(5)
	if err != nil {
		return err
	}
	defer guard.Close()
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(done); _ = guard.Close(); _ = budget.Close() })
	defer func() {
		if !stop() {
			<-done
		}
	}()
	meters, e := lineMeters()
	if e != nil || meters[0].used != 0 || meters[1].used != 0 {
		return errUnavailable
	}
	// Only a fresh pair is supported. A consumed marker cannot be recreated.
	binding := [5]byte{1, 0, 0, 0, 1}
	if packet(budget, binding[:]) != nil {
		return errUnavailable
	}
	var req [29]byte
	if receive(budget, req[:]) != nil || [5]byte(req[:5]) != [5]byte{2, 0, 0, 0, 1} ||
		binary.BigEndian.Uint64(req[5:]) != ns || binary.BigEndian.Uint64(req[13:]) != meters[0].limit || binary.BigEndian.Uint64(req[21:]) != meters[1].limit {
		return errUnavailable
	}
	if ctx.Err() != nil || switchPhase(activateWork) != nil {
		return errUnavailable
	}
	ack := [5]byte{3, 0, 0, 0, 1}
	if packet(guard, binding[:]) != nil || packet(budget, ack[:]) != nil {
		return errUnavailable
	}
	var signal [5]byte
	if awaitPhase(guard, &signal, meters) != nil || signal != [5]byte{2, 0, 0, 0, 1} || ctx.Err() != nil || switchPhase(activateTerminal) != nil {
		return errUnavailable
	}
	frozen, e := lineMeters()
	if e != nil || frozen[0].limit != meters[0].limit || frozen[1].limit != meters[1].limit {
		return errUnavailable
	}
	var snapshot [13]byte
	snapshot[0], snapshot[4] = 7, 1
	binary.BigEndian.PutUint64(snapshot[5:], frozen[0].used)
	if packet(budget, snapshot[:]) != nil || packet(guard, ack[:]) != nil {
		return errUnavailable
	}
	if awaitPhase(budget, &signal, meters) != nil || signal != [5]byte{4, 0, 0, 0, 1} || ctx.Err() != nil || switchPhase(revokeLine) != nil {
		return errUnavailable
	}
	after, e := lineMeters()
	if e != nil || after[0] != frozen[0] || after[1].limit != meters[1].limit {
		return errUnavailable
	}
	// Obtain a fresh reply from the same live supervisor after the fence.
	if packet(guard, signal[:]) != nil || receive(guard, signal[:]) != nil || signal != [5]byte{5, 0, 0, 0, 1} {
		return errUnavailable
	}
	var proof [21]byte
	proof[0], proof[4] = 5, 1
	binary.BigEndian.PutUint64(proof[5:], after[0].used)
	binary.BigEndian.PutUint64(proof[13:], after[1].used)
	if packet(budget, proof[:]) != nil {
		return errUnavailable
	}
	if receive(budget, signal[:]) != nil || signal != [5]byte{6, 0, 0, 0, 1} {
		return errors.Join(errUnavailable, ctx.Err())
	}
	return packet(guard, signal[:])
}

// awaitPhase periodically checks the existing kernel meters while a peer
// is busy. A read timeout only triggers observation. It never confirms a
// phase, proves a join or changes the period deadline.
func awaitPhase(c net.Conn, signal *[5]byte, original [2]meter) error {
	for {
		if c.SetReadDeadline(time.Now().Add(250*time.Millisecond)) != nil {
			return errUnavailable
		}
		var buf [6]byte
		n, err := c.Read(buf[:])
		if err == nil && n == len(signal) {
			copy(signal[:], buf[:n])
			return c.SetReadDeadline(time.Time{})
		}
		if n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
			return errUnavailable
		}
		current, e := lineMeters()
		if e != nil || current[0].limit != original[0].limit || current[1].limit != original[1].limit {
			return errUnavailable
		}
	}
}
