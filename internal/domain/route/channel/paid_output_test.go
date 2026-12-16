package channel

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

type heldPaidRefill struct {
	done chan struct{}
	err  error
}

func (f *heldPaidRefill) Done() <-chan struct{} { return f.done }
func (f *heldPaidRefill) Err() error            { return f.err }

func TestFundedWriterStopsBeforeUnpaidNestedTLSFrame(t *testing.T) {
	synctest.Test(t, testFundedWriterStopsBeforeUnpaidNestedTLSFrame)
}

func testFundedWriterStopsBeforeUnpaidNestedTLSFrame(t *testing.T) {
	lowerLane, receivingLane, tlsSender, tlsPeer := nestedRetirementTLSPhysical(t, nil)
	lower, receiver := lowerLane.s, receivingLane.s
	const admit = ardp.HeaderSize + 355
	body := bytes.Repeat([]byte{0x92}, 8192)
	lowerCost := uint64(len(body) + 2*ardp.HeaderSize + transport.TLS13RecordOverhead)
	lower.mu.Lock()
	lower.limit = lower.used + paidControlReserve + admit + lowerCost
	lower.mu.Unlock()
	entered, allow := make(chan struct{}), make(chan struct{})
	receiver.mu.Lock()
	receiver.parentControl = func(ctx context.Context, _ ardp.Frame, witness, remaining uint64) error {
		close(entered)
		select {
		case <-allow:
			return receiver.AcceptParent(ctx, witness, remaining+(32<<20))
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	receiver.mu.Unlock()
	top, lane, err := PrepareJoined(t.Context(), transport.Retain(tlsSender), lower.end, 1<<20, nil, lower.queues)
	if err != nil {
		t.Fatal(err)
	}
	top.Start()
	defer top.Close()
	attempt := &heldPaidRefill{done: make(chan struct{})}
	finish := make(chan struct{})
	finishFunding := sync.OnceFunc(func() { close(finish) })
	defer finishFunding()
	go func() {
		attempt.err = probeParentExchange(lower, t.Context(), t.Context(),
			ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: lower.end},
			func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil })
		<-finish // The rest of the original funding attempt is still in flight.
		close(attempt.done)
	}()
	<-entered
	fund := func() (ReadFunding, error) { return attempt, nil }
	write := func(body []byte) <-chan error {
		result := make(chan error, 1)
		go func() {
			n, err := lane.WriteFunded(body, fund)
			if err == nil && n != len(body) {
				err = errors.New("wrong nested write count")
			}
			result <- err
		}()
		return result
	}
	read := func(want []byte) <-chan error {
		result := make(chan error, 1)
		go func() {
			frame, err := ardp.ReadFrame(tlsPeer)
			if err == nil && (frame.Kind != ardp.KindBytes || frame.Lane != 1 || !bytes.Equal(frame.Body, want)) {
				err = errors.New("wrong nested bytes")
			}
			result <- err
		}()
		return result
	}
	first, output := write(body), read(body)
	synctest.Wait()
	select {
	case err := <-output:
		if err := errors.Join(err, <-first); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("original nested TLS writer stalled despite exactly enough paid allowance")
	}
	if !lower.HasRemaining(paidControlReserve) || lower.HasRemaining(paidControlReserve+1) {
		t.Fatal("wrong nested frame debit")
	}
	next := []byte("resumed")
	second, output := write(next), read(next)
	synctest.Wait()
	select {
	case err := <-output:
		t.Fatal("nested writer consumed control reserve", err)
	case err := <-second:
		t.Fatal("nested writer did not await its original ACK", err)
	default:
	}
	if !top.HasRemaining(1<<20 - uint64(ardp.HeaderSize+len(body))) {
		t.Fatal("unpaid lower frame debited its upper account")
	}
	close(allow)
	synctest.Wait()
	select {
	case err := <-output:
		if err != nil {
			t.Fatal("original Forwarding ACK failed to resume the nested frame", err)
		}
	default:
		t.Fatal("paid nested write waited for unrelated funding after its exact parent ACK")
	}
	if err := <-second; err != nil {
		t.Fatal("original Forwarding ACK failed to resume the nested frame", err)
	}
	remaining := uint64(32<<20-21-2*ardp.HeaderSize-transport.TLS13RecordOverhead-len(next)) + paidControlReserve
	if !lower.HasRemaining(remaining) || lower.HasRemaining(remaining+1) {
		t.Fatal("Forwarding refill changed intervening nested debits")
	}
	finishFunding()
	<-attempt.Done()
	if err := attempt.Err(); err != nil {
		t.Fatal(err)
	}
}
