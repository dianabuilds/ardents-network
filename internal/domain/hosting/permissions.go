package hosting

import (
	"context"
	"encoding/binary"
	"net"
	"sync"
)

// Every principal has a separate packet channel. An ordinary request holds
// a single write until completion. Idempotence retains only the last result.
// A rejected write cannot consume a neighbour's share or a terminal byte.
const (
	lineWork byte = 1 + iota
	lineDone
	lineDrain
	lineJoin
)

type lane struct {
	remaining uint64
	last      [17]byte
	busy      bool
}

func (l *lane) accept(request [17]byte) error {
	seq := binary.BigEndian.Uint64(request[1:9])
	amount := binary.BigEndian.Uint64(request[9:])
	if seq == 0 {
		return ErrInvalid
	}
	if request == l.last {
		return nil
	}
	if seq != binary.BigEndian.Uint64(l.last[1:9])+1 {
		return ErrInvalid
	}
	switch request[0] {
	case lineWork:
		if amount == 0 || l.busy || amount > l.remaining || l.last[0] >= lineDrain {
			return ErrCapacity
		}
		l.remaining -= amount
		l.busy = true
	case lineDone:
		if !l.busy || amount != 0 {
			return ErrInvalid
		}
		l.busy = false
	case lineDrain:
		if l.busy || amount != 0 || l.last[0] >= lineDrain {
			return ErrInvalid
		}
	case lineJoin:
		if l.last[0] != lineDrain || amount != 0 {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	l.last = request
	return nil
}

func sendPacket(c net.Conn, b []byte) error {
	if n, err := c.Write(b); err != nil || n != len(b) {
		return ErrUnavailable
	}
	return nil
}
func receivePacket(c net.Conn, b []byte) error {
	var buf [32]byte
	if len(b) >= len(buf) {
		return ErrInvalid
	}
	if n, err := c.Read(buf[:]); err != nil || n != len(b) {
		return ErrUnavailable
	}
	copy(b, buf[:len(b)])
	return nil
}

// One reader and at most one pending reply per consumer. A stalled consumer
// cannot prevent another from using its own credit. Only the owner signals.
func servePermissions(ctx context.Context, users []net.Conn, work []uint64, terminal func() error) error {
	ctx, cancel := context.WithCancel(ctx)
	var actors sync.WaitGroup
	defer func() {
		cancel()
		for _, u := range users {
			_ = u.Close()
		}
		actors.Wait()
	}()
	drained := make(chan struct{}, len(users))
	armed := make(chan struct{})
	joined := make(chan struct{}, len(users))
	for i, c := range users {
		actors.Go(func() {
			state := lane{remaining: work[i]}
			for {
				var r [17]byte
				if receivePacket(c, r[:]) != nil || ctx.Err() != nil {
					cancel()
					return
				}
				repeat := state.last == r
				if state.accept(r) != nil {
					cancel()
					return
				}
				if r[0] == lineDrain && !repeat {
					drained <- struct{}{}
					select {
					case <-armed:
					case <-ctx.Done():
						return
					}
				}
				if ctx.Err() != nil || sendPacket(c, r[:]) != nil {
					cancel()
					return
				}
				if r[0] == lineJoin {
					joined <- struct{}{}
					return
				}
			}
		})
	}
	for range users {
		select {
		case <-ctx.Done():
			return ErrUnavailable
		case <-drained:
		}
	}
	if ctx.Err() != nil || terminal() != nil {
		return ErrUnavailable
	}
	close(armed)
	for range users {
		select {
		case <-ctx.Done():
			return ErrUnavailable
		case <-joined:
		}
	}
	return ctx.Err()
}
