package runner

import (
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Return the terminal error together with the last names, including on EOF.
type sampleListing struct {
	names    []string
	terminal error
	closes   int
}

func (d *sampleListing) Readdirnames(n int) ([]string, error) {
	if n <= 0 {
		return nil, syscall.EINVAL
	}
	if len(d.names) <= n {
		names := d.names
		d.names = nil
		return names, d.terminal
	}
	names := d.names[:n]
	d.names = d.names[n:]
	return names, nil
}

func (d *sampleListing) Close() error { d.closes++; return nil }

func sampleListings(t *testing.T, dirs map[string]*sampleListing) openSampleDirectory {
	t.Helper()
	t.Cleanup(func() {
		for path, d := range dirs {
			if d.closes != 1 {
				t.Errorf("%s closed %d times", path, d.closes)
			}
		}
	})
	return func(path string) (sampleDirectory, error) {
		if d := dirs[path]; d != nil {
			return d, nil
		}
		t.Fatalf("unexpected directory %s", path)
		return nil, os.ErrNotExist
	}
}

func groupStat(state string) []byte {
	return []byte("1 (test) " + state + " 0 1" + strings.Repeat(" 0", 14) + " 2 0 0 0 3")
}

func TestSampleGroupDirectoryErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		terminal error
	}{
		{"partial descriptors", io.EOF},
		{"process listing failed", syscall.EIO},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open := sampleListings(t, map[string]*sampleListing{
				"/proc":      {names: []string{"3", "2", "1"}, terminal: tc.terminal},
				"/proc/3/fd": {names: make([]string, 257), terminal: syscall.EIO},
				"/proc/1/fd": {names: make([]string, 131), terminal: io.EOF},
			})
			read := func(path string) ([]byte, error) {
				switch path {
				case "/proc/2/stat":
					return nil, os.ErrNotExist
				case "/proc/net/snmp":
					return nil, nil
				default:
					return groupStat("S"), nil
				}
			}
			s, err := sampleGroupFrom(1, time.Now(), read, open)
			if tc.terminal == syscall.EIO {
				if !errors.Is(err, syscall.EIO) {
					t.Fatalf("lost proc failure: %v", err)
				}
				return
			}
			if err != nil || s.Processes != 2 || s.Threads != 4 || s.FDs != 131 || s.RSSBytes != uint64(6*os.Getpagesize()) || len(s.Unavailable) == 0 || s.Unavailable[0] != "some_process_fds" {
				t.Fatalf("partial observation: %+v, %v", s, err)
			}
		})
	}
}

func TestSampleGroupZombieBound(t *testing.T) {
	for _, n := range []int{1024, 1025} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			names := make([]string, n)
			for i := range names {
				names[i] = strconv.Itoa(i + 1)
			}
			open := sampleListings(t, map[string]*sampleListing{"/proc": {names: names, terminal: io.EOF}})
			s, err := sampleGroupFrom(1, time.Now(), func(string) ([]byte, error) { return groupStat("Z"), nil }, open)
			if n == 1025 {
				if err == nil || err.Error() != "process observation bound exceeded" {
					t.Fatalf("bound: %v", err)
				}
			} else if err != nil || s.Processes != 0 || s.Threads != 0 || s.FDs != 0 || s.RSSBytes != 0 {
				t.Fatalf("zombies: %+v, %v", s, err)
			}
		})
	}
}
