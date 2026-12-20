//go:build join_limits

package pairing

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

// Send the demand before preparation completes, or deliver the grant
// while its writer is still inside the one request at that position.
func TestJoinLimitRefillDemand(t *testing.T) {
	for _, cross := range []bool{false, true} {
		t.Run(fmt.Sprint(cross), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				limits, funding, f := localFunding(1)
				p, q, legs := openLimitPair(t, limits, funding)
				x, y := legs[0], legs[1]
				for range 4 {
					transferBody(t, x, y, 65520)
				}
				gate := make(chan struct{})
				if cross {
					gateOffers(x.holder, 16, gate)
				}
				done := make(chan error, 1)
				go func() { _, err := x.stream.Write([]byte{7}); done <- err }()
				synctest.Wait()
				if len(x.holder.kinds(16)) != 1 || len(y.holder.kinds(2)) != 0 || len(done) != 0 {
					t.Fatal("expected one pending demand")
				}
				close(f.mark)
				close(f.spend)
				synctest.Wait()
				if len(x.relay.kinds(15)) != 1 || len(y.relay.kinds(5)) != 1 || f.marks != 1 || f.spends != 1 {
					t.Fatal("missing response")
				}
				if cross && (len(done) != 0 || len(x.holder.kinds(6)) != 4) {
					t.Fatal("crossing request did not retain its turn")
				}
				close(gate)
				var b [1]byte
				if _, err := io.ReadFull(y.stream, b[:]); err != nil || b[0] != 7 {
					t.Fatal(err)
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if len(x.holder.kinds(16)) != 1 || len(x.relay.kinds(15)) != 1 {
					t.Fatal("duplicate wake")
				}
				finishLimits(t, p, q, legs)
			})
		})
	}
}

func TestJoinLimitRefillShortage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limits, funding, f := localFunding(0)
		short := &framing.RefillShortage{Cause: errors.New("no local fixture")}
		funding[0].present = func(context.Context) ([]byte, error) { f.marks++; return nil, short }
		_, q, legs := openLimitPair(t, limits, funding)
		x, y := legs[0], legs[1]
		for range 4 {
			transferBody(t, x, y, 65520)
		}
		// The live protection has already paid setup. After the original
		// window, exactly 21,129 free bytes remain for a final frame.
		transferBody(t, x, y, 21113)
		grants := x.relay.kinds(15)
		if len(grants) != 1 || binary.BigEndian.Uint64(grants[0][16:]) != 262144+21129 {
			t.Fatal("smaller extension")
		}
		if n, err := x.stream.Write([]byte{9}); n != 0 || !errors.Is(err, short) {
			t.Fatal("retained shortage", n, err)
		}
		if f.marks != 1 || f.spends != 0 || len(x.holder.kinds(2)) != 0 || len(x.holder.kinds(9)) != 1 || x.holder.kinds(9)[0][16] != 2 {
			t.Fatal("retried or missing exhaustion")
		}
		for _, l := range legs {
			<-l.joined
			l.cap.Release()
			if _, err := l.stream.Wait(); err == nil {
				t.Fatal("clean success on exhaustion")
			}
		}
		assertInitialBudget(t, q, 262208)
	})
}

// The sender has one final partial extension and no purchase permission.
// The receiving holder can prepare but has not selected ADMIT at CLOSE(2).
// Definitive shortage after a successful refill is retained without retry.
// Existing cover and the test-3 smaller extension stay usable until the
// protected floor, then CLOSE(2) retires with the original cause.
func TestJoinLimitRefillExhaustionAfterSuccess(t *testing.T) {
	for low := range 2 {
		t.Run(fmt.Sprintf("low=%d", low), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				limits := [2]uint64{smallSide, smallSide}
				var funding [2]refillLeg
				var cycles [2]*cycleFunding
				short := &framing.RefillShortage{Cause: errors.New("no local stock after refill")}
				for i := range 2 {
					i := i
					cycles[i] = startCycleFunding(i, int(limits[i]), &funding)
					if i == low {
						cycles[i].presentHook = func(context.Context, int) ([]byte, error) {
							if cycles[i].marks == 1 {
								return cycleToken(i, 1), nil
							}
							return nil, short
						}
					}
				}
				p, q, legs := openLimitPair(t, limits, funding)
				holder, peer := legs[low], legs[1-low]
				pair := p.entries[[32]byte{4}]
				type readResult struct {
					received int
					bad      bool
					err      error
				}
				readDone := make(chan readResult, 1)
				go func() {
					var result readResult
					buf := make([]byte, 65536)
					for {
						n, err := peer.stream.Read(buf)
						for i := range n {
							if buf[i] != byte(result.received/65520+1) {
								result.bad = true
							}
							result.received++
						}
						if err != nil {
							result.err = err
							readDone <- result
							return
						}
					}
				}()
				grantsAtFloor := -1
				sawReduced := false
				chunks := 0
				sent := 0
				for {
					want := bytes.Repeat([]byte{byte(chunks + 1)}, 65520)
					n, err := holder.stream.Write(want)
					if err != nil {
						if !errors.Is(err, framing.ErrJoinCapacity) || !errors.Is(err, short) {
							t.Fatal("exhaustion outcome", n, err)
						}
						sent += n
						break
					}
					if n != len(want) {
						t.Fatal("short write", n)
					}
					sent += n
					synctest.Wait()
					chunks++
					pair.owner.mu.Lock()
					sides := pair.sides
					lowSide := sides[low]
					otherSide := sides[1-low]
					lowLimit := limits[low] + uint64(cycles[low].spends)*(32<<20)
					otherLimit := limits[1-low] + uint64(cycles[1-low].spends)*(32<<20)
					if lowSide == nil || otherSide == nil || lowSide.limit != lowLimit || otherSide.limit != otherLimit ||
						lowSide.used > lowSide.limit || otherSide.used > otherSide.limit {
						pair.owner.mu.Unlock()
						t.Fatal("account", low, lowLimit, otherLimit)
					}
					balance := lowSide.limit - lowSide.used
					otherBalance := otherSide.limit - otherSide.used
					grants := len(legs[low].relay.kinds(15))
					pos := lowSide.transfer.cover.Position[1]
					grant := lowSide.transfer.grant
					pair.owner.mu.Unlock()
					if balance > 64<<20 || otherBalance > 64<<20 {
						t.Fatal("balance bound", balance, otherBalance)
					}
					if balance < 606208 {
						if grantsAtFloor < 0 {
							grantsAtFloor = grants
						}
						if grants > grantsAtFloor && grant > pos {
							sawReduced = true
						}
					}
					if chunks > 600 {
						t.Fatal("exhaustion did not terminate", balance)
					}
				}
				synctest.Wait()
				result := <-readDone
				if result.bad || result.received != sent || result.err == nil {
					t.Fatal("delivered stream", result.received, sent, result.bad, result.err)
				}
				if chunks == 0 || cycles[low].marks != 2 || cycles[low].spends != 1 ||
					cycles[1-low].spends < 2 || len(cycles[low].remaining) != 1 ||
					cycles[low].remaining[0] == 0 || cycles[low].remaining[0] > 32<<20 ||
					!sawReduced ||
					len(legs[low].holder.kinds(2)) != 1 || len(legs[low].relay.kinds(5)) != 1 {
					t.Fatal("shortage retry or exchange", cycles[low].marks, cycles[low].spends, sawReduced)
				}
				terminals := legs[low].holder.kinds(9)
				if len(terminals) != 1 || terminals[0][16] != 2 {
					t.Fatal("missing CLOSE(2)", len(terminals))
				}
				for i, l := range legs {
					<-l.joined
					used, err := l.stream.Wait()
					if err == nil || l.charged != used || 617+l.holder.cost()+l.relay.cost() != used {
						t.Fatal("terminal accounting", i, err, l.err, used, l.charged, 617+l.holder.cost()+l.relay.cost(), len(l.holder.kinds(9)), len(l.relay.kinds(9)))
					}
					if i == low {
						if !errors.Is(err, framing.ErrJoinCapacity) || !errors.Is(err, short) {
							t.Fatal("lost exhaustion cause", err)
						}
					}
					l.cap.Release()
					assertInitialBudget(t, l.queue, 327744)
				}
				if len(p.entries) != 0 || len(cycles[1-low].remaining) != cycles[1-low].spends {
					t.Fatal("retained pair or retry")
				}
				assertInitialBudget(t, q, 262208)
			})
		})
	}
}

type streamReadResult struct {
	received int
	bad      bool
	err      error
}

type admitHookConn struct {
	net.Conn
	admits int
	hook   func(net.Conn, []byte, int) (int, error)
}

func (c *admitHookConn) Write(b []byte) (int, error) {
	if len(b) >= 7 && b[6] == ardp.KindAdmit {
		c.admits++
		if c.hook != nil {
			return c.hook(c.Conn, b, c.admits)
		}
	}
	return c.Conn.Write(b)
}

func readCycleStream(peer *limitLeg) <-chan streamReadResult {
	done := make(chan streamReadResult, 1)
	go func() {
		var result streamReadResult
		buf := make([]byte, 65536)
		for {
			n, err := peer.stream.Read(buf)
			for i := range n {
				if buf[i] != byte(result.received/65520+1) {
					result.bad = true
				}
				result.received++
			}
			if err != nil {
				result.err = err
				done <- result
				return
			}
		}
	}()
	return done
}

func anyIs(want error, errs ...error) bool {
	for _, err := range errs {
		if errors.Is(err, want) {
			return true
		}
	}
	return false
}

// After one successful refill, the second exchange fails without installing
// a second increment. The first increment, intervening charges, independent
// errors and joined resource return stay intact. Both views' debits differ
// only by bytes injected directly into one pipe or a frame never received by
// the opposite side, and each such delta is exact.
func TestJoinLimitRefillSecondExchangeFailures(t *testing.T) {
	for _, scenario := range []string{
		"owner", "wrong-high", "wrong-low", "replay-admit", "duplicate-accept",
		"cancel-preparing", "deadline-preparing", "finish-preparing",
		"close-awaiting-0", "close-awaiting-2", "crossed-close",
		"partial-write", "held-write",
	} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				limits := [2]uint64{smallSide, 32 << 20}
				first := uint64(limits[0]) + (32 << 20)
				second := first + (32 << 20)
				var funding [2]refillLeg
				var cycles [2]*cycleFunding
				cycles[0] = startCycleFunding(0, int(limits[0]), &funding)
				ownerErr := errors.New("provider refused second refill")
				var spendGate, failGate chan struct{}
				hookEvent := make(chan struct{})
				releaseHook := make(chan struct{})
				var releaseOnce, spendOnce, failOnce, partialOnce sync.Once
				release := func() { releaseOnce.Do(func() { close(releaseHook) }) }
				var partialPresent, partialRelease chan struct{}
				releasePartial := func() {
					partialOnce.Do(func() {
						if partialRelease != nil {
							close(partialRelease)
						}
					})
				}
				releaseSpend := func() {
					spendOnce.Do(func() {
						if spendGate != nil {
							close(spendGate)
						}
					})
				}
				releaseFail := func() {
					failOnce.Do(func() {
						if failGate != nil {
							close(failGate)
						}
					})
				}
				defer release()
				defer releaseSpend()
				defer releaseFail()
				defer releasePartial()
				switch scenario {
				case "owner", "wrong-high", "wrong-low":
					failGate = make(chan struct{})
					cycles[0].receiveHook = func(_ context.Context, n int, remaining uint64, token []byte) (uint64, error) {
						if !bytes.Equal(token, cycleToken(0, n)) {
							return 0, errors.New("unexpected refill token")
						}
						if n == 1 {
							return remaining + (32 << 20), nil
						}
						<-failGate
						switch scenario {
						case "owner":
							return 0, ownerErr
						case "wrong-high":
							return remaining + (32 << 20) + 1, nil
						default:
							return remaining + (32 << 20) - 1, nil
						}
					}
				case "cancel-preparing", "deadline-preparing", "finish-preparing":
					cycles[0].presentHook = func(ctx context.Context, n int) ([]byte, error) {
						if n == 1 {
							return cycleToken(0, n), nil
						}
						<-ctx.Done()
						return nil, ctx.Err()
					}
				case "partial-write":
					partialPresent = make(chan struct{})
					partialRelease = make(chan struct{})
					cycles[0].presentHook = func(_ context.Context, n int) ([]byte, error) {
						if n == 2 {
							close(partialPresent)
							<-partialRelease
						}
						return cycleToken(0, n), nil
					}
				case "close-awaiting-0", "close-awaiting-2":
					spendGate = make(chan struct{})
					cycles[0].receiveHook = func(_ context.Context, n int, remaining uint64, token []byte) (uint64, error) {
						if !bytes.Equal(token, cycleToken(0, n)) {
							return 0, errors.New("unexpected refill token")
						}
						if n == 1 {
							return remaining + (32 << 20), nil
						}
						<-spendGate
						return remaining + (32 << 20), nil
					}
				}
				p, q, legs := openLimitPair(t, limits, funding)
				defer legs[0].cancel()
				defer legs[1].cancel()
				pair := p.entries[[32]byte{4}]
				readDone := readCycleStream(legs[1])
				var hook *admitHookConn
				if scenario == "crossed-close" || scenario == "partial-write" || scenario == "held-write" {
					hook = &admitHookConn{Conn: legs[0].holder.Conn}
					switch scenario {
					case "crossed-close":
						hook.hook = func(conn net.Conn, b []byte, n int) (int, error) {
							if n != 2 {
								return conn.Write(b)
							}
							m, err := conn.Write(b)
							close(hookEvent)
							<-releaseHook
							return m, err
						}
					case "partial-write":
						hook.hook = func(conn net.Conn, b []byte, n int) (int, error) {
							if n != 2 {
								return conn.Write(b)
							}
							half := len(b) / 2
							m, err := conn.Write(b[:half])
							close(hookEvent)
							if err != nil {
								return m, err
							}
							return m, io.ErrShortWrite
						}
					case "held-write":
						hook.hook = func(conn net.Conn, b []byte, n int) (int, error) {
							if n != 2 {
								return conn.Write(b)
							}
							close(hookEvent)
							<-releaseHook
							return 0, io.ErrClosedPipe
						}
					}
					legs[0].holder.Conn = hook
				}
				state := func() (limit, used uint64, sealed, ok bool) {
					p.mu.Lock()
					defer p.mu.Unlock()
					sealed = pair.sealed
					if pair.sides[0] == nil {
						return 0, 0, sealed, false
					}
					return pair.sides[0].limit, pair.sides[0].used, sealed, true
				}
				holderBalance := func() uint64 {
					return legs[0].stream.FeedbackSnapshot().Gross
				}
				until := func() bool {
					_, _, sealed, _ := state()
					if sealed {
						return true
					}
					switch scenario {
					case "cancel-preparing", "deadline-preparing", "finish-preparing":
						return cycles[0].marks >= 2
					case "owner", "wrong-high", "wrong-low", "close-awaiting-0", "close-awaiting-2":
						return cycles[0].spends >= 2
					case "partial-write":
						select {
						case <-partialPresent:
							return true
						default:
							return false
						}
					case "crossed-close", "held-write":
						select {
						case <-hookEvent:
							return true
						default:
							return false
						}
					}
					return false
				}
				chunks := 0
				sent := 0
				writeChunks := func(max int, stop func() bool) {
					for i := 0; i < max && !stop(); i++ {
						want := bytes.Repeat([]byte{byte(chunks + 1)}, 65520)
						n, err := legs[0].stream.Write(want)
						sent += n
						if err != nil {
							return
						}
						if n != len(want) {
							t.Fatal("short write", n)
						}
						chunks++
						synctest.Wait()
					}
				}
				finish := func(known *streamReadResult) (errs, relayErrs [2]error, used [2]uint64, result streamReadResult) {
					t.Helper()
					for i := range 2 {
						<-legs[i].joined
						used[i], errs[i] = legs[i].stream.Wait()
						relayErrs[i] = legs[i].err
					}
					if known != nil {
						result = *known
					} else {
						result = <-readDone
					}
					if result.bad || result.received != sent {
						t.Fatal("delivered bytes", scenario, result.received, sent, result.bad)
					}
					for i := range 2 {
						base := uint64(617 + legs[i].holder.cost() + legs[i].relay.cost())
						wantUsed, wantCharged := base, base
						if i == 0 {
							switch scenario {
							case "replay-admit":
								wantCharged += 371
							case "close-awaiting-0", "close-awaiting-2":
								wantCharged += 17
							case "crossed-close":
								wantUsed += 17
							case "partial-write", "held-write":
								wantCharged -= 371
							}
						}
						if used[i] != wantUsed || legs[i].charged != wantCharged {
							t.Fatal("view accounting", scenario, i, used[i], legs[i].charged, wantUsed, wantCharged)
						}
						legs[i].cap.Release()
						assertInitialBudget(t, legs[i].queue, 327744)
					}
					if len(p.entries) != 0 {
						t.Fatal("pair retained")
					}
					return
				}
				switch scenario {
				case "owner", "wrong-high", "wrong-low":
					writeChunks(400, until)
					synctest.Wait()
					// Let every offer already emitted settle while the second
					// spend is still held; only the owner result remains.
					if cycles[0].marks != 2 || cycles[0].spends != 2 || len(cycles[0].remaining) != 2 ||
						cycles[0].remaining[0] == 0 || cycles[0].remaining[0] > 32<<20 ||
						cycles[0].remaining[1] == 0 || cycles[0].remaining[1] > 32<<20 ||
						len(legs[0].holder.kinds(2)) != 2 || len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("second attempt state", cycles[0].marks, cycles[0].spends)
					}
					if limit, _, _, ok := state(); !ok || limit != first {
						t.Fatal("relay installed failed exchange", limit, ok)
					}
					if got := holderBalance(); got != first-uint64(617+legs[0].holder.cost()+legs[0].relay.cost()) {
						t.Fatal("holder installed failed exchange", got)
					}
					releaseFail()
					synctest.Wait()
					errs, relayErrs, _, _ := finish(nil)
					want := ownerErr
					if scenario != "owner" {
						want = errInitialCover
					}
					if !anyIs(want, errs[0], errs[1], relayErrs[0], relayErrs[1]) {
						t.Fatal("lost failure", scenario, errs, relayErrs)
					}
					if errs[0] == nil || errs[1] == nil || relayErrs[0] == nil || relayErrs[1] == nil {
						t.Fatal("unexpected clean result", errs, relayErrs)
					}
				case "replay-admit":
					writeChunks(40, func() bool {
						limit, used, _, ok := state()
						return !ok || cycles[0].spends >= 1 && limit-used <= (32<<20)-371
					})
					synctest.Wait()
					if cycles[0].spends != 1 || cycles[0].marks != 1 || len(legs[0].holder.kinds(2)) != 1 ||
						len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("before replay", cycles[0].marks, cycles[0].spends, len(legs[0].holder.kinds(2)), len(legs[0].relay.kinds(5)))
					}
					old := bytes.Clone(legs[0].holder.kinds(2)[0])
					if _, err := legs[0].holder.Conn.Write(old); err != nil {
						t.Fatal("inject replay", err)
					}
					synctest.Wait()
					if limit, _, _, ok := state(); ok && limit != first {
						t.Fatal("replay installed increment", limit)
					}
					if cycles[0].spends != 1 || cycles[0].marks != 1 || len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("replay spent or installed", cycles[0].marks, cycles[0].spends, len(legs[0].relay.kinds(5)))
					}
					if got := holderBalance(); got != first-uint64(617+legs[0].holder.cost()+legs[0].relay.cost()) {
						t.Fatal("replay changed holder balance", got)
					}
					errs, relayErrs, _, _ := finish(nil)
					if !errors.Is(relayErrs[0], errRefillTokenReplay) || !errors.Is(relayErrs[1], errRefillTokenReplay) {
						t.Fatal("lost replay error", errs, relayErrs)
					}
				case "duplicate-accept":
					writeChunks(1, until)
					synctest.Wait()
					if cycles[0].spends != 1 || len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("first exchange missing")
					}
					limitBefore, _, _, _ := state()
					balanceBefore := holderBalance()
					old := bytes.Clone(legs[0].relay.kinds(5)[0])
					_, _ = legs[0].relay.Conn.Write(old)
					synctest.Wait()
					if limit, _, _, ok := state(); !ok || limit != limitBefore || limit != first {
						t.Fatal("extra ACCEPT installed increment", limit, ok)
					}
					if got := holderBalance(); got != balanceBefore {
						t.Fatal("holder changed on extra ACCEPT", got, balanceBefore)
					}
					if cycles[0].spends != 1 || cycles[0].marks != 1 || len(legs[0].holder.kinds(2)) != 1 ||
						len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("extra ACCEPT caused exchange", cycles[0].marks, cycles[0].spends, len(legs[0].relay.kinds(5)))
					}
					errs, relayErrs, _, _ := finish(nil)
					if errs[0] == nil || errs[1] == nil || relayErrs[0] == nil || relayErrs[1] == nil {
						t.Fatal("unexpected clean result", errs, relayErrs)
					}
				case "cancel-preparing", "deadline-preparing":
					writeChunks(400, until)
					synctest.Wait()
					if cycles[0].marks != 2 || cycles[0].spends != 1 || len(legs[0].holder.kinds(2)) != 1 {
						t.Fatal("second presentation state", cycles[0].marks, cycles[0].spends)
					}
					before := holderBalance()
					if limit, _, _, ok := state(); !ok || limit != first {
						t.Fatal("relay before stop", limit, ok)
					}
					if scenario == "cancel-preparing" {
						legs[0].cancel()
					} else {
						time.Sleep(time.Minute)
					}
					synctest.Wait()
					if got := holderBalance(); got != before {
						t.Fatal("cancel/deadline installed increment", got, before)
					}
					if limit, _, _, ok := state(); !ok || limit != first {
						t.Fatal("relay installed increment on stop", limit, ok)
					}
					if cycles[0].marks != 2 || cycles[0].spends != 1 || len(legs[0].holder.kinds(2)) != 1 ||
						len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("cancel/deadline retried", cycles[0].marks, cycles[0].spends, len(legs[0].holder.kinds(2)))
					}
					errs, relayErrs, _, _ := finish(nil)
					if scenario == "cancel-preparing" && !anyIs(context.Canceled, errs[0], errs[1], relayErrs[0], relayErrs[1]) {
						t.Fatal("lost cancellation", errs, relayErrs)
					}
					if scenario == "deadline-preparing" &&
						!anyIs(context.DeadlineExceeded, errs[0], errs[1], relayErrs[0], relayErrs[1]) &&
						!anyIs(os.ErrDeadlineExceeded, errs[0], errs[1], relayErrs[0], relayErrs[1]) {
						t.Fatal("lost deadline", errs, relayErrs)
					}
				case "finish-preparing":
					writeChunks(400, until)
					synctest.Wait()
					if cycles[0].marks != 2 || cycles[0].spends != 1 || len(legs[0].holder.kinds(2)) != 1 {
						t.Fatal("second presentation state", cycles[0].marks, cycles[0].spends)
					}
					for _, l := range legs {
						if err := l.stream.CloseWrite(); err != nil {
							t.Fatal("EOF", err)
						}
					}
					var b [1]byte
					if _, err := legs[0].stream.Read(b[:]); err != io.EOF {
						t.Fatal("holder EOF read", err)
					}
					if err := legs[0].stream.Finish(); err != nil && !errors.Is(err, io.EOF) {
						t.Fatal("finish", err)
					}
					synctest.Wait()
					result := <-readDone
					if result.bad || result.received != sent || result.err != io.EOF {
						t.Fatal("finish stream", result.received, sent, result.bad, result.err)
					}
					errs, relayErrs, used, _ := finish(&result)
					if !framing.OnlyCancellation(errs[0], io.EOF) || !framing.OnlyCancellation(errs[1], io.EOF) ||
						relayErrs[0] != nil || relayErrs[1] != nil ||
						used[0] != legs[0].charged || 617+legs[0].holder.cost()+legs[0].relay.cost() != used[0] ||
						holderBalance() != first-used[0] || cycles[0].marks != 2 || cycles[0].spends != 1 ||
						len(legs[0].holder.kinds(2)) != 1 || len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("finish after refill", errs, relayErrs, used, holderBalance())
					}
				case "close-awaiting-0", "close-awaiting-2":
					writeChunks(400, until)
					synctest.Wait()
					if cycles[0].marks != 2 || cycles[0].spends != 2 || len(cycles[0].remaining) != 2 ||
						cycles[0].remaining[1] == 0 || cycles[0].remaining[1] > 32<<20 ||
						len(legs[0].holder.kinds(2)) != 2 || len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("awaiting ADMIT state", cycles[0].marks, cycles[0].spends)
					}
					if limit, _, _, ok := state(); !ok || limit != first {
						t.Fatal("relay before peer CLOSE", limit, ok)
					}
					beforeClose := holderBalance()
					if want := first - uint64(617+legs[0].holder.cost()+legs[0].relay.cost()); beforeClose != want {
						t.Fatal("holder before peer CLOSE", beforeClose, want)
					}
					status := byte(0)
					if scenario == "close-awaiting-2" {
						status = 2
					}
					raw, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{status}})
					if err != nil {
						t.Fatal(err)
					}
					if _, err := legs[0].holder.Conn.Write(raw); err != nil {
						t.Fatal("inject peer CLOSE", err)
					}
					synctest.Wait()
					// The pair observed the peer CLOSE and cancelled the
					// pending spend; release the owner only now.
					releaseSpend()
					synctest.Wait()
					if got := holderBalance(); got != beforeClose-17 {
						t.Fatal("holder changed on peer CLOSE", got, beforeClose)
					}
					if limit, _, _, ok := state(); !ok || limit != first {
						t.Fatal("relay installed on peer CLOSE", limit, ok)
					}
					if cycles[0].marks != 2 || cycles[0].spends != 2 ||
						len(legs[0].holder.kinds(2)) != 2 || len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("peer CLOSE caused extra exchange", cycles[0].marks, cycles[0].spends, len(legs[0].relay.kinds(5)))
					}
					terminals := legs[0].relay.kinds(9)
					if len(terminals) != 1 || terminals[0][16] != status {
						t.Fatal("missing terminal CLOSE", len(terminals))
					}
					errs, relayErrs, _, _ := finish(nil)
					if errs[0] == nil || errs[0].Error() != "route JOIN frame outside reservation" ||
						errors.Is(errs[0], io.EOF) || errors.Is(errs[0], framing.ErrJoinCapacity) {
						t.Fatal("holder accepted CLOSE instead of ACCEPT", errs)
					}
					if status == 0 {
						if !framing.OnlyCancellation(errs[1], io.EOF) || relayErrs[0] != nil || relayErrs[1] != nil {
							t.Fatal("clean peer CLOSE outcome", errs[1], relayErrs)
						}
					} else if !framing.OnlyCancellation(errs[1], framing.ErrJoinCapacity) || relayErrs[0] == nil || relayErrs[1] == nil {
						t.Fatal("exhausted peer CLOSE outcome", errs[1], relayErrs)
					}
				case "crossed-close":
					writeChunks(400, until)
					synctest.Wait()
					if cycles[0].marks != 2 || cycles[0].spends != 2 ||
						len(legs[0].holder.kinds(2)) != 2 || len(legs[0].relay.kinds(5)) != 2 {
						t.Fatal("crossed setup", cycles[0].marks, cycles[0].spends, len(legs[0].holder.kinds(2)), len(legs[0].relay.kinds(5)))
					}
					if limit, _, _, ok := state(); !ok || limit != second {
						t.Fatal("crossed relay increment", limit, ok)
					}
					if got := holderBalance(); got != first-uint64(617+legs[0].holder.cost()+legs[0].relay.cost()) {
						t.Fatal("crossed holder before return", got)
					}
					raw, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{0}})
					if err != nil {
						t.Fatal(err)
					}
					if _, err := legs[0].relay.Conn.Write(raw); err != nil {
						t.Fatal("inject crossed CLOSE", err)
					}
					synctest.Wait()
					release()
					synctest.Wait()
					errs, relayErrs, used, _ := finish(nil)
					if !framing.OnlyCancellation(errs[0], io.EOF) || used[0] != legs[0].charged+17 {
						t.Fatal("crossed result", errs[0], used[0], legs[0].charged)
					}
					if limit, _, _, ok := state(); !ok || limit != second {
						t.Fatal("crossed relay increment after return", limit, ok)
					}
					if got := holderBalance() + used[0]; got != second {
						t.Fatal("crossed holder increment", got)
					}
					if len(legs[0].holder.kinds(2)) != 2 || len(legs[0].relay.kinds(5)) != 2 ||
						errs[1] == nil || relayErrs[0] == nil || relayErrs[1] == nil {
						t.Fatal("crossed exchange or clean side", len(legs[0].holder.kinds(2)), len(legs[0].relay.kinds(5)), errs, relayErrs)
					}
				case "partial-write":
					writeChunks(400, until)
					synctest.Wait()
					if cycles[0].marks != 2 || cycles[0].spends != 1 ||
						len(legs[0].holder.kinds(2)) != 1 || len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("partial before release", cycles[0].marks, cycles[0].spends, len(legs[0].holder.kinds(2)), len(legs[0].relay.kinds(5)))
					}
					if limit, _, _, ok := state(); !ok || limit != first {
						t.Fatal("partial relay increment", limit, ok)
					}
					// Let every offer and grant for delivered bytes settle while
					// the second presentation is held, so the partial ADMIT write
					// alone crosses the seal.
					releasePartial()
					synctest.Wait()
					if cycles[0].marks != 2 || cycles[0].spends != 1 ||
						len(legs[0].holder.kinds(2)) != 2 || len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("partial setup", cycles[0].marks, cycles[0].spends, len(legs[0].holder.kinds(2)), len(legs[0].relay.kinds(5)))
					}
					if limit, _, _, ok := state(); !ok || limit != first {
						t.Fatal("partial relay retained increment", limit, ok)
					}
					if got := holderBalance(); got != first-uint64(617+legs[0].holder.cost()+legs[0].relay.cost()) {
						t.Fatal("partial holder view", got)
					}
					errs, relayErrs, used, _ := finish(nil)
					if !errors.Is(errs[0], io.ErrShortWrite) {
						t.Fatal("lost partial write failure", errs, relayErrs)
					}
					if cycles[0].spends != 1 || len(legs[0].relay.kinds(5)) != 1 ||
						holderBalance() != first-used[0] || errs[1] == nil || relayErrs[0] == nil || relayErrs[1] == nil {
						t.Fatal("partial write installed increment", cycles[0].spends, len(legs[0].relay.kinds(5)), holderBalance(), first-used[0], errs, relayErrs)
					}
				case "held-write":
					writeChunks(400, until)
					synctest.Wait()
					if cycles[0].marks != 2 || cycles[0].spends != 1 ||
						len(legs[0].holder.kinds(2)) != 2 || len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("held setup", cycles[0].marks, cycles[0].spends, len(legs[0].holder.kinds(2)), len(legs[0].relay.kinds(5)))
					}
					holderDone := make(chan struct{})
					go func() { legs[0].stream.Wait(); close(holderDone) }()
					legs[0].cancel()
					synctest.Wait()
					select {
					case <-holderDone:
						t.Fatal("holder returned before physical write returned")
					default:
					}
					if limit, _, _, ok := state(); !ok || limit != first {
						t.Fatal("held relay increment", limit, ok)
					}
					if cycles[0].spends != 1 || len(legs[0].relay.kinds(5)) != 1 {
						t.Fatal("held write installed increment", cycles[0].spends, len(legs[0].relay.kinds(5)))
					}
					release()
					synctest.Wait()
					select {
					case <-holderDone:
					default:
						t.Fatal("holder still waiting after physical write returned")
					}
					errs, relayErrs, used, _ := finish(nil)
					if !errors.Is(errs[0], io.ErrClosedPipe) || !errors.Is(errs[0], context.Canceled) {
						t.Fatal("lost held write failure", errs, relayErrs)
					}
					if cycles[0].spends != 1 || len(legs[0].relay.kinds(5)) != 1 ||
						holderBalance() != first-used[0] || relayErrs[0] == nil || relayErrs[1] == nil {
						t.Fatal("held write installed increment after return", cycles[0].spends, len(legs[0].relay.kinds(5)), holderBalance(), first-used[0], relayErrs)
					}
				}
				assertInitialBudget(t, q, 262208)
			})
		})
	}
}

func TestJoinLimitRefillPeerExhaustion(t *testing.T) {
	for sender := range 2 {
		for _, outcome := range []string{"before", "interrupted", "held", "owner", "late-owner"} {
			t.Run(fmt.Sprintf("sender%d/%s", sender, outcome), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					peerExhaustion(t, sender, outcome)
				})
			})
		}
	}
}

func peerExhaustion(t *testing.T, sender int, outcome string) {
	t.Helper()
	receiver := 1 - sender
	var limits [2]uint64
	limits[sender], limits[receiver] = smallSide, (16<<20)+21129
	var funding [2]refillLeg
	short := &framing.RefillShortage{Cause: errors.New("no local purchase")}
	owner := errors.New("preparation failed")
	interrupted, release := make(chan struct{}), make(chan struct{})
	held := outcome == "held" || outcome == "late-owner"
	failed := outcome == "owner" || outcome == "late-owner"
	calls := 0
	funding[receiver].present = func(ctx context.Context) ([]byte, error) {
		calls++
		if outcome != "before" {
			<-ctx.Done()
			close(interrupted)
			if held {
				<-release
			}
		}
		if failed {
			return nil, owner
		}
		return nil, short
	}
	p, q, legs := openLimitPair(t, limits, funding)
	x, y := legs[sender], legs[receiver]
	transferCoveredRange(t, x, y)
	if n, err := x.stream.Write([]byte{1}); n != 0 || !errors.Is(err, framing.ErrJoinCapacity) {
		t.Fatal("sender exhaustion", n, err)
	}
	synctest.Wait()
	if outcome != "before" {
		select {
		case <-interrupted:
		default:
			t.Error("active preparation after CLOSE")
		}
	}
	if held {
		assertInitialBudget(t, y.queue, 0)
		close(release)
	}
	for _, l := range legs {
		<-l.joined
		l.stream.Wait()
	}
	if calls != 1 || len(p.entries) != 0 {
		t.Fatal("preparation count or retained pair", calls)
	}
	for i, l := range legs {
		used, err := l.stream.Wait()
		want := uint64(304524)
		if i == receiver {
			want = 304483
		}
		if i == receiver && failed {
			if !errors.Is(err, framing.ErrJoinCapacity) || !errors.Is(err, owner) {
				t.Fatal("lost peer or owner error", err)
			}
		} else if !framing.OnlyCancellation(err, framing.ErrJoinCapacity) {
			t.Fatal("expected only peer exhaustion", i, err)
		}
		terminal := l.relay.kinds(9)
		if len(terminal) != 1 || terminal[0][16] != 2 || len(l.holder.kinds(2)) != 0 || len(l.relay.kinds(5)) != 0 ||
			used != want || l.charged != want || 617+l.holder.cost()+l.relay.cost() != want {
			t.Fatal("unexpected exchange or terminal charge", i, used, l.charged, want)
		}
		l.cap.Release()
		assertInitialBudget(t, l.queue, 327744)
	}
	assertInitialBudget(t, q, 262208)
}

func transferCoveredRange(t *testing.T, x, y *limitLeg) {
	t.Helper()
	for range 4 {
		transferBody(t, x, y, 65520)
	}
	transferBody(t, x, y, 21113)
}

// The receiver has seen ACCEPT on its own account. The sender has no
// purchase permission and exhausts the last partial grant on its side.
func TestJoinLimitRefillAcceptedAtExhaustion(t *testing.T) {
	for sender := range 2 {
		for _, early := range []bool{true, false} {
			t.Run(fmt.Sprintf("sender%d/returnFirst=%t", sender, early), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					receiver := 1 - sender
					limits, funding, f := localFunding(receiver)
					limits[sender], limits[receiver] = smallSide, (16<<20)+21129
					p, q, legs := openLimitPair(t, limits, funding)
					x, y := legs[sender], legs[receiver]
					side := p.entries[[32]byte{4}].sides[receiver]
					transferCoveredRange(t, x, y)
					release := make(chan struct{})
					y.holder.returnAdmit = release
					close(f.mark)
					close(f.spend)
					synctest.Wait()
					if len(y.holder.kinds(2)) != 1 || len(y.relay.kinds(5)) != 1 || side.limit != limits[receiver]+(32<<20) {
						t.Fatal("missing receiver exchange")
					}
					if early {
						close(release)
						synctest.Wait()
					}
					if n, err := x.stream.Write([]byte{1}); n != 0 || !errors.Is(err, framing.ErrJoinCapacity) {
						t.Fatal("sender exhaustion", n, err)
					}
					synctest.Wait()
					if got := y.relay.kinds(9); len(got) != 1 || got[0][16] != 2 {
						t.Fatal("missing CLOSE(2)")
					}
					if !early {
						assertInitialBudget(t, y.queue, 0)
						close(release)
					}
					for i, l := range legs {
						<-l.joined
						used, err := l.stream.Wait()
						want := uint64(304524)
						if i == receiver {
							want = 304483 + 371 + 21
						}
						if !framing.OnlyCancellation(err, framing.ErrJoinCapacity) ||
							used != want || l.charged != want || 617+l.holder.cost()+l.relay.cost() != want {
							t.Fatal("terminal", i, err, used, l.charged, want)
						}
						l.cap.Release()
						assertInitialBudget(t, l.queue, 327744)
					}
					if f.marks != 1 || f.spends != 1 || len(p.entries) != 0 {
						t.Fatal("repeated exchange or retained pair")
					}
					assertInitialBudget(t, q, 262208)
				})
			})
		}
	}
}

// One covered byte and two EOFs need no purchase. Finish from either holder
// must retire the same preparation, even if its owner returns after CLOSE.
func TestJoinLimitRefillPaidFinish(t *testing.T) {
	for low := range 2 {
		for first := range 2 {
			for _, outcome := range []string{
				"short-before", "short-at", "short-late", "cancel", "unused",
				"owner", "mixed", "token", "deadline",
			} {
				t.Run(fmt.Sprintf("low%d/first%d/%s", low, first, outcome), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						paidFinish(t, low, first, outcome)
					})
				})
			}
		}
	}
}

func paidFinish(t *testing.T, low, first int, outcome string) {
	t.Helper()
	limits, funding, f := localFunding(low)
	short := &framing.RefillShortage{Cause: errors.New("no stock before presentation")}
	owner := errors.New("owner failed")
	interrupted, release := make(chan struct{}), make(chan struct{})
	var wantErr error
	switch outcome {
	case "owner", "mixed":
		wantErr = owner
	case "token":
		wantErr = short
	case "deadline":
		wantErr = context.DeadlineExceeded
	}
	funding[low].present = func(ctx context.Context) ([]byte, error) {
		f.marks++
		if outcome == "short-before" {
			return nil, short
		}
		<-ctx.Done()
		close(interrupted)
		if outcome == "short-at" {
			return nil, short
		}
		<-release
		switch outcome {
		case "short-late":
			return nil, short
		case "unused":
			return make([]byte, 354), nil
		case "owner":
			return nil, owner
		case "mixed":
			return nil, errors.Join(ctx.Err(), short, owner)
		case "token":
			return make([]byte, 354), short
		case "deadline":
			return nil, context.DeadlineExceeded
		default:
			return nil, ctx.Err()
		}
	}
	p, q, legs := openLimitPair(t, limits, funding)
	transferBody(t, legs[0], legs[1], 1)
	if f.marks != 1 || f.spends != 0 {
		t.Fatal("preparation did not start exactly once")
	}
	for _, leg := range legs {
		if err := leg.stream.CloseWrite(); err != nil {
			t.Fatal("EOF", err)
		}
	}
	for _, leg := range legs {
		if _, err := leg.stream.Read(make([]byte, 1)); err != io.EOF {
			t.Fatal("missing EOF", err)
		}
	}
	synctest.Wait()
	finished := make(chan error, 1)
	go func() { finished <- legs[first].stream.Finish() }()
	waited := make(chan struct{})
	go func() { legs[low].stream.Wait(); close(waited) }()
	synctest.Wait()
	if outcome != "short-before" {
		select {
		case <-interrupted:
		default:
			t.Error("preparation still active")
		}
		if outcome != "short-at" {
			select {
			case <-waited:
				t.Error("Wait returned before the owner")
			default:
			}
			assertInitialBudget(t, legs[low].queue, 0)
		}
	}
	close(release)
	<-waited
	if err := <-finished; err != nil && !framing.OnlyCancellation(err, io.EOF) {
		if first != low || wantErr == nil || !errors.Is(err, wantErr) {
			t.Fatal("Finish", err)
		}
	}
	for i, leg := range legs {
		<-leg.joined
		used, err := leg.stream.Wait()
		if i == low && wantErr != nil {
			if !errors.Is(err, wantErr) {
				t.Fatal("lost owner error", err)
			}
		} else if !framing.OnlyCancellation(err, io.EOF) {
			t.Fatal("expected clean EOF", err)
		}
		want := uint64(21129 + 17 + 2*16 + 17)
		if i == first {
			want += 17
		}
		if leg.err != nil || used != want || leg.charged != want || 617+leg.holder.cost()+leg.relay.cost() != want ||
			len(leg.holder.kinds(2)) != 0 || len(leg.relay.kinds(5)) != 0 {
			t.Fatal("terminal charges", used, leg.charged, want, leg.err)
		}
		leg.cap.Release()
		assertInitialBudget(t, leg.queue, 327744)
	}
	if f.marks != 1 || f.spends != 0 || len(p.entries) != 0 {
		t.Fatal("unexpected purchase or retained pair")
	}
	assertInitialBudget(t, q, 262208)
}

func TestJoinLimitRefillStop(t *testing.T) {
	for _, stage := range []string{"owner", "selected", "deadline", "wrong-balance", "duplicate"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				limits, funding, f := localFunding(0)
				release := make(chan struct{})
				if stage == "owner" || stage == "wrong-balance" {
					funding[0].receive = func(ctx context.Context, remaining uint64, token []byte) (uint64, error) {
						f.spends++
						<-release
						if stage == "wrong-balance" {
							return 32 << 20, nil
						}
						return remaining + (32 << 20), nil
					}
				}
				p, q, legs := openLimitPair(t, limits, funding)
				x, y := legs[0], legs[1]
				for range 4 {
					transferBody(t, x, y, 65520)
				}
				close(f.mark)
				synctest.Wait()
				done := make(chan error, 1)
				go func() { _, err := x.stream.Write([]byte{7}); done <- err }()
				synctest.Wait()
				s := p.entries[[32]byte{4}].sides[0]
				if f.spends != 1 || len(x.holder.kinds(16)) != 1 || s.limit != smallSide || len(done) != 0 {
					t.Fatal("missing wait")
				}
				for _, l := range legs {
					l.cap.Release()
				}
				switch stage {
				case "duplicate":
					// A second ADMIT header on the live leg cannot acquire
					// another callback, even while the first is outstanding.
					_, err := x.holder.Conn.Write(x.holder.kinds(2)[0][:16])
					if err != nil {
						t.Fatal(err)
					}
				case "wrong-balance":
					close(release)
				default:
					if stage != "owner" {
						gateOffers(x.relay, 5, release)
						close(f.spend)
						synctest.Wait()
						if len(x.relay.kinds(5)) != 1 || s.limit != smallSide+(32<<20) {
							t.Fatal("ACCEPT not selected")
						}
					}
					if stage == "deadline" {
						time.Sleep(time.Minute)
					} else {
						x.cancel()
					}
					synctest.Wait()
					assertInitialBudget(t, q, 0)
					if !s.pair.sealed || s.transfer == nil || s.transfer.cover.Protected == 0 || len(x.holder.kinds(6)) != 4 {
						t.Fatal("released or resumed before physical join")
					}
					close(release)
				}
				if err := <-done; err == nil {
					t.Fatal("resumed after stop")
				}
				for _, l := range legs {
					<-l.joined
					if l.err == nil {
						t.Fatal("clean pair after failure")
					}
					if _, err := l.stream.Wait(); err == nil {
						t.Fatal("clean holder after failure")
					}
					assertInitialBudget(t, l.queue, 327744)
				}
				assertInitialBudget(t, q, 262208)
				if f.spends != 1 || f.marks != 1 || len(x.holder.kinds(6)) != 4 || len(x.relay.kinds(15)) != 0 ||
					(stage != "selected" && stage != "deadline" && (s.limit != smallSide || len(x.relay.kinds(5)) != 0)) {
					t.Fatal("late effect", s.limit)
				}
			})
		})
	}
}
