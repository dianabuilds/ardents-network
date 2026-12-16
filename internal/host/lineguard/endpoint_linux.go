package lineguard

import (
	"net"
	"os"
	"strconv"
	"strings"
)

// EndpointPort consumes the trusted manager's two named launch descriptors.
// No activation is the ordinary profile. An incomplete activation is fatal.
func EndpointPort() (net.Conn, uint64, error) {
	pid, p := os.LookupEnv("LISTEN_PID")
	count, c := os.LookupEnv("LISTEN_FDS")
	names, n := os.LookupEnv("LISTEN_FDNAMES")
	if !p && !c && !n {
		return nil, 0, nil
	}
	work, err := endpointWork(pid, count, names)
	if err != nil || !unprivileged(true) || !separateNamespace() || !endpointPair() {
		return nil, 0, errUnavailable
	}
	conn, err := packetChannel(3)
	if err != nil {
		return nil, 0, err
	}
	return conn, work, nil
}

func endpointWork(pid, count, names string) (uint64, error) {
	const prefix = "ardents-line-"
	const suffix = ":ardents-origin"
	work, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(names, prefix), suffix), 10, 64)
	if err != nil || work == 0 || pid != strconv.Itoa(os.Getpid()) || count != "2" || names != prefix+strconv.FormatUint(work, 10)+suffix {
		return 0, errUnavailable
	}
	return work, nil
}

// The confined Endpoint has no netlink socket. Check the current network
// inventory and reciprocal sysfs pair without extending its address families.
func endpointPair() bool {
	raw, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return false
	}
	rows := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(rows) != 5 {
		return false
	}
	seen := map[string]bool{}
	for _, row := range rows[2:] {
		name, _, ok := strings.Cut(row, ":")
		name = strings.TrimSpace(name)
		if !ok || seen[name] || name != "lo" && name != "edge0" && name != "edge1" {
			return false
		}
		seen[name] = true
	}
	read := func(name, key string) int {
		b, e := os.ReadFile("/sys/class/net/" + name + "/" + key)
		if e != nil {
			return -1
		}
		v, e := strconv.ParseInt(strings.TrimSpace(string(b)), 0, 32)
		if e != nil {
			return -1
		}
		return int(v)
	}
	for name := range seen {
		flags := read(name, "flags")
		if flags < 0 || flags&1 == 0 || (flags&8 != 0) != (name == "lo") {
			return false
		}
	}
	a, b := read("edge0", "ifindex"), read("edge1", "ifindex")
	return a > 0 && b > 0 && a != b && read("edge0", "iflink") == b && read("edge1", "iflink") == a
}
