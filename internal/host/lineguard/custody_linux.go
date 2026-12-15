package lineguard

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// The launcher binds the socket in this process before exec. The descriptor
// must never be duplicated into a transport or a child process.
func take() (io.Closer, error) {
	const fd = 3
	addr, err := syscall.Getsockname(fd)
	nl, ok := addr.(*syscall.SockaddrNetlink)
	if err != nil || !ok || nl.Pid != uint32(os.Getpid()) || nl.Groups != 0 {
		return nil, errUnavailable
	}
	syscall.CloseOnExec(fd)
	file := os.NewFile(fd, "line control")
	if file == nil {
		return nil, errUnavailable
	}
	proto, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_PROTOCOL)
	if err != nil || proto != syscall.NETLINK_NETFILTER || !isolated() || !confirmed(fd) {
		_ = file.Close()
		return nil, errUnavailable
	}
	return file, nil
}

// Require the prepared pair, its reciprocal indices, independent namespace,
// no administrative identity and no remaining network capabilities.
func isolated() bool { return unprivileged(false) && separatePair() }

func unprivileged(endpoint bool) bool {
	if os.Getuid() == 0 || os.Getuid() != os.Geteuid() || os.Getgid() == 0 || os.Getgid() != os.Getegid() {
		return false
	}
	groups, err := os.Getgroups()
	if err != nil || len(groups) != 0 && !(endpoint && len(groups) == 1 && groups[0] == os.Getgid()) {
		return false
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return false
	}
	for _, key := range []string{"CapPrm", "CapEff", "CapAmb", "CapInh"} {
		if !bytes.Contains(status, []byte("\n"+key+":\t0000000000000000\n")) {
			return false
		}
	}
	return true
}

func separateNamespace() bool {
	target, err := os.Readlink("/proc/self/fd/4")
	if err != nil || !strings.HasPrefix(target, "net:[") {
		return false
	}
	self, e := os.Stat("/proc/self/ns/net")
	initNS, f := os.Stat("/proc/self/fd/4")
	if e != nil || f != nil || os.SameFile(self, initNS) {
		return false
	}
	if syscall.Close(4) != nil {
		return false
	}
	return true
}
func separatePair() bool {
	if !separateNamespace() {
		return false
	}
	list, e := net.Interfaces()
	if e != nil || len(list) != 3 {
		return false
	}
	var pair []net.Interface
	for _, i := range list {
		if i.Flags&net.FlagUp == 0 {
			return false
		}
		if i.Flags&net.FlagLoopback == 0 {
			pair = append(pair, i)
		}
	}
	if len(pair) != 2 {
		return false
	}
	for j, i := range pair {
		dir := filepath.Join("/sys/class/net", i.Name)
		for key, want := range map[string]int{"ifindex": i.Index, "iflink": pair[1-j].Index} {
			b, e := os.ReadFile(filepath.Join(dir, key))
			if e != nil || strings.TrimSpace(string(b)) != strconv.Itoa(want) {
				return false
			}
		}
	}
	return true
}

// Consume exactly the four successful kernel acknowledgements of the
// launcher's single transaction. The trusted launcher is responsible for
// the rule bodies. A message from another process is never a receipt.
func confirmed(fd int) bool {
	var buf [8192]byte
	next := uint32(2)
	for next < 6 {
		n, _, flags, from, e := syscall.Recvmsg(fd, buf[:], nil, syscall.MSG_DONTWAIT)
		src, ok := from.(*syscall.SockaddrNetlink)
		if e != nil || n == 0 || flags&syscall.MSG_TRUNC != 0 || !ok || src.Pid != 0 || src.Groups != 0 {
			return false
		}
		b := buf[:n]
		for len(b) > 0 {
			if !ack(b, next) {
				return false
			}
			size := (int(binary.NativeEndian.Uint32(b)) + 3) &^ 3
			if size > len(b) {
				return false
			}
			b = b[size:]
			next++
		}
	}
	// Any trailing receipt indicates a different launch transaction.
	_, _, _, _, err := syscall.Recvmsg(fd, buf[:], nil, syscall.MSG_DONTWAIT)
	return next == 6 && err == syscall.EAGAIN
}

func ack(b []byte, seq uint32) bool {
	if len(b) < 36 || seq < 2 || seq > 5 {
		return false
	}
	order := binary.NativeEndian
	size := order.Uint32(b)
	// NEWCHAIN (claim), NEWTABLE (owned), NEWCHAIN (hook), NEWRULE.
	expected := [4]uint16{3, 0, 3, 6}
	return size >= 36 && size <= uint32(len(b)) && order.Uint16(b[4:]) == syscall.NLMSG_ERROR &&
		order.Uint32(b[8:]) == seq && order.Uint32(b[16:]) == 0 &&
		order.Uint16(b[24:]) == 0xa00+expected[seq-2] && order.Uint32(b[28:]) == seq
}
