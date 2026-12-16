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
	return readPinned(events)
}

func deactivated(err error) bool {
	if path, ok := err.(*os.PathError); ok {
		err = path.Err
	}
	return err == syscall.ENODEV
}

func readPinned(events io.ReadSeeker) (removed, populated bool, resultErr error) {
	if _, err := events.Seek(0, io.SeekStart); err != nil {
		if deactivated(err) {
			return true, false, nil
		}
		return false, false, errors.New("cgroup observation could not rewind")
	}
	body, err := io.ReadAll(io.LimitReader(events, 1025))
	if deactivated(err) {
		if len(body) == 0 {
			return true, false, nil
		}
		// ReadAll performs a separate EOF probe. A complete prior observation
		// cannot authorize retirement. Require fresh ENODEV from the original
		// descriptor before discarding those now stale bytes.
		if body[len(body)-1] == '\n' {
			if _, parseErr := parsePopulation(body); parseErr == nil {
				if _, seekErr := events.Seek(0, io.SeekStart); deactivated(seekErr) {
					return true, false, nil
				}
			}
		}
	}
	if err != nil || len(body) > 1024 {
		return false, false, errors.New("cgroup observation is unavailable")
	}
	populated, err = parsePopulation(body)
	return false, populated, err
}
