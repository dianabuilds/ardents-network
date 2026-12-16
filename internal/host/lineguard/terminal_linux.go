package lineguard

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
)

// HoldTerminal accepts one generation on fresh operator and owner channels.
// The operator alone can apply the pre-provisioned kernel transition.
func HoldTerminal(ctx context.Context, ready io.Writer) (err error) {
	if ctx == nil || ready == nil || ctx.Done() == nil || ctx.Err() != nil {
		return errUnavailable
	}
	lease, err := take()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lease.Close()) }()
	operator, err := packetChannel(0)
	if err != nil {
		return err
	}
	defer operator.Close()
	owner, err := packetChannel(5)
	if err != nil {
		return err
	}
	defer owner.Close()
	if err = terminalExchange(ctx, ready, operator, owner); err != nil {
		return err
	}
	// The operator must remain present even after opening the reserve.
	// Only an independently fenced operator can complete this exchange.
	stopped := make(chan struct{})
	interrupt := context.AfterFunc(ctx, func() { defer close(stopped); _ = operator.Close() })
	defer func() {
		if !interrupt() {
			<-stopped
		}
	}()
	var fence [5]byte
	if receive(operator, fence[:]) != nil || fence != [5]byte{4, 0, 0, 0, 1} || ctx.Err() != nil {
		return errors.Join(ctx.Err(), errUnavailable)
	}
	fence[0] = 5
	if packet(operator, fence[:]) != nil || receive(operator, fence[:]) != nil || fence != [5]byte{6, 0, 0, 0, 1} || ctx.Err() != nil {
		return errors.Join(ctx.Err(), errUnavailable)
	}
	return nil
}

func packetChannel(fd int) (*net.UnixConn, error) {
	typ, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_TYPE)
	if err != nil || typ != syscall.SOCK_SEQPACKET {
		return nil, errUnavailable
	}
	// Linux syscall renders the zero path of a socketpair as "@".
	// Only the trusted launcher establishes exclusive descriptor custody.
	addr, err := syscall.Getpeername(fd)
	peer, ok := addr.(*syscall.SockaddrUnix)
	if err != nil || !ok || peer.Name != "@" {
		return nil, errUnavailable
	}
	syscall.CloseOnExec(fd)
	file := os.Stdin
	if fd != 0 {
		file = os.NewFile(uintptr(fd), "line phase")
	}
	if file == nil {
		return nil, errUnavailable
	}
	conn, err := net.FileConn(file)
	if fd != 0 {
		_ = file.Close()
	}
	if err != nil {
		return nil, errUnavailable
	}
	ch, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return nil, errUnavailable
	}
	return ch, nil
}

const (
	bindPhase       byte = 1
	requestTerminal byte = 2
	confirmTerminal byte = 3
)

func terminalExchange(ctx context.Context, ready io.Writer, operator, owner *net.UnixConn) error {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		_ = operator.Close()
		_ = owner.Close()
	})
	defer func() {
		if !stop() {
			<-done
		}
	}()
	// One extra byte detects oversized datagrams without parsing a prefix.
	read := func(c *net.UnixConn) (p [5]byte) {
		var buf [6]byte
		if n, err := c.Read(buf[:]); err == nil && n == len(p) {
			copy(p[:], buf[:n])
		}
		return p
	}
	msg := read(operator)
	if msg[0] != bindPhase || [4]byte(msg[1:]) == [4]byte{} {
		return errors.Join(ctx.Err(), errUnavailable)
	}
	send := func(c *net.UnixConn) bool {
		if ctx.Err() != nil {
			return false
		}
		n, err := c.Write(msg[:])
		return err == nil && n == len(msg)
	}
	if !send(owner) {
		return errors.Join(ctx.Err(), errUnavailable)
	}
	if n, e := io.WriteString(ready, "LIVE\n"); e != nil || n != 5 {
		return errors.Join(e, errUnavailable)
	}
	// A lost operator must also interrupt a transport that never requests.
	var readers sync.WaitGroup
	completed := false
	defer func() {
		if completed {
			return
		}
		_ = operator.Close()
		_ = owner.Close()
		readers.Wait()
	}()
	receive := func(c *net.UnixConn) <-chan [5]byte {
		result := make(chan [5]byte, 1)
		readers.Go(func() { result <- read(c) })
		return result
	}
	ack, request := receive(operator), receive(owner)
	msg[0] = requestTerminal
	select {
	case <-ack:
		return errors.Join(ctx.Err(), errUnavailable)
	case got := <-request:
		if got != msg {
			return errors.Join(ctx.Err(), errUnavailable)
		}
	}
	if !send(operator) {
		return errors.Join(ctx.Err(), errUnavailable)
	}
	msg[0] = confirmTerminal
	confirmation := <-ack
	readers.Wait()
	completed = true
	if confirmation != msg || !send(owner) {
		return errors.Join(ctx.Err(), errUnavailable)
	}
	return nil
}
