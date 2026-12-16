package prefix

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
)

func TestIssuerHolderCopyBudget(t *testing.T) {
	issued := admission.ClosedTokenBatchResult{Status: admission.ClosedTokenIssued}
	for range admission.MaximumBatchTokens {
		issued.Signatures = append(issued.Signatures, bytes.Repeat([]byte{1}, admission.BlindSignatureSize))
	}
	raw, err := admission.EncodeClosedTokenBatchResult(issued)
	if err != nil {
		t.Fatal(err)
	}
	result, err := admission.DecodeClosedTokenBatchResult(raw)
	if err != nil {
		t.Fatal(err)
	}
	total := len(ardp.IssuerFrame{})
	for _, signature := range result.Signatures {
		total += cap(signature)
	}
	if total != 24592 || holderCopyBytes(ardp.PurposeIssuer) != uint64(total) || holderCopyBytes(ardp.PurposeAuthorization) != 73792 {
		t.Fatal("holder copy allowances differ from buffer capacities", total)
	}
}

func checkIssuerHeld(t *testing.T, q *framing.Budget, held uint64) {
	t.Helper()
	release, err := q.HoldChild(4<<20 - held)
	if err != nil {
		t.Errorf("more than %d bytes held: %v", held, err)
		return
	}
	defer release()
	if extra, err := q.HoldChild(1); err == nil {
		extra()
		t.Errorf("fewer than %d bytes held", held)
	}
}

func TestIssueLowerTerminal(t *testing.T) {
	for _, terminal := range []string{"preparation-refused", "cancel", "peer-eof-and-close", "peer-refusal", "extra-byte"} {
		t.Run(terminal, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { testIssueLowerTerminal(t, terminal) })
		})
	}
}

// The pipe carries actual multiplexed Route frames and inner role TLS. The
// test peer returns canonical Unavailable, so no Stock or token is accepted.
func testIssueLowerTerminal(t *testing.T, terminal string) {
	t.Helper()
	prefix, _, peer, _, cleanup := terminalPhysicalPrefix(t)
	defer cleanup()
	certificate, key := roleLaneCertificate(t)
	leg, _, view := recipientResolutionFixture(t, key)
	end := time.Now().Add(20 * time.Second).UTC().Truncate(time.Second)
	prefix.config = Config{
		Deadline: end,
		Leg:      leg,
		Current:  func() (network.RuntimeView, error) { return view, nil },
		Present:  func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil },
	}
	if terminal == "preparation-refused" {
		cause := errors.New("preparation refused")
		var borrowed []byte
		err := prefix.Issue(t.Context(), end, func(binding IssuerBinding) (IssuerBatch, error) {
			checkIssuerHeld(t, prefix.queues, 24592)
			borrowed = binding.RequestBuffer
			copy(borrowed, "incomplete")
			return IssuerBatch{}, cause
		})
		if !errors.Is(err, cause) || !bytes.Equal(borrowed, make([]byte, 16351)) {
			t.Fatal("preparation refusal lost its cause or retained request bytes", err)
		}
		checkIssuerHeld(t, prefix.queues, 0)
		return
	}
	request := []byte("Issuer transport fixture request")
	payload, err := admission.EncodeClosedTokenBatchResult(admission.ClosedTokenBatchResult{Status: admission.ClosedTokenUnavailable})
	if err != nil {
		t.Fatal(err)
	}
	lowerEOF := make(chan error, 1)
	finish := make(chan struct{})
	retirePeer := make(chan struct{})
	receiver := framing.Prepare(t.Context(), peer, end, 32<<20, nil, true, framing.NewBudget(4<<20), framing.Handlers{
		Open: func(ctx context.Context, lane *framing.Lane, _ []byte) error {
			err := exchangeIssuerFixture(ctx, lane, certificate, end, request, payload)
			lowerEOF <- err
			if err != nil {
				return err
			}
			<-finish
			switch terminal {
			case "peer-eof-and-close":
				return errors.Join(lane.CloseWrite(), lane.Close())
			case "peer-refusal":
				return lane.CloseRefused()
			case "extra-byte":
				_, err := lane.Write([]byte{1})
				<-retirePeer
				return err
			default:
				return nil
			}
		},
	})
	receiver.Start()
	defer receiver.Close()
	defer close(retirePeer)
	finishPeer := sync.OnceFunc(func() { close(finish) })
	defer finishPeer()
	caller, cancel := context.WithCancel(t.Context())
	defer cancel()
	type completion struct {
		payload []byte
		err     error
	}
	// Keep a test-only view to observe reuse and erasure after Issue returns.
	var viewOfFrame []byte
	completed := make(chan completion, 1)
	result := make(chan error, 1)
	go func() {
		result <- prefix.Issue(caller, end, func(binding IssuerBinding) (IssuerBatch, error) {
			viewOfFrame = binding.RequestBuffer
			checkIssuerHeld(t, prefix.queues, 24592)
			return IssuerBatch{
				RequestSize: copy(binding.RequestBuffer, request), Deadline: end,
				Complete: func(body []byte, exchangeErr error, _ func() error) error {
					checkIssuerHeld(t, prefix.queues, 24592)
					if len(body) == 0 || &body[0] != &viewOfFrame[4] {
						t.Error("completion lost original result storage")
					}
					completed <- completion{bytes.Clone(body), exchangeErr}
					return nil
				},
			}, nil
		})
	}()
	select {
	case err := <-lowerEOF:
		if err != nil {
			t.Fatal("did not observe the holder's lower EOF after the TLS exchange", err)
		}
	case err := <-result:
		t.Fatal("Issuer returned before the holder's lower EOF was observed", err)
	}
	synctest.Wait()
	checkIssuerHeld(t, prefix.queues, 24592+16<<10)
	select {
	case err := <-result:
		t.Fatal("Issue returned before the peer sent its terminal", err)
	case <-completed:
		t.Fatal("Issue called Stock completion before the peer sent its terminal")
	default:
	}
	if terminal == "cancel" {
		cancel()
	} else {
		finishPeer()
	}
	if err := <-result; !validIssuerTerminalResult(terminal, err) {
		t.Errorf("Issue result for %s = %v", terminal, err)
	}
	if got := <-completed; !bytes.Equal(got.payload, payload) || !validIssuerTerminalResult(terminal, got.err) {
		t.Errorf("Stock completion for %s: expected payload=%t, error=%v", terminal, bytes.Equal(got.payload, payload), got.err)
	}
	if !bytes.Equal(viewOfFrame, make([]byte, 16351)) {
		t.Error("holder retained original exchange bytes")
	}
	synctest.Wait()
	checkIssuerHeld(t, prefix.queues, 0)
}

func validIssuerTerminalResult(terminal string, err error) bool {
	switch terminal {
	case "cancel":
		return framing.OnlyCancellation(err, context.Canceled)
	case "peer-eof-and-close":
		return err == nil
	case "peer-refusal":
		return err != nil && strings.Contains(err.Error(), "route peer refused lane")
	case "extra-byte":
		return err != nil && strings.Contains(err.Error(), "route issuer lower peer terminal required")
	}
	return false
}

func exchangeIssuerFixture(ctx context.Context, lane *framing.Lane, certificate tls.Certificate, end time.Time, request, payload []byte) error {
	if err := lane.BeginRole(); err != nil {
		return err
	}
	secured, err := roletls.AcceptRole(ctx, lane, certificate, end)
	if err != nil {
		return err
	}
	hello, err := framing.ReadHello(secured)
	if err != nil || hello.Purpose != ardp.PurposeIssuer {
		return errors.Join(errors.New("expected Issuer HELLO"), err)
	}
	if frame, err := ardp.ReadFrame(secured); err != nil || frame.Kind != ardp.KindAdmit || len(frame.Body) != 355 {
		return errors.Join(errors.New("expected Issuer ADMIT"), err)
	}
	if err := framing.Accept(secured); err != nil {
		return err
	}
	frame, err := ardp.ReadFrame(secured)
	if err != nil || frame.Kind != ardp.KindOperation {
		return errors.Join(errors.New("expected Issuer operation"), err)
	}
	nonce, padded, err := ardp.DecodeIssuerRequest(frame.Body)
	if err != nil || !bytes.Equal(bytes.TrimRight(padded, "\x00"), request) {
		return errors.Join(errors.New("Issuer operation changed request bytes"), err)
	}
	body, err := ardp.EncodeIssuerResult(nonce, 1, payload)
	if err != nil {
		return err
	}
	if err := ardp.WriteFrame(secured, ardp.Frame{Kind: ardp.KindResult, Body: body}); err != nil {
		return err
	}
	if err := secured.CloseWrite(); err != nil {
		return err
	}
	var extra [1]byte
	if n, err := secured.Read(extra[:]); n != 0 || err != io.EOF {
		return errors.Join(errors.New("expected holder TLS close-notify"), err)
	}
	if n, err := lane.Read(extra[:]); n != 0 || err != io.EOF {
		return errors.Join(errors.New("expected holder lower EOF"), err)
	}
	return nil
}

// These refusal controls exercise the portable original lifetime; they supply
// no successful Network observation, permission, token or issuer response.
func TestIssuerRetiredCallerRefusesBeforeStockAndAuthorityEffects(t *testing.T) {
	for _, bootstrap := range []bool{false, true} {
		name := "ordinary"
		if bootstrap {
			name = "bootstrap"
		}
		t.Run(name, func(t *testing.T) { testIssuerRetiredCaller(t, bootstrap) })
	}
}

func testIssuerRetiredCaller(t *testing.T, bootstrap bool) {
	t.Helper()
	p, _, returns, cleanup := terminalSetupPhysicalPrefix(t)
	defer cleanup()
	p.bootstrap = bootstrap
	issue, closePrefix, done := p.Issue, p.Close, p.Done()
	if bootstrap {
		// This is a physical lifetime refusal, without successful bootstrap
		// construction or supplied Network/Admission authority.
		bounded := &BootstrapPrefix{lifetime: p}
		issue, closePrefix, done = bounded.Issue, bounded.Close, bounded.Done()
	}
	p.config.Deadline = time.Now().Add(time.Minute)
	var observations, preparations atomic.Int32
	p.config.Current = func() (network.RuntimeView, error) {
		observations.Add(1)
		return network.RuntimeView{}, errors.New("unexpected observation")
	}
	caller, cancel := context.WithCancel(t.Context())
	cancel()
	err := issue(caller, time.Now().Add(20*time.Second).UTC().Truncate(time.Second), func(IssuerBinding) (IssuerBatch, error) {
		preparations.Add(1)
		return IssuerBatch{}, errors.New("unexpected Stock preparation")
	})
	if !errors.Is(err, context.Canceled) || observations.Load() != 0 || preparations.Load() != 0 || returns.Load() != 0 {
		t.Fatal("retired issuer request crossed effect boundary", err, observations.Load(), preparations.Load(), returns.Load())
	}
	select {
	case <-done:
		t.Fatal("request refusal retired the original parent before physical close")
	default:
	}
	if err := closePrefix(); err != nil || returns.Load() != 1 {
		t.Fatal("original parents did not join", err, returns.Load())
	}
	select {
	case <-done:
	default:
		t.Fatal("typed original lifetime remained ready after physical close")
	}
}

func TestBootstrapConstructionRefusesWrongDomainAndUnboundedDeadlineBeforeEffects(t *testing.T) {
	for _, mode := range []string{"wrong-domain", "long-deadline"} {
		t.Run(mode, func(t *testing.T) {
			var observations, returns int
			leg := selection.Leg{}
			leg.EntryMember.RoleDomain = 1
			end := time.Now().Add(8 * time.Second).UTC().Truncate(time.Second)
			if mode == "wrong-domain" {
				leg.EntryMember.RoleDomain = 3
			} else {
				end = time.Now().Add(time.Minute).UTC().Truncate(time.Second)
			}
			leg.NotAfter = end.Add(time.Minute)
			opened, err := OpenBootstrap(t.Context(), BootstrapConfig{Leg: leg, Deadline: end, Current: func() (network.RuntimeView, error) {
				observations++
				return network.RuntimeView{}, errors.New("unexpected observation")
			}, Release: func() error { returns++; return nil }})
			if opened != nil || err == nil || observations != 0 || returns != 0 {
				t.Fatal("invalid bootstrap acquired effects or caller reservation", err, observations, returns)
			}
		})
	}
}
