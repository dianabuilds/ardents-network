//go:build linux

package runtime

import (
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"
)

func TestByteStreamSetupFailureRetiresJobBeforeExchange(t *testing.T) {
	// The unbound attachment supplies a deterministic read failure. Keep the
	// original Job and operation alive without ever offering a pair of ports.
	fixture := newBorrowFixture(t)
	invocation := fixture.invocation
	invocation.readerInput = nil
	invocation.observationDone = make(chan struct{})
	byteStreamProtocol{}.startObservation(invocation)
	select {
	case <-invocation.observationDone:
	case <-time.After(3 * time.Second):
		t.Fatal("attachment observer still waiting for ports")
	}
	if fixture.job.Context().Err() == nil || fixture.operation.CheckReader() == nil {
		t.Fatal("failed attachment left original Reader authority live")
	}
	cause := invocation.observationError
	if cause == nil || cause.Error() != "document worker attachment is unavailable" {
		t.Fatal("lost original attachment refusal", cause)
	}
	if err := invocation.byteStreamRefusal(fixture.job.Check()); !errors.Is(err, cause) {
		t.Fatal("port handoff lost the original read failure", err)
	}
}

type heldHandoff struct {
	release chan struct{}
	refusal error
	ioCalls int
}

func (peer *heldHandoff) AwaitHandoff(handoff context.Context) error {
	<-handoff.Done()
	<-peer.release
	return peer.refusal
}

func (peer *heldHandoff) Read([]byte) (int, error)  { peer.ioCalls++; return 0, io.EOF }
func (peer *heldHandoff) Write([]byte) (int, error) { peer.ioCalls++; return 0, io.ErrClosedPipe }
func (*heldHandoff) Close() error                   { return nil }
func (*heldHandoff) CloseInput() error              { return nil }

func TestByteStreamJoinsSetupReaderBeforeUsingPorts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newBorrowFixture(t)
		invocation, operation := fixture.invocation, fixture.operation
		invocation.observationDone = make(chan struct{})
		input := &byteStreamInput{incoming: make(chan byteStreamExchange)}
		invocation.byteStreamInput = input
		operation.byteStream = true
		contract, err := operation.BindByteTransfer()
		if err != nil {
			t.Fatal(err)
		}
		peer := &heldHandoff{release: make(chan struct{}), refusal: errors.New("original handoff failed")}
		go invocation.observeByteStream(input, peer)
		result := make(chan error, 1)
		go func() { result <- operation.ExchangeByteStream(t.Context(), contract, peer, peer) }()
		synctest.Wait()
		if len(result) != 0 || peer.ioCalls != 0 {
			t.Fatal("bridge used attachment or ports before the setup reader joined")
		}
		close(peer.release)
		if got := <-result; got != peer.refusal {
			t.Fatal("exchange lost exact handoff failure", got)
		}
		<-invocation.observationDone
		if invocation.observationError != peer.refusal || operation.CheckReader() == nil || peer.ioCalls != 0 {
			t.Fatal("failed handoff reached the bridge or lost the original observation")
		}
	})
}
