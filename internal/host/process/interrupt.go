package process

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// InterruptContext uses the first interrupt or termination signal to cancel
// work. It restores the process signal disposition before notifying the work,
// so a subsequent signal can terminate even while cleanup is still running.
func InterruptContext() (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	stopping, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-signals:
		case <-stopping:
		}
		signal.Stop(signals)
		cancel()
	}()
	return ctx, func() {
		close(stopping)
		<-stopped
	}
}
