//go:build join_limits

package join

import (
	"context"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

func TestJoinLimitParentFundingKeepsPaidOutputLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		claim := &joinedReadClaim{new(acquisitionLifetimeClaim)}
		a, err := startAcquisition(ctx, func(func(), func() error) (joinClaim, error) { return claim, nil })
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		local, peer := net.Pipe()
		defer peer.Close()
		end := time.Now().Add(time.Minute)
		req := ardp.JoinRequest{Side: 1, Secret: [32]byte{1}, Nonce: [32]byte{2}, Context: [32]byte{3}, Deadline: time.Now().Add(time.Second).UTC()}
		done := make(chan error, 1)
		go func() {
			_, err := ardp.ReadFrame(peer)
			body, encodeErr := ardp.EncodeInitialJoinResult(req.Nonce, true)
			done <- errors.Join(err, encodeErr, ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindResult, Lane: 1, Body: body}))
		}()
		h, err := framing.OpenLimitedJoin(ctx, local, req, end, 32<<20, func() error { return nil }, framing.NewBudget(327744), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		release := make(chan struct{})
		failure := errors.New("parent refused")
		j := &Joined{acquisition: a, limited: h, parent: joinedReadParent{}, end: end,
			retiring: make(chan struct{}), watcherDone: make(chan struct{}),
			trafficReady: func() bool { return false },
			fund:         func(context.Context) error { <-release; return failure }}
		if err := a.publish(ctx, j); err != nil {
			t.Fatal(err)
		}
		go j.watch(ctx)
		go func() { _, err := j.Write([]byte("paid")); done <- err }()
		frame, err := ardp.ReadFrame(peer)
		if err != nil || frame.Kind != ardp.KindBytes || string(frame.Body) != "paid" {
			t.Fatal("paid frame did not pass", err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		close(release)
		synctest.Wait()
		if _, err := h.Wait(); !errors.Is(err, failure) {
			t.Fatal("lost parent failure", err)
		}
	})
}
