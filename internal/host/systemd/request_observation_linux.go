package systemd

import (
	"context"
	"errors"
	"time"
)

// observeRequests bounds one synchronous group of reads and joins cancellation
// of the physical socket before returning. The caller owns this connection.
func (client *startupBus) observeRequests(ctx context.Context, read func(context.Context) error) (returned error) {
	if ctx == nil || read == nil || client == nil || client.transport == nil || client.transport.socket == nil {
		return ErrInput
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	end, _ := bounded.Deadline()
	if err := client.transport.socket.SetDeadline(end); err != nil {
		return client.callFailure(bounded, err)
	}
	interrupted := make(chan struct{})
	stop := context.AfterFunc(bounded, func() { _ = client.interrupt(); close(interrupted) })
	defer func() {
		if !stop() {
			<-interrupted
		}
		if err := errors.Join(bounded.Err(), ctx.Err()); err != nil {
			if returned == nil {
				returned = err
			} else {
				returned = errors.Join(returned, err)
			}
		}
	}()
	return read(bounded)
}
