//go:build linux || darwin

package tls

// CloseStarted reports the original socket closing write admission.
func (carrier *nodeCarrier) CloseStarted() <-chan struct{} { return carrier.socket.closeStarted }
