package channel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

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

func TestFundedJoinPreservesGrantedInputDuringRefill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const admit = ardp.HeaderSize + 355
		const payload = 49331
		const balance = uint64(Window) + paidControlReserve + 3*ardp.HeaderSize
		joined, lane, peer := fundedJoinPair(t, admit+balance, Window)
		attempt := &heldPaidRefill{done: make(chan struct{})}
		fund := func() (ReadFunding, error) { return attempt, nil }
		go func() {
			attempt.err = probeParentExchange(joined, t.Context(), t.Context(), ardp.Hello{Deadline: joined.end},
				func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil })
			close(attempt.done)
		}()
		if f, err := ardp.ReadFrame(peer); err != nil || f.Kind != ardp.KindAdmit {
			t.Fatal("missing ADMIT", err)
		}
		body := bytes.Repeat([]byte{7}, payload)
		written := make(chan error, 1)
		go func() {
			n, err := lane.WriteFunded(body, fund)
			if n != len(body) {
				err = errors.Join(err, errors.New("short JOIN write"))
			}
			written <- err
		}()
		synctest.Wait()
		// Each direction fits separately. The peer can use its grant before
		// it replies to ADMIT, and only the original reader can take ACCEPT.
		raw, err := ardp.EncodeJoinFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := peer.Write(raw); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if !joined.HasRemaining(balance - uint64(len(raw))) {
			t.Fatal("outbound frame consumed the allowance for granted input")
		}
		// Spend the rest of the advertised payload in two short frames.
		// The control floor survives all three actual header debits.
		for _, size := range []int{8192, int(Window) - payload - 8192} {
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body[:size]}); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		if !joined.HasRemaining(paidControlReserve) || joined.HasRemaining(paidControlReserve+1) {
			t.Fatal("wrong balance after fragmented input")
		}
		accept, err := ardp.AcceptFrame(0, Window)
		if err != nil {
			t.Fatal(err)
		}
		if err := ardp.WriteFrame(peer, accept); err != nil {
			t.Fatal(err)
		}
		out := make([]byte, len(raw))
		if _, err := io.ReadFull(peer, out); err != nil || !bytes.Equal(out, raw) {
			t.Fatal("outbound frame did not resume intact", err)
		}
		<-attempt.done
		if err := errors.Join(attempt.err, <-written); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, Window)
		if n, err := lane.ReadFunded(got, func() bool { return true }, fund); err != nil || n != int(Window) || !bytes.Equal(got, bytes.Repeat([]byte{7}, int(Window))) {
			t.Fatal("lost granted input", n, err)
		}
	})
}

func fundedJoinPair(t *testing.T, balance uint64, window uint32) (*Session, *Lane, net.Conn) {
	t.Helper()
	end := time.Now().Add(time.Second)
	local, remote := net.Pipe()
	t.Cleanup(func() { remote.Close() })
	queues := NewBudget(uint64(window) + joinBatchMemory + joinOutputHeadroom)
	parent := Prepare(t.Context(), local, end, 2<<20, nil, false, queues, Handlers{})
	t.Cleanup(func() { parent.Close() })
	offer, err := parent.ReserveJoinReceive()
	if err != nil || offer.Credit() != window {
		t.Fatal("missing receive offer", err)
	}
	t.Cleanup(offer.Release)
	conn, peer := net.Pipe()
	joined, lane, err := parent.PrepareNegotiatedJoined(t.Context(), conn, end, balance, nil, offer, Window)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { joined.Close() })
	t.Cleanup(func() { peer.Close() })
	joined.Start()

	return joined, lane, peer
}

func TestFundedJoinInputCoverEndsWithAttempt(t *testing.T) {
	for _, outcome := range []string{"exact", "shortage", "cancel", "input"} {
		t.Run(outcome, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const cost = ardp.HeaderSize + 1
				const exact = uint64(Window)*17 + paidControlReserve + cost
				balance := exact
				if outcome != "exact" {
					balance--
				}
				joined, lane, peer := fundedJoinPair(t, balance, Window)
				attempt := &heldPaidRefill{done: make(chan struct{})}
				written := make(chan error, 1)
				go func() {
					_, err := lane.WriteFunded([]byte{7}, func() (ReadFunding, error) { return attempt, nil })
					written <- err
				}()
				synctest.Wait()
				if outcome != "exact" {
					if !joined.HasRemaining(balance) {
						t.Fatal("spent the last byte of input cover")
					}
					if outcome == "input" {
						// Two bytes in one frame free exactly one header before ACCEPT.
						if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: []byte{1, 2}}); err != nil {
							t.Fatal(err)
						}
						balance -= ardp.HeaderSize + 2
					} else {
						attempt.err = &RefillShortage{Cause: errors.New("no local stock")}
						if outcome == "cancel" {
							attempt.err = context.Canceled
						}
						close(attempt.done)
						if outcome == "cancel" {
							if err := <-written; !errors.Is(err, context.Canceled) || !joined.HasRemaining(balance) {
								t.Fatal("canceled write", err)
							}
							return
						}
					}
				}
				f, err := ardp.ReadFrame(peer)
				if err != nil || f.Kind != ardp.KindBytes || !bytes.Equal(f.Body, []byte{7}) {
					t.Fatal("paid frame blocked", err)
				}
				if err := <-written; err != nil || !joined.HasRemaining(balance-cost) || joined.HasRemaining(balance-cost+1) {
					t.Fatal("wrong paid debit", err)
				}
			})
		})
	}
}

func TestFundedJoinShortFramesBeforeAccept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const grant = 768 << 10
		const balance = 811216
		const admit = ardp.HeaderSize + 355
		joined, lane, peer := fundedJoinPair(t, admit+balance, grant)
		attempt := &heldPaidRefill{done: make(chan struct{})}
		go func() {
			attempt.err = probeParentExchange(joined, t.Context(), t.Context(), ardp.Hello{Deadline: joined.end}, func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil })
			close(attempt.done)
		}()
		if f, err := ardp.ReadFrame(peer); err != nil || f.Kind != ardp.KindAdmit {
			t.Fatal("missing ADMIT", err)
		}
		body := bytes.Repeat([]byte{3}, 8192)
		written := make(chan error, 1)
		go func() {
			_, err := lane.WriteFunded(body, func() (ReadFunding, error) { return attempt, nil })
			written <- err
		}()
		out := make(chan ardp.Frame, 1)
		go func() { f, _ := ardp.ReadFrame(peer); out <- f }()
		synctest.Wait()
		const part = 512
		for i := 1; i <= grant/part; i++ {
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body[:part]}); err != nil {
				t.Fatal(i, err)
			}
			synctest.Wait()
			if !joined.HasRemaining(0) {
				t.Fatalf("retired at granted fragment %d", i)
			}
		}
		const left = balance - grant/part*(part+ardp.HeaderSize)
		if !joined.HasRemaining(left) || joined.HasRemaining(left+1) {
			t.Fatal("wrong input charge before ACCEPT")
		}
		accept, err := ardp.AcceptFrame(0, Window)
		if err != nil {
			t.Fatal(err)
		}
		if err := ardp.WriteFrame(peer, accept); err != nil {
			t.Fatal(err)
		}
		<-attempt.done
		if err := errors.Join(attempt.err, <-written); err != nil {
			t.Fatal(err)
		}
		if f := <-out; f.Kind != ardp.KindBytes || !bytes.Equal(f.Body, body) {
			t.Fatal("outgoing frame not resumed")
		}
	})
}
