package runtime

import (
	"context"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
)

type byteStreamInput struct {
	incoming chan byteStreamExchange
	setupErr error // protected by Invocation.useMu until observationDone
}

func (invocation *Invocation) byteStreamRefusal(fallback error) error {
	invocation.useMu.Lock()
	defer invocation.useMu.Unlock()
	if err := invocation.byteStreamInput.setupErr; err != nil {
		return errors.Join(err, fallback)
	}
	return fallback
}

type byteStreamExchange struct {
	ctx           context.Context
	local, remote filetransfer.ByteStreamPort
	done          chan error
}

// ExchangeByteStream hands exactly one pair of ports to the original worker.
// A successful send transfers their use until the worker result joins. The
// caller still owns the Service's authenticated terminal result.
func (operation *Operation) ExchangeByteStream(ctx context.Context, contract StreamContract, local, remote filetransfer.ByteStreamPort) error {
	if ctx == nil || local == nil || remote == nil || operation == nil || operation.invocation == nil || !operation.UsesByteStream() {
		return errors.New("qualified byte-stream exchange is unavailable")
	}
	input := operation.invocation.byteStreamInput
	if input == nil {
		return errors.New("original byte-stream worker is unavailable")
	}
	if _, _, err := contract.Limits(operation); err != nil {
		return operation.invocation.byteStreamRefusal(err)
	}
	exchangeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(operation.Context(), cancel)
	defer stop()
	exchange := byteStreamExchange{ctx: exchangeCtx, local: local, remote: remote, done: make(chan error, 1)}
	select {
	case <-ctx.Done():
		return operation.invocation.byteStreamRefusal(ctx.Err())
	case <-operation.Context().Done():
		return operation.invocation.byteStreamRefusal(operation.Context().Err())
	case <-operation.invocation.observationDone:
		if input.setupErr != nil {
			return input.setupErr
		}
		return errors.New("original byte-stream worker was already used")
	case input.incoming <- exchange:
	}
	return <-exchange.done
}
