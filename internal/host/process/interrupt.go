package process

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// InterruptContext owns first-signal cancellation at the CLI process boundary.
// It restores the default disposition before notifying the work, so a later
// signal can terminate even while cleanup is still running.
func InterruptContext() (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	stopping, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-signals:
			// A command can also have a signal subscription for its operation.
			// It received the first signal in the same dispatch. Retire those
			// subscriptions too so they cannot intercept the next one.
			signal.Reset(os.Interrupt, syscall.SIGTERM)
		case <-stopping:
			signal.Stop(signals)
		}
		cancel()
	}()
	return ctx, func() {
		close(stopping)
		<-stopped
	}
}
