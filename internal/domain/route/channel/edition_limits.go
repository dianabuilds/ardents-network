//go:build join_limits

package channel

import (
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// The isolated paid one-operation edition limits each direction over the
// whole operation: at most 32,768 ciphertext bytes in at most 64 Interior
// BYTES of at most 16,278 B each. CREDIT never resets either lifetime total.
const (
	paidOperationCiphertext = 32 << 10
	paidOperationFragments  = 64
	paidOperationBody       = joinPiece + joinOverhead - ardp.HeaderSize
)

// OrderlyRelayCancellation reports whether an upstream clean CLOSE lets the
// isolated S relay finish its remaining direction after caller cancellation.
func (*Lane) OrderlyRelayCancellation() bool { return true }

// paidOperationState carries the isolated paid one-operation counters. Serving
// A embeds an empty state so no unused fields enter its Lane.
type paidOperationState struct {
	paidOperation                   bool      // isolated S paid one-operation child
	operationBytes, operationFrames [2]uint64 // paid ciphertext bytes/fragments per direction
}

func paidOperationPurpose(purpose ardp.Purpose) bool {
	switch purpose {
	case ardp.PurposeIssuer, ardp.PurposeReachability, ardp.PurposeSubmission, ardp.PurposeAuthorization:
		return true
	}
	return false
}

// RestrictBootstrap marks one dedicated restricted Bootstrap role session.
// Its lanes keep the bootstrap bounds instead of the paid one-operation or
// ordinary Forwarding envelope prices.
func (s *Session) RestrictBootstrap() {
	if s != nil {
		s.restrictedBootstrap = true
	}
}

// operationAdmitLocked counts one accepted Interior BYTES body for its
// direction before the frame can spend or leave this lane. Direction 0 is
// local output and 1 is received input.
func (l *Lane) operationAdmitLocked(input bool, n int) error {
	if l == nil || !l.paidOperation {
		return nil
	}
	dir := 0
	if input {
		dir = 1
	}
	if n <= 0 || n > paidOperationBody ||
		l.operationFrames[dir] >= paidOperationFragments ||
		uint64(n) > paidOperationCiphertext-l.operationBytes[dir] {
		return errors.New("route paid operation limit exceeded")
	}
	l.operationBytes[dir] += uint64(n)
	l.operationFrames[dir]++
	return nil
}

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

// A forwarding role TLS stream is relayed through node carriers whose OPEN
// purpose bounds each BYTES body. Both the opener and the accepting side keep
// their inner TLS records within that same bound.
func (s *Session) editionOpenBound(l *Lane, body []byte) {
	if l == nil {
		return
	}
	var opened ardp.Open
	restricted := false
	if s.nodeCarrier {
		envelope, err := ardp.DecodeNodeOpen(body)
		if err != nil {
			return
		}
		opened = envelope.Recipient
		restricted = envelope.Restriction != ardp.OrdinaryChild
	} else {
		var err error
		opened, err = ardp.DecodeOpen(body)
		if err != nil {
			return
		}
	}
	if restricted || s.restrictedBootstrap {
		// Restricted Bootstrap retains its own lane bounds; it does not enter
		// the paid one-operation or ordinary Forwarding envelope prices.
		return
	}
	purpose := ardp.Purpose(opened.Purpose)
	if paidOperationPurpose(purpose) {
		l.paidOperation = true
		l.editionLimit = paidOperationBody
		return
	}
	if purpose == ardp.PurposeForwarding {
		l.editionLimit = joinPiece + 2*joinOverhead - ardp.HeaderSize
	}
}
