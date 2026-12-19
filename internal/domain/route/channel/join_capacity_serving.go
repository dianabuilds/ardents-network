//go:build !join_limits

package channel

// The serving edition retains its original selected-output accounting.
type joinCapacity struct{}

func (joinCapacity) reserved() uint64      { return 0 }
func (joinCapacity) pendingOutput() uint64 { return 0 }
