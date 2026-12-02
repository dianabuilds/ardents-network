//go:build linux || darwin

package receiver

import (
	"errors"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// Each call obtains fresh original authority for this physical frame.
func (r *Receiver) checkOuterPeer(h ardp.Hello, peer network.Member, peerKey [32]byte) error {
	var current network.Member
	var err error
	if r.registrations == nil {
		// Both identities and HELLO belong to one freshly read signed State.
		var view network.RuntimeView
		var local network.Member
		view, local, err = r.config.Authority.ObserveHello(h, true)
		if err == nil {
			current, err = adjacentPeer(view, local, peerKey)
		}
	} else {
		// Introduction also checks its retained Registry between State reads.
		if _, err = r.config.Authority.Hello(h, true); err != nil {
			return err
		}
		current, err = r.peer(peerKey)
	}
	if err != nil || current.RecordDigest != peer.RecordDigest || current.DutyGeneration != peer.DutyGeneration {
		return errors.Join(errors.New("route Node peer changed"), err)
	}
	return nil
}
