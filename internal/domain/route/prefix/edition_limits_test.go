//go:build join_limits

package prefix

import (
	"bytes"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

// A direct restricted Bootstrap keeps its canonical HELLO plus BOOTSTRAP
// exchange and receives no paid window or parent kind 17.
func TestJoinLimitDirectBootstrapKeepsBootstrapExchangeOnly(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	leg, _, view := recipientResolutionFixture(t, [32]byte{24})
	authority := role.Authority{Current: func() (network.RuntimeView, error) { return view, nil }, Duty: leg.Entry, Profile: view.Profile().ProfileBinding}
	hello, err := authority.FreshHello(now.Add(20*time.Second), ardp.PurposeForwarding, false)
	if err != nil {
		t.Fatal(err)
	}
	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()
	peerDone := make(chan error, 1)
	go func() {
		got, err := framing.ReadHello(peer)
		if err != nil || got != hello {
			peerDone <- errors.Join(errors.New("bootstrap HELLO changed"), err)
			return
		}
		frame, err := ardp.ReadFrame(peer)
		if err != nil || frame.Kind != ardp.KindBootstrap || frame.Lane != 0 || !bytes.Equal(frame.Body, []byte{2}) {
			peerDone <- errors.Join(errors.New("bootstrap exchange missing or changed"), err)
			return
		}
		if err := framing.Accept(peer); err != nil {
			peerDone <- err
			return
		}
		peerDone <- nil
	}()
	if err := presentForwardingParent(t.Context(), t.Context(), local, authority, hello, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := <-peerDone; err != nil {
		t.Fatal(err)
	}
}
