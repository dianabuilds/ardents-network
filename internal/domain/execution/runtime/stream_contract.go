package runtime

import (
	"errors"
	"math"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

const qualificationDirectionalLimit uint64 = 64 << 20

// BoundedByteStreamDirectionalLimit is the per-direction bound for the qualification byte stream.
const BoundedByteStreamDirectionalLimit = endpointstream.BoundedByteStreamDirectionalLimit

// StreamContract is a checked directional byte contract from trusted workload
// composition, bound to the original qualified operation. It grants neither
// Service authentication nor another worker invocation. Copies preserve the
// same immutable limits and original authority; peers cannot construct one.
type StreamContract struct {
	operation *Operation
	send      uint64
	receive   uint64
}

// BindStreamContract admits the workload's original limits, not peer fields.
// Ordinary document composition supplies its request/response bounds; trusted
// qualification composition may supply the existing 64 MiB directional bound.
// The participant byte-stream profile has one fixed symmetric budget.
// Once bound, this operation cannot select a different contract for recovery.
func (operation *Operation) BindStreamContract(send, receive uint64) (StreamContract, error) {
	if err := operation.Check(); err != nil {
		return StreamContract{}, err
	}
	if !validStreamLimits(operation.UsesByteStream(), send, receive) {
		return StreamContract{}, errors.New("execution stream byte contract is invalid")
	}
	return operation.bindStreamLimits(send, receive)
}

// BindByteTransfer binds an ordinary stream to this live operation. Its
// offsets can span the uint64 representation. Each Route allowance and each
// in-memory window remains finite and is checked by its respective owner.
func (operation *Operation) BindByteTransfer() (StreamContract, error) {
	if err := operation.Check(); err != nil {
		return StreamContract{}, err
	}
	if !operation.UsesByteStream() && !operation.publisher {
		return StreamContract{}, errors.New("ordinary byte transfer requires a stream worker or snapshot publisher")
	}
	return operation.bindStreamLimits(math.MaxUint64, math.MaxUint64)
}

// Continuous reports the profile selected by the original immutable contract.
// Limits verifies the exact operation when handing the contract to a consumer.
func (contract StreamContract) Continuous() bool {
	return contract.operation != nil && contract.send == math.MaxUint64 && contract.receive == math.MaxUint64
}

func (operation *Operation) bindStreamLimits(send, receive uint64) (StreamContract, error) {
	operation.contractMu.Lock()
	defer operation.contractMu.Unlock()
	if operation.sendLimit != 0 && (operation.sendLimit != send || operation.receiveLimit != receive) {
		return StreamContract{}, errors.New("original execution stream byte contract differs")
	}
	if err := operation.Check(); err != nil {
		return StreamContract{}, err
	}
	operation.sendLimit, operation.receiveLimit = send, receive
	return StreamContract{operation: operation, send: send, receive: receive}, nil
}

// Limits reobserves the exact original operation. Detached copied numbers and
// a contract from another operation cannot authorize byte admission.
func (contract StreamContract) Limits(operation *Operation) (uint64, uint64, error) {
	if operation == nil || contract.operation != operation {
		return 0, 0, errors.New("original execution stream contract is absent")
	}
	operation.contractMu.Lock()
	defer operation.contractMu.Unlock()
	if contract.send == 0 || contract.receive == 0 || operation.sendLimit != contract.send || operation.receiveLimit != contract.receive {
		return 0, 0, errors.New("original execution stream contract differs")
	}
	return contract.send, contract.receive, operation.Check()
}

func validStreamLimits(byteStream bool, send, receive uint64) bool {
	if byteStream {
		return send == BoundedByteStreamDirectionalLimit && receive == BoundedByteStreamDirectionalLimit
	}
	return send > 0 && receive > 0 && send <= qualificationDirectionalLimit && receive <= qualificationDirectionalLimit
}
