//go:build linux

package worker

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	cgroupevents "github.com/dianabuilds/ardents-network/internal/host/cgroup/events"
)

const cgroup2Magic = 0x63677270

// pinCgroup retains the kernel events object of the observed unit.
// A later pathname lookup cannot substitute another invocation's cgroup.
// This is cleanup ownership, not evidence authorizing a Principal or Grant.
func pinCgroup(instance Instance) (*os.File, error) {
	if !cgroupPath(instance.inv, instance.cleanupScope, instance.Name, instance.Role) {
		return nil, errors.New("document worker cgroup identity is invalid")
	}
	return pinCgroupPath(instance.cleanupScope)
}

func pinCgroupPath(group string) (*os.File, error) {
	path := "/sys/fs/cgroup" + group
	before, err := installedPath(path, true)
	if err != nil {
		return nil, errors.New("document worker cgroup ownership is unavailable")
	}
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("document worker cgroup could not be pinned")
	}
	directory := os.NewFile(uintptr(fd), path)
	defer directory.Close()
	after, err := directory.Stat()
	var filesystem syscall.Statfs_t
	if err != nil || !os.SameFile(before, after) || syscall.Fstatfs(fd, &filesystem) != nil || filesystem.Type != cgroup2Magic {
		return nil, errors.New("document worker cgroup filesystem is unverified")
	}
	eventFD, err := syscall.Openat(fd, "cgroup.events", syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("document worker cgroup events are unavailable")
	}
	events := os.NewFile(uintptr(eventFD), "document worker cgroup.events")
	var eventStat syscall.Stat_t
	if syscall.Fstat(eventFD, &eventStat) != nil || eventStat.Mode&syscall.S_IFMT != syscall.S_IFREG || eventStat.Uid != 0 || eventStat.Mode&0022 != 0 {
		_ = events.Close()
		return nil, errors.New("document worker cgroup events ownership is unverified")
	}
	removed, _, err := cgroupevents.Read(events)
	if err != nil || removed {
		_ = events.Close()
		return nil, errors.New("document worker cgroup disappeared before pinning")
	}
	return events, nil
}

func cgroupPath(inv inventory, group, name, role string) bool {
	if !validUnit(inv, name, role) || len(group) > 4096 || !strings.HasSuffix(group, "/"+name) ||
		filepath.Clean(group) != group || strings.ContainsAny(group, "\x00\r\n") {
		return false
	}
	return strings.HasPrefix(group, inv.cgroupPrefix) && !strings.Contains(strings.TrimPrefix(group, inv.cgroupPrefix), "/")
}
