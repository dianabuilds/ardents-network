package state

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	source2 "github.com/dianabuilds/ardents-network/internal/domain/network/source"
)

func TestInitialRefreshCancellationWithOneValidSource(t *testing.T) {
	owner, decision := newControlCommitFixture(t, false)
	owner.config.sourceInfo = source2.Details{Configured: true, OrderSeed: [32]byte{7},
		Identities: [2][32]byte{{1}, {2}}, Exposures: [2][32]byte{{3}, {4}}, Families: [2]string{"source-one", "source-two"}}
	clock := resumeObservationClock(owner.config.anchorWall)
	owner.config.clock, owner.config.observe = clock, clock
	owner.workContext, owner.workCancel = context.WithCancel(t.Context())
	defer owner.workCancel()
	material, err := decision.Materialization(0)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := source2.EncodeBundle(source2.Bundle{Epoch: decision.EpochBytes, Inputs: decision.Inputs, Materials: [][]byte{material}})
	if err != nil {
		t.Fatal(err)
	}
	valid, blocked := make(chan struct{}), make(chan struct{})
	owner.config.fetchSourceOperation = func(ctx context.Context, index int, _ source2.Message) (source2.Message, error) {
		if index == 0 {
			close(valid)
			return source2.Message{Status: "ok", ObjectDigest: decision.Header.Digest, Payload: payload}, nil
		}
		close(blocked)
		<-ctx.Done()
		return source2.Message{}, ctx.Err()
	}
	owner.initialRefreshDone = make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { _, err := owner.Refresh(ctx); result <- err }()
	<-valid
	<-blocked
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("initial wave cancellation = %v", err)
	}
	select {
	case <-owner.initialRefreshDone:
		t.Fatal("partial wave enabled automatic refresh after cancellation")
	default:
	}
}

func TestAutomaticSchedulerDoesNotReceiveTickBeforeInitialRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		owner := &State{initialRefreshDone: make(chan struct{})}
		ticks := make(chan time.Time)
		sent := make(chan struct{})
		owner.work.Add(1)
		go owner.runAutomaticRefresh(ctx, ticks, nil)
		go func() {
			select {
			case ticks <- time.Now():
				close(sent)
			case <-ctx.Done():
			}
		}()
		synctest.Wait()
		select {
		case <-sent:
			t.Fatal("scheduler received a tick before the initial wave succeeded")
		default:
		}
		cancel()
		owner.work.Wait()
	})
}

func TestAutomaticRefreshRecordsTerminalFailure(t *testing.T) {
	owner := &State{}
	ticks := make(chan time.Time)
	owner.work.Add(1)
	go owner.runAutomaticRefresh(context.Background(), ticks, nil)
	ticks <- time.Now()
	owner.work.Wait()
	if owner.automaticErr == nil {
		t.Fatal("terminal automatic refresh failure was not retained")
	}
	if _, err := owner.Current(); err == nil {
		t.Fatal("Current accepted State after terminal automatic refresh failure")
	}
}

func TestRejectedAutomaticWaveRemainsTerminalWhenClockIsUncertain(t *testing.T) {
	if !terminalAutomaticRefresh(errors.Join(errRejectedSourceWave, errClockUncertain)) {
		t.Fatal("clock uncertainty hid the rejected Source wave")
	}
	if terminalAutomaticRefresh(errClockUncertain) {
		t.Fatal("clock uncertainty alone became a terminal failure")
	}
}

func TestWaitReportsTerminalAutomaticFailureAlongsideSourceServer(t *testing.T) {
	owner := &State{config: config{automatic: time.Second}, serverDone: make(chan struct{}), automaticDone: make(chan struct{})}
	ticks := make(chan time.Time)
	owner.work.Add(1)
	go func() {
		defer close(owner.automaticDone)
		owner.runAutomaticRefresh(context.Background(), ticks, nil)
	}()
	result := make(chan error, 1)
	go func() { result <- owner.Wait(context.Background()) }()
	ticks <- time.Now()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("Wait accepted terminal automatic refresh failure")
		}
	case <-time.After(time.Second):
		t.Fatal("Wait did not report terminal automatic refresh failure")
	}
	owner.work.Wait()
}

func TestWaitDoesNotMaskTerminalFailureWithCanceledSource(t *testing.T) {
	failure := errors.New("network owner failed")
	serverDone, automaticDone := make(chan struct{}), make(chan struct{})
	close(serverDone)
	close(automaticDone)
	owner := &State{serverDone: serverDone, automaticDone: automaticDone,
		serverErr: context.Canceled, terminalErr: failure}
	if err := owner.Wait(context.Background()); !errors.Is(err, failure) {
		t.Fatalf("Wait returned %v, want resource failure", err)
	}
}
