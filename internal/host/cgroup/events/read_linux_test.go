package events

import (
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
)

// The pinned file can be deactivated between a successful read and the
// EOF probe. A second seek must consult that very same open description.
type retiringEvents struct {
	body        string
	end, rewind error
	seeks       int
}

func (p *retiringEvents) Seek(offset int64, whence int) (int64, error) {
	p.seeks++
	if offset != 0 || whence != io.SeekStart {
		return 0, syscall.EINVAL
	}
	if p.seeks == 1 {
		return 0, nil
	}
	return 0, p.rewind
}
func (p *retiringEvents) Read(dst []byte) (int, error) {
	if p.body == "" {
		return 0, p.end
	}
	n := copy(dst, p.body)
	p.body = p.body[n:]
	return n, nil
}

func TestPinnedRemovalBetweenBodyAndEOF(t *testing.T) {
	gone := &os.PathError{Op: "read", Path: "cgroup.events", Err: syscall.ENODEV}
	const valid = "populated 0\nfrozen 0\n"
	for _, tc := range []struct {
		name, body  string
		end, rewind error
		removed     bool
	}{
		{"removed", valid, gone, syscall.ENODEV, true},
		{"formerly populated", "populated 1\n", gone, gone, true},
		{"still present", valid, gone, nil, false},
		{"rewind failure", valid, gone, syscall.EIO, false},
		{"mixed failure", valid, errors.Join(gone, syscall.EIO), gone, false},
		{"read failure", valid, syscall.EIO, gone, false},
		{"malformed", "populated x\n", gone, gone, false},
		{"duplicate", valid + valid, gone, gone, false},
		{"truncated", "populated 0", gone, gone, false},
		{"oversized", valid + strings.Repeat(" ", 1024), gone, gone, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := &retiringEvents{body: tc.body, end: tc.end, rewind: tc.rewind}
			removed, populated, err := readPinned(file)
			if removed != tc.removed || populated || (err == nil) != tc.removed || tc.removed && file.seeks != 2 {
				t.Fatalf("removed=%v populated=%v err=%v seeks=%d", removed, populated, err, file.seeks)
			}
		})
	}
}
