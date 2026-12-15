package lineguard

import "syscall"

// TakePorts consumes launch descriptors in the isolated unprivileged owner.
// Check every slot before duplicating any descriptor or opening /proc.
func TakePorts(count int) (*Ports, error) {
	if count < 1 || count > 64 {
		return nil, errUnavailable
	}
	seen := make(map[uint64]bool)
	for fd := 3; fd < 6+count; fd++ {
		if fd == 4 {
			continue
		}
		var st syscall.Stat_t
		if syscall.Fstat(fd, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFSOCK || seen[st.Ino] {
			return nil, errUnavailable
		}
		seen[st.Ino] = true
	}
	var ns syscall.Stat_t
	if !isolated() || syscall.Stat("/proc/self/ns/net", &ns) != nil || ns.Ino == 0 {
		return nil, errUnavailable
	}
	p := &Ports{Namespace: ns.Ino}
	for fd := 3; fd < 6+count; fd++ {
		if fd == 4 {
			continue
		}
		c, err := packetChannel(fd)
		if err != nil {
			p.Close()
			return nil, err
		}
		switch fd {
		case 3:
			p.Operator = c
		case 5:
			p.Supervisor = c
		default:
			p.Consumers = append(p.Consumers, c)
		}
	}
	return p, nil
}
