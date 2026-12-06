//go:build linux

package worker

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
)

var errEarlyWorkerByte = errors.New("unexpected worker byte before port handoff")

// AwaitHandoff is the sole reader of the initialized attachment until it
// returns. Canceling handoff interrupts the read. Only a quiet, still-open
// socket can then pass to the protocol reader.
func (attachment *Attachment) AwaitHandoff(handoff context.Context) error {
	if attachment == nil || attachment.connection == nil || attachment.pid == 0 || handoff == nil {
		return errors.New("document worker attachment is unavailable")
	}
	var interruptErr error
	interrupted := make(chan struct{})
	stop := context.AfterFunc(handoff, func() {
		defer close(interrupted)
		interruptErr = attachment.connection.SetReadDeadline(time.Now())
		if interruptErr != nil {
			_ = attachment.Close()
		}
	})
	var body [1]byte
	n, err := attachment.Read(body[:])
	interruptedRead := !stop()
	if interruptedRead {
		<-interrupted
	}
	if n > 0 {
		return errors.Join(errEarlyWorkerByte, err, interruptErr)
	}
	if interruptErr != nil || !interruptedRead || !errors.Is(err, os.ErrDeadlineExceeded) {
		return errors.Join(err, interruptErr)
	}
	if err := attachment.connection.SetReadDeadline(time.Time{}); err != nil {
		return err
	}
	return attachment.checkHandoff()
}

// A read deadline can win even when the peer has already closed or sent a
// byte. Take one nonblocking, credential-checked observation at the transfer
// boundary. Only EAGAIN hands the socket to the next reader.
func (attachment *Attachment) checkHandoff() error {
	raw, err := attachment.connection.SyscallConn()
	if err != nil {
		return err
	}
	var body [1]byte
	control := attachmentControlBuffer()
	var n, controlN, flags int
	var readErr error
	if err := raw.Control(func(fd uintptr) {
		for {
			n, controlN, flags, _, readErr = syscall.Recvmsg(int(fd), body[:], control, syscall.MSG_DONTWAIT|syscall.MSG_CMSG_CLOEXEC)
			if readErr != syscall.EINTR {
				break
			}
		}
	}); err != nil {
		return err
	}
	if readErr == syscall.EAGAIN {
		return nil
	}
	n, err = attachment.checkedRead(n, control[:controlN], flags, readErr)
	if n > 0 {
		return errors.Join(errEarlyWorkerByte, err)
	}
	return err
}
