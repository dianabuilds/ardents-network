package server

import (
	"context"
	"net"
	"os"
	"syscall"
	"time"
)

// After CloseInput the sole framing reader waits for full peer loss. A socket
// error or failure to observe the original peer also ends the input worker.
func waitForPeerHangup(ctx context.Context, local *net.UnixConn) {
	socket, err := local.SyscallConn()
	if err != nil {
		return
	}
	fd, err := syscall.EpollCreate1(syscall.EPOLL_CLOEXEC)
	if err != nil {
		return
	}
	// A nonblocking epoll descriptor can itself be watched by Go's poller.
	if err := syscall.SetNonblock(fd, true); err != nil {
		_ = syscall.Close(fd)
		return
	}
	watch := os.NewFile(uintptr(fd), "AAI4 peer hangup")
	defer watch.Close()

	var registerErr error
	err = socket.Control(func(original uintptr) {
		event := syscall.EpollEvent{Events: syscall.EPOLLHUP | syscall.EPOLLERR}
		registerErr = syscall.EpollCtl(fd, syscall.EPOLL_CTL_ADD, int(original), &event)
	})
	if err != nil || registerErr != nil {
		return
	}
	events, err := watch.SyscallConn()
	if err != nil {
		return
	}
	// Wake only this private watch on completion or shutdown. Join its
	// cancellation callback before releasing the descriptor.
	woken := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(woken)
		_ = watch.SetReadDeadline(time.Now())
	})
	defer func() {
		if !stop() {
			<-woken
		}
	}()
	_ = events.Read(func(pollFD uintptr) bool {
		var event [1]syscall.EpollEvent
		for {
			n, err := syscall.EpollWait(int(pollFD), event[:], 0)
			if err != syscall.EINTR {
				return n > 0 || err != nil
			}
		}
	})
}
