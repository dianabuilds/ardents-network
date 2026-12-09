//go:build linux || darwin

package quic

// CloseStarted reports the original Carrier closing I/O admission.
func (carrier *nodeCarrier) CloseStarted() <-chan struct{} { return carrier.closeStarted }
