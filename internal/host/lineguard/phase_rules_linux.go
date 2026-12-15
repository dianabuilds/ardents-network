package lineguard

import (
	"encoding/binary"
	"syscall"
)

// The operator can consume three fixed transitions in the launcher's
// prepared netdev table. No caller selects a rule, verdict or interface.
type phaseStep uint8

const (
	activateWork phaseStep = iota
	activateTerminal
	revokeLine
)

func switchPhase(step phaseStep) error {
	var prior, next, chain string
	switch step {
	case activateWork:
		prior, next, chain = "fresh", "active", "closed"
	case activateTerminal:
		prior, next, chain = "active", "finishing", "blocked"
	case revokeLine:
		prior, next, chain = "finishing", "retired", "out"
	default:
		return errUnavailable
	}
	// Delete the exact predecessor and create its successor exclusively
	// in the same transaction that consumes the preinstalled blocking chain.
	marker := func(name string) []byte { return append(attribute(1, "line"), attribute(3, name)...) }
	batch := nfMessage(16, 1, 1, nil)
	batch = append(batch, nfMessage(0xa05, 5, 2, marker(prior))...)
	batch = append(batch, nfMessage(0xa03, 0x605, 3, marker(next))...)
	data := append(attribute(1, "line"), attribute(2, chain)...)
	batch = append(batch, nfMessage(0xa08, 5, 4, data)...)
	batch = append(batch, nfMessage(17, 1, 5, nil)...)
	fd, err := submit(batch)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	seen := uint8(0)
	for seen != 7 {
		replies, e := messages(fd)
		if e != nil {
			return e
		}
		for _, r := range replies {
			seq := r.Header.Seq
			if seq < 2 || seq > 4 || r.Header.Type != syscall.NLMSG_ERROR || len(r.Data) < 20 || binary.NativeEndian.Uint32(r.Data) != 0 || binary.NativeEndian.Uint32(r.Data[12:]) != seq ||
				binary.NativeEndian.Uint16(r.Data[8:]) != [3]uint16{0xa05, 0xa03, 0xa08}[seq-2] || seen&(1<<(seq-2)) != 0 {
				return errUnavailable
			}
			seen |= 1 << (seq - 2)
		}
	}
	return nil
}

func attribute(k uint16, name string) []byte {
	n := 5 + len(name)
	b := make([]byte, (n+3)&^3)
	binary.NativeEndian.PutUint16(b, uint16(n))
	binary.NativeEndian.PutUint16(b[2:], k)
	copy(b[4:], name)
	return b
}
func nfMessage(kind, flags uint16, seq uint32, body []byte) []byte {
	b := make([]byte, 20+len(body))
	binary.NativeEndian.PutUint32(b, uint32(len(b)))
	binary.NativeEndian.PutUint16(b[4:], kind)
	binary.NativeEndian.PutUint16(b[6:], flags)
	binary.NativeEndian.PutUint32(b[8:], seq)
	if kind == 16 || kind == 17 {
		b[19] = 10
	} else {
		b[16] = 5
	}
	copy(b[20:], body)
	return b
}

func submit(msg []byte) (int, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, syscall.NETLINK_NETFILTER)
	if err != nil {
		return -1, err
	}
	tv := syscall.Timeval{Sec: 2}
	if syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv) != nil ||
		syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_SNDTIMEO, &tv) != nil ||
		syscall.Sendto(fd, msg, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}) != nil {
		_ = syscall.Close(fd)
		return -1, errUnavailable
	}
	return fd, nil
}
func messages(fd int) ([]syscall.NetlinkMessage, error) {
	var b [65536]byte
	n, _, flags, addr, e := syscall.Recvmsg(fd, b[:], nil, 0)
	src, ok := addr.(*syscall.SockaddrNetlink)
	if e != nil || flags&syscall.MSG_TRUNC != 0 || !ok || src.Pid != 0 || src.Groups != 0 || n < 16 {
		return nil, errUnavailable
	}
	return syscall.ParseNetlinkMessage(b[:n])
}
