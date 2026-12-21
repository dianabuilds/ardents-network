//go:build !join_limits

package channel

// Serving A performs no extra Node Carrier edition exchange and charges no
// additional setup frames. Its OPEN envelope choices remain unchanged.
func (s *Session) ChargeCarrierSetup(uint64) {}

func validateChildOpenShape(bool, []byte) error { return nil }

func (*Session) editionOpenBound(*Lane, []byte) {}

func (s *Session) RestrictBootstrap() {
	if s != nil {
		s.restrictedBootstrap = true
	}
}

func (l *Lane) operationAdmitLocked(input bool, n int) error {
	if l == nil {
		return nil
	}
	return l.paidOperationState.admit(input, n)
}

func (*Lane) OrderlyRelayCancellation() bool { return false }

// paidOperationState keeps paid-operation state out of serving A Lane; its
// admit method records no isolated operation.
type paidOperationState struct{}

func (paidOperationState) admit(bool, int) error { return nil }
