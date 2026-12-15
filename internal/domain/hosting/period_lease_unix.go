//go:build linux || darwin

package hosting

import (
	"context"
	"errors"
	"os"
	"sync"
	"syscall"
	"time"
)

type hostingLease struct {
	file  *os.File
	leave func()
}

// A queue exists only while transactions on this directory are active.
// The key schedules local contenders. Only flock grants journal access.
type periodKey struct{ device, inode uint64 }
type periodQueue struct {
	turn  chan struct{}
	users int
}

var periodQueues = struct {
	sync.Mutex
	active map[periodKey]*periodQueue
}{active: make(map[periodKey]*periodQueue)}

func acquireTransactionLease(ctx context.Context, root *os.Root) (*hostingLease, error) {
	wait, cancel := context.WithTimeoutCause(ctx, time.Second, errLeaseWait)
	defer cancel()
	info, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, ErrUnavailable
	}
	key := periodKey{uint64(stat.Dev), uint64(stat.Ino)}
	periodQueues.Lock()
	q := periodQueues.active[key]
	if q == nil {
		q = &periodQueue{turn: make(chan struct{}, 1)}
		periodQueues.active[key] = q
	}
	q.users++
	periodQueues.Unlock()
	drop := func() {
		periodQueues.Lock()
		q.users--
		if q.users == 0 {
			delete(periodQueues.active, key)
		}
		periodQueues.Unlock()
	}
	select {
	case q.turn <- struct{}{}:
	case <-wait.Done():
		drop()
		if context.Cause(wait) == errLeaseWait {
			return nil, errLeaseWait
		}
		return nil, wait.Err()
	}
	leave := func() { <-q.turn; drop() }
	lease, err := acquireHostingLease(wait, root)
	if err != nil {
		leave()
		return nil, err
	}
	lease.leave = leave
	return lease, nil
}

func acquireHostingLease(ctx context.Context, root *os.Root) (*hostingLease, error) {
	return acquireHostingLeaseMode(ctx, root, syscall.LOCK_EX)
}

func acquireHostingLeaseMode(ctx context.Context, root *os.Root, mode int) (*hostingLease, error) {
	file, err := openHostingLease(root)
	if err != nil {
		return nil, err
	}
	wait, cancel := context.WithTimeoutCause(ctx, time.Second, errLeaseWait)
	defer cancel()
	retryDelay := time.Millisecond
	for {
		if err := wait.Err(); err != nil {
			closeErr := file.Close()
			if closeErr == nil && context.Cause(wait) == errLeaseWait {
				return nil, errLeaseWait
			}
			return nil, errors.Join(err, closeErr)
		}
		err := syscall.Flock(int(file.Fd()), mode|syscall.LOCK_NB)
		if err == nil {
			return &hostingLease{file: file}, nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EAGAIN {
			return nil, errors.Join(err, file.Close())
		}
		timer := time.NewTimer(retryDelay)
		select {
		case <-wait.Done():
			timer.Stop()
		case <-timer.C:
		}
		if retryDelay < 32*time.Millisecond {
			retryDelay *= 2
		}
	}
}

func openHostingLease(root *os.Root) (*os.File, error) {
	before, err := root.Lstat(periodLeaseFile)
	if err != nil || !before.Mode().IsRegular() {
		return nil, errors.New("hosting lock is unavailable")
	}
	file, err := root.OpenFile(periodLeaseFile, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return nil, errors.Join(errors.New("hosting lock changed"), file.Close())
	}
	return file, nil
}

func (lease *hostingLease) close() error {
	if lease.leave != nil {
		defer lease.leave()
	}
	return errors.Join(syscall.Flock(int(lease.file.Fd()), syscall.LOCK_UN), lease.file.Close())
}
