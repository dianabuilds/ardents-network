package channel

import "errors"

// PeerClose is evidence that the original dedicated child reader decoded
// CLOSE(0). It grants no live channel, Service completion or cleanup success.
type PeerClose struct {
	lane   *Lane
	source any
}

// DecodedPeerClose observes only the actual reader's canonical CLOSE state.
// Local Close, EOF, cancellation and a peer refusal cannot create evidence.
func (l *Lane) DecodedPeerClose() (PeerClose, error) {
	if l == nil || l.s == nil {
		return PeerClose{}, errors.New("route peer CLOSE evidence absent")
	}
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	if !l.s.dedicated || l.s.lanes[l.id] != l || !l.peerClosed || l.peerRefused {
		return PeerClose{}, errors.New("route peer CLOSE evidence absent")
	}
	return PeerClose{lane: l, source: l}, nil
}

// CheckOwner binds the same decoded evidence to its original dedicated
// stream, whether a serving Lane or an isolated holder.
func (proof PeerClose) CheckOwner(owner any) error {
	if owner == nil || proof.source == nil || proof.source != owner {
		return errors.New("route peer CLOSE evidence belongs to another child")
	}
	return nil
}

// CheckChild prevents another child or a zero/copy-constructed lane from
// borrowing this decoded fact. Subsequent cleanup remains separately owned.
func (proof PeerClose) CheckChild(lane *Lane) error {
	if lane == nil || proof.lane != lane {
		return errors.New("route peer CLOSE evidence belongs to another child")
	}
	return nil // The opaque fact remains bound after physical retirement.
}
