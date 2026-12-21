//go:build join_limits

package channel

import "github.com/dianabuilds/ardents-network/internal/domain/route/ardp"

// ChargeCarrierSetup debits frames exchanged before the Node Carrier session
// starts to its unadmitted setup reserve.
func (s *Session) ChargeCarrierSetup(bytes uint64) {
	if s == nil || bytes == 0 {
		return
	}
	s.mu.Lock()
	s.used += bytes
	s.mu.Unlock()
}

// An authenticated Node Carrier uses only the 50-byte Node OPEN envelope.
// Endpoint-role receivers enforce their exact 49-byte envelope in their role
// owner; generic framing tests keep exercising both generic envelope forms.
func validateChildOpenShape(nodeCarrier bool, body []byte) error {
	if !nodeCarrier {
		return nil
	}
	_, err := ardp.DecodeNodeOpen(body)
	return err
}
