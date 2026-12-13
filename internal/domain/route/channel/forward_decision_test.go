package channel

import (
	"context"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// An earlier authenticated refusal can surface during preparation of a
// later request. No receipt was received for that new exchange.
func TestForwardRefusalBelongsToSelectedExchange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		local, peer := net.Pipe()
		defer peer.Close()
		end := time.Now().UTC().Add(time.Minute)
		s := New(ctx, local, end, 1<<20, nil, false, NewBudget(4<<20), nil)
		defer s.Close()
		first, cancel := NewTrafficRefill(ctx, end)
		defer cancel()
		result := make(chan error, 1)
		go func() {
			result <- s.ExchangeParent(first, first, end, 32<<20, func(context.Context) (ardp.Frame, error) {
				return s.ForwardFrame([32]byte{1}, end, make([]byte, 354))
			})
		}()
		request, err := ardp.ReadFrame(peer)
		if err != nil {
			t.Fatal(err)
		}
		refusal, err := ardp.RefuseForward(request, end)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := refusal.Frame()
		if err != nil {
			t.Fatal(err)
		}
		if err = ardp.WriteFrame(peer, reply); err != nil {
			t.Fatal(err)
		}
		prior := <-result
		if !ConfirmedForwardRefusal(first, prior) {
			t.Fatal("no decision", prior)
		}
		second, stop := NewTrafficRefill(ctx, end)
		defer stop()
		for _, caller := range []*TrafficRefill{second, first} {
			got := s.ExchangeParent(caller, caller, end, 32<<20, func(context.Context) (ardp.Frame, error) { return ardp.Frame{}, prior })
			if !errors.Is(got, prior) || ConfirmedForwardRefusal(caller, got) {
				t.Fatal("old refusal counted as a new receipt", got)
			}
		}
	})
}
