package publisher

import executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"

// DocumentContract binds a published snapshot stream to its original live operation.
func DocumentContract(operation *executionruntime.Operation) (executionruntime.StreamContract, error) {
	return operation.BindByteTransfer()
}
