package hosting

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
)

func phase(op byte, gen uint32) (b [5]byte) {
	b[0] = op
	binary.BigEndian.PutUint32(b[1:], gen)
	return b
}

func confirmPhase(c net.Conn, op byte, gen uint32) error {
	var b [5]byte
	if receivePacket(c, b[:]) != nil || b != phase(op, gen) {
		return ErrUnavailable
	}
	return nil
}

// RunLine owns the entire fresh period and all users until physical join.
// The operator must hold a closed, unclaimed pair. Only the first generation
// of a new line can start here. Reopening never creates a replacement.
func RunLine(parent context.Context, p LinePlan, namespace uint64, operator, guard net.Conn, users []net.Conn) (LineReceipt, error) {
	if _, err := p.bounds(); err != nil {
		return LineReceipt{}, err
	}
	if parent == nil || operator == nil || guard == nil || len(users) != len(p.Work) || namespace == 0 {
		return LineReceipt{}, ErrInvalid
	}
	for _, u := range users {
		if u == nil {
			return LineReceipt{}, ErrInvalid
		}
	}
	ctx, cancel := context.WithDeadline(parent, p.Policy.End)
	defer cancel()
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		_ = operator.Close()
		_ = guard.Close()
		for _, c := range users {
			_ = c.Close()
		}
	})
	defer func() {
		if !stop() {
			<-stopped
		}
	}()
	if err := ctx.Err(); err != nil {
		return LineReceipt{}, err
	}
	const first uint32 = 1
	if confirmPhase(operator, 1, first) != nil {
		return LineReceipt{}, ErrUnavailable
	}
	reading, err := counters.Read(p.Policy.Interfaces)
	if err != nil {
		return LineReceipt{}, err
	}
	return runCovered(ctx, p, namespace, first, reading, operator, guard, users, cancel)
}

func runCovered(ctx context.Context, p LinePlan, namespace uint64, gen uint32, reading counters.Reading, operator, guard net.Conn, users []net.Conn, cancel context.CancelFunc) (out LineReceipt, err error) {
	journal, lease, r, err := createLine(ctx, p, namespace, gen, reading, hostingNow())
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, lease.close(), journal.root.Close()) }()
	var activate [29]byte
	msg := phase(2, gen)
	copy(activate[:], msg[:])
	binary.BigEndian.PutUint64(activate[5:], namespace)
	binary.BigEndian.PutUint64(activate[13:], r.Binding.Work)
	binary.BigEndian.PutUint64(activate[21:], p.Terminal)
	if ctx.Err() != nil || !journal.currentDirectory() || sendPacket(operator, activate[:]) != nil || confirmPhase(operator, 3, gen) != nil || confirmPhase(guard, 1, gen) != nil {
		return out, ErrUnavailable
	}
	var watcher sync.WaitGroup
	defer func() { _ = guard.Close(); watcher.Wait() }()
	confirmed := make(chan struct{})
	var requested atomic.Bool
	watcher.Go(func() {
		defer cancel()
		if confirmPhase(guard, 3, gen) != nil || !requested.Load() {
			return
		}
		close(confirmed)
		var b [1]byte
		_, _ = guard.Read(b[:])
	})
	transition := func() error {
		// Sample before asking for the fence. In-flight work may appear
		// in the frozen meter before it appears in interface totals.
		sample, e := counters.Read(p.Policy.Interfaces)
		now := hostingNow()
		if e != nil || ctx.Err() != nil || !journal.currentDirectory() {
			return ErrUnavailable
		}
		request := phase(2, gen)
		requested.Store(true)
		if sendPacket(guard, request[:]) != nil {
			return ErrUnavailable
		}
		select {
		case <-ctx.Done():
			return ErrUnavailable
		case <-confirmed:
		}
		var frozen [13]byte
		if receivePacket(operator, frozen[:]) != nil || [5]byte(frozen[:5]) != phase(7, gen) {
			return ErrUnavailable
		}
		next := r
		if next.checkpoint(sample, now, binary.BigEndian.Uint64(frozen[5:])) != nil {
			return ErrUnavailable
		}
		if e = journal.advanceLine(ctx, r, next); e != nil {
			return e
		}
		r = next
		return nil
	}
	if err = servePermissions(ctx, users, p.Work, transition); err != nil {
		cancel()
		if !r.Frozen {
			// Close control paths first. A final sample can only raise the
			// known floor. It cannot establish admissions or free a byte.
			_ = guard.Close()
			_ = operator.Close()
			sample, e := counters.Read(p.Policy.Interfaces)
			if e == nil {
				next := r
				if e = next.interrupt(sample, hostingNow()); e == nil {
					e = journal.advanceLine(context.WithoutCancel(ctx), r, next)
				}
			}
			err = errors.Join(err, e)
		}
		return out, err
	}
	// The operator seals both arms before reporting the final work and
	// termination counters. Never release on a user acknowledgement alone.
	seal := phase(4, gen)
	var proof [21]byte
	if ctx.Err() != nil || sendPacket(operator, seal[:]) != nil || receivePacket(operator, proof[:]) != nil || [5]byte(proof[:5]) != phase(5, gen) {
		return out, ErrUnavailable
	}
	actual, err := counters.Read(p.Policy.Interfaces)
	if err != nil {
		return out, err
	}
	previous := r
	if err = r.retire(actual, hostingNow(), binary.BigEndian.Uint64(proof[5:]), binary.BigEndian.Uint64(proof[13:])); err != nil {
		return out, err
	}
	if err = journal.advanceLine(ctx, previous, r); err != nil {
		return out, err
	}
	complete := phase(6, gen)
	if sendPacket(operator, complete[:]) != nil {
		return out, ErrUncertain
	}
	return r.receipt(), nil
}

func (r *lineRecord) retire(actual counters.Reading, now time.Time, work, terminal uint64) error {
	if !r.Frozen || r.Interrupted || r.Retired || work != r.Admitted || work > r.Binding.Work || terminal > r.Binding.Terminal {
		return ErrUnavailable
	}
	s := hostingState{Policy: r.Binding.Policy, Reading: r.Reading, Used: r.Used, Observed: r.Observed}
	if s.observe(actual, now) != nil {
		return ErrUnavailable
	}
	next := *r
	next.Reading, next.Observed, next.Used = actual, now, s.Used
	next.Retired, next.Reserved, next.Admitted = true, 0, work+terminal
	if err := next.check(); err != nil {
		return err
	}
	*r = next
	return nil
}

func (j periodJournal) advanceLine(ctx context.Context, previous, next lineRecord) error {
	saved, err := j.readLine()
	if err != nil || !reflect.DeepEqual(saved, previous) || previous.Retired || previous.Interrupted || ctx.Err() != nil || !j.currentDirectory() || next.check() != nil {
		return ErrUncertain
	}
	if err = j.writeRecord(next); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	return nil
}

func (r *lineRecord) checkpoint(actual counters.Reading, now time.Time, work uint64) error {
	if r.Interrupted || r.Retired || r.Frozen || work > r.Binding.Work {
		return ErrUnavailable
	}
	s := hostingState{Policy: r.Binding.Policy, Reading: r.Reading, Used: r.Used, Observed: r.Observed}
	if s.observe(actual, now) != nil {
		return ErrUnavailable
	}
	next := *r
	next.Reading, next.Observed, next.Used = actual, now, s.Used
	next.Admitted, next.Frozen = work, true
	if err := next.check(); err != nil {
		return err
	}
	*r = next
	return nil
}

func (r *lineRecord) interrupt(actual counters.Reading, now time.Time) error {
	if r.Frozen || r.Retired || r.Interrupted {
		return ErrUnavailable
	}
	s := hostingState{Policy: r.Binding.Policy, Reading: r.Reading, Used: r.Used, Observed: r.Observed}
	if s.observe(actual, now) != nil {
		return ErrUnavailable
	}
	next := *r
	next.Reading, next.Observed, next.Used, next.Interrupted = actual, now, s.Used, true
	if err := next.check(); err != nil {
		return err
	}
	*r = next
	return nil
}
