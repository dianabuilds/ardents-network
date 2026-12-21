//go:build linux || darwin

package reader

import (
	"context"
	"errors"
	"sync"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/connection"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
)

// readerOperation retains one qualified Reader worker and its sole stream contract.
type readerOperation struct {
	worker    *executionruntime.Invocation
	operation *executionruntime.Operation
	contract  executionruntime.StreamContract
}

// beginRead qualifies the original worker before any Source or Application effect.
func beginRead(ctx context.Context, local *executionruntime.Owner, principal [32]byte) (*readerOperation, error) {
	if ctx == nil || local == nil {
		return nil, errors.New("original Reader runtime is unavailable")
	}
	var worker *executionruntime.Invocation
	var err error
	worker, err = local.LaunchByteStreamReader(ctx, principal)
	if err != nil {
		return nil, err
	}
	operation, err := worker.BeginOperation(ctx)
	if err != nil {
		return nil, errors.Join(err, worker.Close())
	}
	contract, err := operation.BindByteTransfer()
	if err != nil {
		operation.Close()
		return nil, errors.Join(err, worker.Close())
	}
	return &readerOperation{worker: worker, operation: operation, contract: contract}, nil
}

// check rechecks the original live Execution operation; it lends no new grant.
func (read *readerOperation) check() error { return read.operation.CheckReader() }

// close retires the original operation/worker after all Source borrowers join.
func (read *readerOperation) close() error {
	if read == nil {
		return nil
	}
	read.operation.Close()
	return read.worker.Close()
}

// preparedRead owns the Source and its exact operation/worker retirement. It is
// published only after setup; concurrent result cancellation then shares Close.
type preparedRead struct {
	read          *readerOperation
	service       *connection.Stream
	releaseSource func() error
	route         *readerRoute
	once          sync.Once
	result        error
}

func (read *readerOperation) prepare(plan funding.Plan, authority funding.Authority, holder *stock.Owner, target string, shared *funding.Parents, route *readerRoute, replay *connection.ReplayBudget, memory *connection.MemoryOwner, line connection.TerminalBarrier) (_ *preparedRead, result error) {
	pending := &preparedRead{read: read, route: route}
	defer func() {
		if result != nil {
			result = errors.Join(result, pending.close())
		}
	}()
	setup, cancel := context.WithTimeout(read.operation.Context(), endpointstream.ReaderTimeout)
	defer cancel()
	if pending.route == nil {
		var err error
		pending.route, err = openReaderRoute(setup, plan, authority, shared)
		if err != nil {
			return nil, err
		}
	}
	source, release, err := pending.route.openSource(setup, read.operation, plan, authority, holder, target, replay, memory)
	if err != nil {
		return nil, err
	}
	pending.releaseSource = release
	joined := make(chan struct{})
	stop := context.AfterFunc(setup, func() { defer close(joined); _ = release() })
	if line != nil {
		pending.service, err = source.OpenManagedStream(read.contract, line)
	} else {
		pending.service, err = source.OpenStream(read.contract)
	}
	if !stop() {
		<-joined
	}
	if err = errors.Join(err, setup.Err()); err != nil {
		return nil, err
	}
	return pending, nil
}

func (pending *preparedRead) close() error {
	pending.once.Do(func() {
		if pending.service != nil {
			pending.result = pending.service.Close()
		}
		if pending.releaseSource != nil {
			pending.result = errors.Join(pending.result, pending.releaseSource())
		}
		cleanup := pending.route.close()
		pending.read.operation.RetainCleanup(cleanup)
		pending.result = errors.Join(pending.result, cleanup, pending.read.close())
	})
	return pending.result
}
