package lineguard

import (
	"context"
	"os"
	"sync"
	"syscall"
)

// WatchStop consumes an inherited, initially empty read pipe. The operator
// reads the single readiness line before handing off the pipe. Its only
// subsequent event is revocation. The pipe confers no positive authority.
func WatchStop(parent context.Context) (context.Context, func(), error) {
	return watch(parent, 3)
}

func watch(parent context.Context, fd int) (context.Context, func(), error) {
	if parent == nil || parent.Err() != nil {
		return nil, nil, errUnavailable
	}
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFIFO {
		return nil, nil, errUnavailable
	}
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFL, 0)
	if errno != 0 || flags&syscall.O_ACCMODE != syscall.O_RDONLY {
		return nil, nil, errUnavailable
	}
	syscall.CloseOnExec(fd)
	if syscall.SetNonblock(fd, true) != nil {
		return nil, nil, errUnavailable
	}
	var one [1]byte
	if _, err := syscall.Read(fd, one[:]); err != syscall.EAGAIN {
		_ = syscall.Close(fd)
		return nil, nil, errUnavailable
	}
	// Construct the File after enabling nonblocking mode so Close can wake
	// its poller immediately, including when the operator is still present.
	r := os.NewFile(uintptr(fd), "line stop")
	if r == nil {
		return nil, nil, errUnavailable
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = r.Read(one[:])
		cancel()
	}()
	stop := sync.OnceFunc(func() {
		cancel()
		_ = r.Close()
		<-done
	})
	return ctx, stop, nil
}
