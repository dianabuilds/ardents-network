package pairing

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

// Only an actual read interrupted by our deadline can be an expected second
// pump result. A protocol/authority refusal or an unrelated joined error is
// never normalized merely because cleanup has started.
type joinReadFailure struct{ cause error }

func (e *joinReadFailure) Error() string { return e.cause.Error() }
func (e *joinReadFailure) Unwrap() error { return e.cause }

// These outcomes are minted by this pair's accounting lock. Only a refusal
// before the next header starts is ordinary pump retirement. A started frame
// must still join its bounded body and validate it; retirement grants no data.
type joinPairSealed struct{}

func (*joinPairSealed) Error() string { return "route JOIN ended" }

type joinHeaderRetirement struct{}

func (*joinHeaderRetirement) Error() string { return "route JOIN read sealed before header" }

func joinReadDeadlineOnly(err error) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !joinReadDeadlineOnly(child) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return joinReadDeadlineOnly(wrapped.Unwrap())
	}
	return err == os.ErrDeadlineExceeded
}

func (s *joinSide) account(n uint64, terminal bool) (uint64, error) {
	if err := s.current(); err != nil {
		return 0, err
	}
	p := s.pair
	if p != nil {
		p.owner.mu.Lock()
		defer p.owner.mu.Unlock()
	}
	return s.accountLocked(n, terminal)
}

func (s *joinSide) accountLocked(n uint64, terminal bool) (uint64, error) {
	if err := s.currentCaller(); err != nil {
		return 0, err
	}
	if s.pair != nil && s.pair.sealed && !terminal {
		return 0, &joinPairSealed{}
	}
	if s.used > s.limit || n > s.limit-s.used {
		return 0, errors.New("route JOIN allowance exhausted")
	}
	s.used += n
	return s.used, nil
}

// Failed physical deadline operations survive the receiving owner's terminal
// result even if subsequent interruption and Close succeed. Paired failures
// use the pair lock because an interrupted writer may finish concurrently.
func (s *joinSide) deadline(end time.Time, writeOnly bool) error {
	control := false
	if writeOnly && s.pair != nil {
		s.pair.owner.mu.Lock()
		control = s.activeKind == ardp.KindCredit
		s.pair.owner.mu.Unlock()
	}
	var output framing.FrameOutput
	if control {
		output = framing.BoundControlOutput(s.conn, end)
	} else {
		output = framing.SetFrameDeadline(s.conn, end, writeOnly)
	}
	if err := output.PhysicalFailure(); err != nil {
		if s.pair == nil {
			s.physicalErr = errors.Join(s.physicalErr, err)
		} else {
			s.pair.owner.mu.Lock()
			s.pair.interruptErr = errors.Join(s.pair.interruptErr, err)
			s.pair.owner.mu.Unlock()
		}
	}
	return output.Err()
}

// A canonical unmatched request receives the same fixed-size local outcome;
// it never joins, mutates or cancels an already retained side.
func (s *joinSide) refuse() error {
	body, err := ardp.EncodeJoinResult(s.request.Nonce, ardp.JoinResult{Status: 1})
	if err != nil {
		return err
	}
	defer clear(body)
	return s.writeFrame(ardp.Frame{Kind: ardp.KindResult, Lane: 1, Body: body})
}

type relayFrame struct {
	ardp.Frame
	wire    []byte
	witness uint64
}

func (s *joinSide) readFrame(buffer []byte) (relayFrame, error) {
	header := buffer[:ardp.HeaderSize]
	if _, err := s.account(ardp.HeaderSize, false); err != nil {
		if _, sealed := err.(*joinPairSealed); sealed {
			return relayFrame{}, &joinHeaderRetirement{}
		}
		return relayFrame{}, err
	}
	if _, err := io.ReadFull(s.conn, header); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return relayFrame{}, &joinReadFailure{cause: err}
	}
	lane := binary.BigEndian.Uint32(header[8:12])
	refill := lane == 0 && (s.refill != nil && header[6] == ardp.KindAdmit || s.renew != nil && header[6] == ardp.KindForwardRenew)
	if !ardp.ValidJoinHeader(header) || (lane != 1 && !refill) {
		return relayFrame{}, errors.New("route JOIN frame header invalid")
	}
	length := binary.BigEndian.Uint32(header[12:16])
	// The original header reservation preceded sealing. CLOSE and CREDIT may
	// join their bounded control bodies; pump still validates the whole frame
	// and refuses new credit effects after seal. Payload cannot continue.
	witness, err := s.account(uint64(length), header[6] == ardp.KindClose || header[6] == ardp.KindCredit)
	if err != nil {
		return relayFrame{}, err
	}
	wire := buffer[:ardp.HeaderSize+int(length)]
	f := ardp.Frame{Kind: header[6], Lane: lane, Body: wire[ardp.HeaderSize:]}
	if _, err := io.ReadFull(s.conn, f.Body); err != nil {
		return relayFrame{}, &joinReadFailure{cause: err}
	}
	if !ardp.ValidJoinFrame(f) {
		return relayFrame{}, errors.New("route JOIN frame invalid")
	}
	return relayFrame{Frame: f, wire: wire, witness: witness}, nil
}

// Each side serializes its own refill response with relayed frames from the
// opposite pump. The original result precedes both pumps and the terminal
// follows their join. Never hold the pair state lock across a physical write.
func (s *joinSide) writeFrame(f ardp.Frame) error {
	return s.write(f, nil)
}

func (s *joinSide) write(f ardp.Frame, wire []byte) error {
	before := s.servedOutput.Load()
	if err := s.current(); err != nil {
		return err
	}

	// Only prepared writers claim a place, in arrival order. The relay can
	// keep writing during refill preparation, and cannot pass a ready ACK.
	s.outputMu.Lock()
	turn := s.nextOutput
	s.nextOutput++
	if turn != s.servedOutput.Load() && s.outputReady == nil {
		s.outputReady = sync.NewCond(&s.outputMu)
	}
	for turn != s.servedOutput.Load() {
		s.outputReady.Wait()
	}
	s.outputMu.Unlock()
	defer func() {
		s.outputMu.Lock()
		s.servedOutput.Add(1)
		if s.outputReady != nil {
			s.outputReady.Broadcast()
		}
		s.outputMu.Unlock()
	}()

	// A preceding output makes the selected writer reobserve before it can
	// account the frame. Its place is already fixed through physical join.
	if turn != before {
		if err := s.current(); err != nil {
			return err
		}
	}
	cost := uint64(ardp.HeaderSize + len(f.Body))
	terminal := f.Kind == ardp.KindClose
	if p := s.pair; p != nil {
		p.owner.mu.Lock()
		_, err := s.accountLocked(cost, terminal)
		if err == nil {
			s.activeKind = f.Kind
		}
		p.owner.mu.Unlock()
		if err != nil {
			return err
		}
		defer func() {
			p.owner.mu.Lock()
			s.activeKind = 0
			p.owner.mu.Unlock()
		}()
	} else if _, err := s.accountLocked(cost, terminal); err != nil {
		return err
	}
	var output framing.FrameOutput
	if wire == nil {
		output = framing.WriteFrame(s.conn, f)
	} else {
		output = framing.WriteRelayedJoinFrame(s.conn, wire)
	}
	s.physicalErr = errors.Join(s.physicalErr, output.PhysicalFailure())
	return output.Err()
}

// The pump lends one bounded copy of the paid ADMIT to its own side's worker.
// Until the worker returns the ACK, another exchange on this side is invalid.
func (s *joinSide) startRefill(witness uint64, frame ardp.Frame) error {
	body := frame.Body
	if frame.Kind == ardp.KindAdmit && (len(body) != 355 || body[0] != 2 || s.refill == nil) || frame.Kind == ardp.KindForwardRenew && s.renew == nil {
		return errors.New("invalid JOIN replenishment")
	}
	p := s.pair
	p.owner.mu.Lock()
	if p.sealed || s.limit <= witness {
		p.owner.mu.Unlock()
		return errors.New("JOIN has no remaining refill allowance")
	}
	var commitment [32]byte
	if frame.Kind == ardp.KindForwardRenew {
		commitment = sha256.Sum256(body)
	}
	if s.cancelRefill != nil {
		if frame.Kind == ardp.KindForwardRenew && commitment == s.renewing {
			s.repeat = true
			p.owner.mu.Unlock()
			return nil
		}
		p.owner.mu.Unlock()
		return errors.New("JOIN replenishment already in progress")
	}
	remaining := s.limit - witness
	ctx, cancel := context.WithCancel(s.ctx)
	s.cancelRefill = cancel
	s.renewing = commitment
	frame.Body = append([]byte(nil), body...)
	p.refills.Add(1)
	p.owner.mu.Unlock()
	go func() {
		defer p.refills.Done()
		defer clear(frame.Body)
		defer cancel()
		for {
			err := s.acceptRefill(ctx, witness, remaining, frame)
			p.owner.mu.Lock()
			if err == nil && !p.sealed && s.repeat {
				s.repeat = false
				p.owner.mu.Unlock()
				continue
			}
			s.cancelRefill = nil
			s.repeat = false
			s.renewing = [32]byte{}
			_, sealed := err.(*joinPairSealed)
			if err != nil && !sealed && !framing.OnlyCancellation(err, ctx.Err()) {
				p.refillErr = errors.Join(p.refillErr, err)
				p.sealLocked(nil)
			}
			p.owner.mu.Unlock()
			return
		}
	}()
	return nil
}

// Charge intervening traffic against the replacement at the ADMIT's original
// accounting position. ACK still shares the exact side's serialized writer.
func (s *joinSide) acceptRefill(ctx context.Context, witness, remaining uint64, frame ardp.Frame) error {
	if err := errors.Join(ctx.Err(), s.current(), ctx.Err()); err != nil {
		return err
	}
	var allowance uint64
	var ack ardp.Frame
	var err error
	var replay bool
	if frame.Kind == ardp.KindForwardRenew {
		var receipt ardp.ForwardReceipt
		receipt, replay, err = s.renew(ctx, remaining, frame)
		if err == nil {
			ack, err = receipt.Frame()
		}
		if err == nil && !receipt.Until.Equal(s.confirmedEnd()) {
			if replay || receipt.Bytes == 0 || !receipt.Until.After(s.confirmedEnd()) {
				return errors.New("JOIN receipt differs from confirmed time")
			}
			// The receiving owner verified the token, retained provider
			// capacity and installed this side's exact lower Carrier lane.
			// The opposite side remains independently bounded.
			if err = s.current(); err == nil {
				until := receipt.Until
				s.successorEnd.Store(&until)
			}
		}
		allowance = receipt.Bytes
	} else {
		if s.sequenced {
			return errors.New("unsequenced refill after JOIN receipt")
		}
		allowance, err = s.refill(ctx, remaining, frame.Body[1:])
		if err == nil {
			ack, err = ardp.AcceptFrame(0, framing.Window)
		}
	}
	if err := errors.Join(err, ctx.Err(), s.current()); err != nil {
		return err
	}
	p := s.pair
	p.owner.mu.Lock()
	if p.sealed {
		p.owner.mu.Unlock()
		return &joinPairSealed{}
	}
	if replay || frame.Kind == ardp.KindForwardRenew && allowance == 0 {
		s.sequenced = true
		p.owner.mu.Unlock()
		return s.writeFrame(ack)
	}
	if allowance == 0 || witness > math.MaxUint64-allowance || s.used > witness+allowance {
		p.owner.mu.Unlock()
		return errors.New("JOIN replenishment no longer current")
	}
	s.limit = witness + allowance
	s.sequenced = frame.Kind == ardp.KindForwardRenew
	p.owner.mu.Unlock()
	return s.writeFrame(ack)
}

type joinPumpResult struct {
	err      error
	write    bool
	terminal bool
	status   byte
}

func (s *joinSide) pump(peer *joinSide) joinPumpResult {
	// Capacity retains this original buffer until both pumps have joined.
	// The next read cannot overwrite bytes still inside a physical write.
	buffer := make([]byte, ardp.HeaderSize+ardp.MaximumJoinBytes)
	defer clear(buffer)
	for {
		f, err := s.readFrame(buffer)
		if err != nil {
			if _, sealed := err.(*joinHeaderRetirement); sealed {
				return joinPumpResult{}
			}
			return joinPumpResult{err: err}
		}
		if f.Lane == 0 {
			err := s.startRefill(f.witness, f.Frame)
			clear(f.Body)
			if err != nil {
				return joinPumpResult{err: err}
			}
			continue
		}
		p := s.pair
		if f.Kind == ardp.KindCredit {
			// The actual body read can overlap revocation. A joined control
			// cannot discharge its original caller or authority failure.
			if err := s.current(); err != nil {
				return joinPumpResult{err: err}
			}
		}
		p.owner.mu.Lock()
		if p.sealed && f.Kind != ardp.KindClose && f.Kind != ardp.KindCredit {
			p.owner.mu.Unlock()
			return joinPumpResult{err: errors.New("route JOIN ended")}
		}
		switch f.Kind {
		case ardp.KindBytes:
			if s.eof || uint32(len(f.Body)) > s.credit {
				err = errors.New("route JOIN receive credit exceeded")
			} else {
				s.credit -= uint32(len(f.Body))
			}
		case ardp.KindCredit:
			n := binary.BigEndian.Uint32(f.Body)
			if n == 0 || peer.credit > s.request.ReceiveCredit || n > s.request.ReceiveCredit-peer.credit {
				err = errors.New("route JOIN credit exceeds consumption")
			} else {
				if p.sealed {
					// The header started while live, but this validated control
					// now belongs only to joining. Grant and forward nothing.
					p.owner.mu.Unlock()
					return joinPumpResult{}
				}
				peer.credit += n
			}
		case ardp.KindEOF:
			if s.eof {
				err = errors.New("route JOIN repeated directional EOF")
			} else {
				s.eof = true
			}
		case ardp.KindClose:
			p.owner.mu.Unlock()
			return joinPumpResult{terminal: true, status: f.Body[0]}
		default:
			err = errors.New("route JOIN operation after activation")
		}
		p.owner.mu.Unlock()
		if err != nil {
			return joinPumpResult{err: err}
		}
		if err := peer.write(f.Frame, f.wire); err != nil {
			// The original input was validated while live, but opposite CLOSE
			// can seal its recipient before output accounting. Only this exact
			// lock-minted refusal proves that CREDIT never entered TLS/Carrier
			// output. Join it without suppressing the pair's terminal frames;
			// authority loss and failed started writes retain their errors.
			if _, sealed := err.(*joinPairSealed); sealed && f.Kind == ardp.KindCredit {
				return joinPumpResult{}
			}
			return joinPumpResult{err: err, write: true}
		}
		// A selected write may finish during terminal retirement. Do not
		// start another read after that exact pair has synchronously sealed.
		p.owner.mu.Lock()
		sealed := p.sealed
		p.owner.mu.Unlock()
		if sealed {
			return joinPumpResult{}
		}
	}
}

// A verified peer terminal interrupts input and payload immediately, but an
// already selected CREDIT retains the earlier original/one-second write bound.
// No observer, physical operation or wait runs under the pair lock.
func (s *joinSide) interruptRelay() error {
	s.pair.owner.mu.Lock()
	credit := s.activeKind == ardp.KindCredit
	s.pair.owner.mu.Unlock()
	if !credit {
		err := s.interruptPhysical()
		if err != nil {
			s.pair.owner.mu.Lock()
			s.pair.interruptErr = errors.Join(s.pair.interruptErr, err)
			s.pair.owner.mu.Unlock()
		}
		return err
	}
	now := time.Now()
	readErr := s.conn.SetReadDeadline(now)
	if readErr != nil {
		s.pair.owner.mu.Lock()
		s.pair.interruptErr = errors.Join(s.pair.interruptErr, readErr)
		s.pair.owner.mu.Unlock()
	}
	return errors.Join(readErr, s.deadline(framing.MinDeadline(s.confirmedEnd(), now.Add(time.Second)), true))
}

func (p *joinPair) relay(sides [2]*joinSide) {
	completed := make(chan joinPumpResult, 2)
	go func() { completed <- sides[0].pump(sides[1]) }()
	go func() { completed <- sides[1].pump(sides[0]) }()
	var first joinPumpResult
	select {
	case first = <-completed:
	case <-p.stopped:
		p.stop(nil)
		<-completed
		<-completed
		p.joinRefills()
		return
	}
	if !first.terminal {
		p.stop(first.err)
		<-completed
		p.joinRefills()
		return
	}
	p.owner.mu.Lock()
	var cause error
	if first.status != 0 {
		cause = errors.New("route JOIN peer refused")
	}
	p.sealLocked(cause)
	p.owner.mu.Unlock()
	// Seal before interrupting both pumps. A directional EOF never reaches
	// this path. Physical write failure remains visible even during cleanup.
	interrupted := true
	for _, s := range sides {
		if err := s.interruptRelay(); err != nil {
			interrupted = false
			p.owner.mu.Lock()
			p.err = errors.Join(p.err, err)
			p.owner.mu.Unlock()
		}
	}
	second := <-completed
	refillErr := p.joinRefills()
	secondErr := second.err
	if second.terminal && second.status != 0 {
		secondErr = errors.Join(secondErr, errors.New("route JOIN opposite peer refused"))
	}
	if read, ok := secondErr.(*joinReadFailure); ok && interrupted && joinReadDeadlineOnly(read.cause) {
		secondErr = nil
	}
	if secondErr != nil {
		p.owner.mu.Lock()
		p.err = errors.Join(p.err, secondErr)
		p.owner.mu.Unlock()
	}
	if sides[0].physicalErr != nil || sides[1].physicalErr != nil || secondErr != nil || refillErr != nil {
		// A damaged framing boundary admits no later encoded output. Retire
		// physically, preserving the already joined failure, instead of trying
		// to manufacture a terminal success after a partial frame.
		return
	}
	// Only joined writers may emit terminal frames. Their old absolute bounds
	// still apply; no failed started write becomes a clean terminal result.
	for _, s := range sides {
		end := framing.MinDeadline(s.confirmedEnd(), time.Now().Add(time.Second))
		err := s.deadline(end, true)
		if err == nil {
			p.owner.mu.Lock()
			s.terminalOut = true
			p.owner.mu.Unlock()
			err = s.writeFrame(ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{first.status}})
		}
		if err != nil {
			p.owner.mu.Lock()
			p.err = errors.Join(p.err, err)
			p.owner.mu.Unlock()
			// No later side may receive successful terminal output after this
			// physical boundary failed during terminal emission itself.
			break
		}
	}
}

// The pumps are already joined, so no further ADMIT can start a worker.
func (p *joinPair) joinRefills() error {
	p.refills.Wait()
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	p.err = errors.Join(p.err, p.refillErr)
	return p.refillErr
}
