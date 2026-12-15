package hosting

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"sync"
)

// LineUse belongs to the physical owner, never to an individual stream.
// All copies share one request sequence. A failed exchange poisons the
// channel, including when the result of the last operation is unknown.
type LineUse struct{ *lineUse }
type lineUse struct {
	mu   sync.Mutex
	port net.Conn
	ctx  context.Context

	stopped          chan struct{}
	cancel           context.CancelFunc
	replies          chan [17]byte
	readerDone       chan struct{}
	next             uint64
	terminal, closed bool
}

// WithLine wraps the complete physical use. The caller must return only
// after joining the original transport and all its participants. A failed
// call, including a failed join, never emits a completion receipt.
func WithLine(ctx context.Context, c net.Conn, work uint64, run func(LineUse) error) (err error) {
	if run == nil {
		return ErrInvalid
	}
	u, err := acquireLine(ctx, c, work)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, u.Close()) }()
	if err = run(u); err != nil {
		return err
	}
	return u.releaseJoined()
}

// acquireLine obtains the original user's work envelope before opening
// transport sockets. The launcher alone assigns its private descriptor.
func acquireLine(ctx context.Context, c net.Conn, work uint64) (LineUse, error) {
	if ctx == nil || c == nil || work == 0 || ctx.Err() != nil {
		return LineUse{}, ErrInvalid
	}
	ctx, cancel := context.WithCancel(ctx)
	u := LineUse{&lineUse{port: c, ctx: ctx, cancel: cancel, stopped: make(chan struct{}), replies: make(chan [17]byte), readerDone: make(chan struct{})}}
	context.AfterFunc(ctx, func() { defer close(u.stopped); _ = c.Close() })
	go u.readReplies()
	if err := u.exchange(lineWork, work); err != nil {
		u.Close()
		return LineUse{}, err
	}
	return u, nil
}

// Context ends on loss of the private port, even between two requests.
// The physical owner uses it to interrupt outstanding transport operations.
func (u LineUse) Context() context.Context {
	if u.lineUse == nil {
		return nil
	}
	return u.ctx
}

// PrepareTerminalContext interrupts the permission exchange if its original
// writer retires while another consumer is still draining.
func (u LineUse) PrepareTerminalContext(ctx context.Context) error {
	if u.lineUse == nil || ctx == nil || ctx.Err() != nil {
		return ErrInvalid
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(done); u.cancel() })
	err := u.PrepareTerminal()
	if !stop() {
		<-done
	}
	return errors.Join(err, ctx.Err())
}

func (u LineUse) readReplies() {
	defer close(u.readerDone)
	for {
		var b [17]byte
		if receivePacket(u.port, b[:]) != nil {
			u.cancel()
			return
		}
		select {
		case <-u.ctx.Done():
			return
		case u.replies <- b:
		}
		if b[0] == lineJoin {
			return
		}
	}
}

func (u LineUse) exchange(code byte, n uint64) error {
	if u.closed || u.ctx.Err() != nil {
		return ErrUnavailable
	}
	u.next++
	var msg, echo [17]byte
	msg[0] = code
	binary.BigEndian.PutUint64(msg[1:], u.next)
	binary.BigEndian.PutUint64(msg[9:], n)
	if sendPacket(u.port, msg[:]) != nil {
		u.cancel()
		return ErrUnavailable
	}
	select {
	case <-u.ctx.Done():
		return ErrUnavailable
	case echo = <-u.replies:
	}
	if msg != echo || u.ctx.Err() != nil {
		u.cancel()
		return ErrUnavailable
	}
	return nil
}

// PrepareTerminal is called at a prepared terminal write after all ordinary
// senders have drained. It cannot release anything or authorize new work.
func (u LineUse) PrepareTerminal() error {
	if u.lineUse == nil {
		return ErrInvalid
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed || u.ctx.Err() != nil {
		return ErrUnavailable
	}
	if u.terminal {
		return nil
	}
	if err := u.exchange(lineDone, 0); err != nil {
		return err
	}
	if err := u.exchange(lineDrain, 0); err != nil {
		return err
	}
	u.terminal = true
	return nil
}

// releaseJoined reports only local physical completion. The independent
// operator must revoke and reconcile the line before Hosting can release.
func (u LineUse) releaseJoined() error {
	if u.lineUse == nil {
		return ErrInvalid
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.terminal {
		return ErrReservationInUse
	}
	if err := u.exchange(lineJoin, 0); err != nil {
		return err
	}
	u.closed = true
	return nil
}

// Close interrupts pending I/O. It never reports successful physical join.
func (u LineUse) Close() error {
	if u.lineUse == nil {
		return nil
	}
	u.cancel()
	<-u.stopped
	<-u.readerDone
	u.mu.Lock()
	defer u.mu.Unlock()
	u.closed = true
	return nil
}
