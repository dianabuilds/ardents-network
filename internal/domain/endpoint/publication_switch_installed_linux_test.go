//go:build linux && document_worker_installed

package endpoint_test

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
)

// Hold the refresh's own caller check inside the Source commit. The Store ACK,
// physical exchange join and post-ACK pair.check have all completed here.
type publicationSwitchCaller struct {
	context.Context
	entered, resume chan struct{}
	once            sync.Once
}

func (c *publicationSwitchCaller) Err() error {
	if publicationSwitchFrame("github.com/dianabuilds/ardents-network/internal/domain/publication/runtime.(*Publisher).checkLocal") {
		c.once.Do(func() {
			close(c.entered)
			select {
			case <-c.resume:
			case <-c.Context.Done():
			}
		})
	}
	return c.Context.Err()
}

func publicationSwitchFrame(name string) bool {
	var pcs [64]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		frame, more := frames.Next()
		if frame.Function == name {
			return true
		}
		if !more {
			return false
		}
	}
}

// A real submission addresses the new signed slot while the switch waits.
// Refuse only its holder reader. That reader calls Stop before its terminal
// closes and the independent submitter receives the receiving Node's refusal.
type publicationReaderFault struct {
	armed  atomic.Bool
	cause  error
	joined chan struct{}
	once   sync.Once
}

func (f *publicationReaderFault) observe(current func() (network.RuntimeView, error)) (network.RuntimeView, error) {
	view, err := current()
	if err == nil && f.armed.Load() && publicationSwitchFrame("github.com/dianabuilds/ardents-network/internal/domain/route/introduction.(*HolderRegistration).receiveDelivery") && f.armed.CompareAndSwap(true, false) {
		return network.RuntimeView{}, f.cause
	}
	// The scheduler reobserves the original accepting pair after physically
	// joining the failed pending registration, outside its lifecycle mutex.
	if err == nil && publicationSwitchFrame("github.com/dianabuilds/ardents-network/internal/domain/publication/runtime.(*Publisher).schedule") &&
		publicationSwitchFrame("github.com/dianabuilds/ardents-network/internal/domain/publication/runtime.(*registrationPair).check") {
		f.once.Do(func() { close(f.joined) })
	}
	return view, err
}

func (c *publicationSwitchCaller) wait(t *testing.T) {
	t.Helper()
	select {
	case <-c.entered:
	case <-c.Context.Done():
		t.Fatal("refresh did not reach the post-ACK switch", c.Context.Err())
	}
}

func publicationReaderFailureOnly(err, cause error) bool {
	if many, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range many.Unwrap() {
			if !publicationReaderFailureOnly(child, cause) {
				return false
			}
		}
		return errors.Is(err, cause)
	}
	return err == cause
}
