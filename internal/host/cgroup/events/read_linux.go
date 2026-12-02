package events

import (
	"errors"
	"io"
	"os"
	"syscall"
)

// Read accepts ENODEV only on the already-pinned cgroup v2
// events object. kernfs deactivates this core file when its group is removed;
// unlike inode link counts, this survives path reuse without observing a new
// group. Seek also takes a kernfs active reference and can report ENODEV.
// Removal requires no live processes or child cgroups. Other seek/read errors
// and missing/unknown populated observations never mean successful cleanup.
func Read(events *os.File) (removed, populated bool, resultErr error) {
	if events == nil {
		return false, false, errors.New("cgroup pin is absent")
	}
	if _, err := events.Seek(0, io.SeekStart); err != nil {
		if errors.Is(err, syscall.ENODEV) {
			return true, false, nil
		}
		return false, false, errors.New("cgroup observation could not rewind")
	}
	body, err := io.ReadAll(io.LimitReader(events, 1025))
	if errors.Is(err, syscall.ENODEV) && len(body) == 0 {
		return true, false, nil
	}
	if err != nil || len(body) > 1024 {
		return false, false, errors.New("cgroup observation is unavailable")
	}
	populated, err = parsePopulation(body)
	return false, populated, err
}
