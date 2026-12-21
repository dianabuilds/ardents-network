//go:build !join_limits

package channel

// Serving A performs no extra Node Carrier edition exchange and charges no
// additional setup frames. Its OPEN envelope choices remain unchanged.
func (s *Session) ChargeCarrierSetup(uint64) {}

func validateChildOpenShape(bool, []byte) error { return nil }

func (*Session) editionOpenBound(*Lane, []byte) {}

func (*Session) RestrictBootstrap() {}

func (*Lane) operationAdmitLocked(bool, int) error { return nil }

func (*Lane) OrderlyRelayCancellation() bool { return false }
