package connection

import (
	"context"
	"errors"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
)

func TestDetachedInitialStateCannotExposeApplicationStream(t *testing.T) {
	for _, owner := range []*AuthenticatedAttachment{nil, {}} {
		if stream, err := owner.OpenStream(executionruntime.StreamContract{}); err == nil || stream != nil {
			t.Fatal("detached initial state supplied an Application stream")
		}
	}
}

// This retirement fixture has no successful Instance, Operation or transport.
func TestCopiedStreamCannotInterruptOriginalLifetime(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	original := &Stream{ctx: ctx, cancel: cancel}
	original.self = original
	copy := &Stream{self: original, ctx: ctx, cancel: cancel}
	if err := copy.Close(); !errors.Is(err, errIntegrity) || ctx.Err() != nil {
		t.Fatal("copied stream interrupted its original", err, ctx.Err())
	}
}

// A completed exchange of Terminal records still requires the original
// operation before the Stream publishes an Application outcome.
func TestTerminalFlagsCannotPublishSuccessWithoutOriginalOperation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream := &Stream{ctx: ctx, cancel: cancel, owner: &AuthenticatedAttachment{},
		transfer: completedTransfer(t), outcome: make(chan endpointstream.Outcome, 1), settledDone: make(chan struct{})}
	stream.mu.Lock()
	stream.settleLocked()
	stream.mu.Unlock()
	if stream.settled || stream.failure == nil || ctx.Err() == nil {
		t.Fatal("synthetic Terminal flags bypassed original authority")
	}
	select {
	case <-stream.outcome:
		t.Fatal("missing Operation published successful terminal outcome")
	default:
	}
}

// This failure-only owner cannot authenticate or admit any Application bytes.
// Its early authority refusal must still preserve the stream's first failure.
func TestReadEarlyOwnerRefusalPreservesOriginalFailure(t *testing.T) {
	first := errors.New("original Connection failure")
	stream := &Stream{owner: &AuthenticatedAttachment{}, failure: first}
	stream.self = stream
	destination := []byte{0x5a}
	if n, err := stream.Read(destination); n != 0 || !errors.Is(err, first) || !errors.Is(err, errIntegrity) || destination[0] != 0x5a {
		t.Fatal("early owner refusal hid the first failure or exposed bytes", n, err)
	}
	if n, err := stream.Write([]byte("refused")); n != 0 || !errors.Is(err, first) || !errors.Is(err, errIntegrity) {
		t.Fatal("early owner refusal hid the first write failure", n, err)
	}
}
