//go:build !join_limits

package join

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
)

// establishJoin performs the serving A JOIN exchange and prepares its framing
// Session after RESULT. The returned release releases only the receive offer
// when setup did not transfer it.
func (a *Acquisition) establishJoin(ctx context.Context, terminal *prefix.JoinChannel, side uint8, config Config, check, physicalCheck func() error) (_ *Joined, release func(), result error) {
	receive, err := terminal.ReserveJoinReceive()
	if err != nil {
		return nil, nil, err
	}
	release = receive.Release
	request := ardp.JoinRequest{
		Secret: config.Secret, Context: config.Context, Side: side, Deadline: config.SetupDeadline,
		ReceiveCredit: receive.Credit(),
	}
	if _, err := rand.Read(request.Nonce[:]); err != nil {
		return nil, release, err
	}
	err = framing.WriteJoinRequest(terminal.Stream(), request)
	clear(request.Secret[:])
	clear(request.Context[:])
	if err != nil {
		return nil, release, err
	}
	frame, err := ardp.ReadFrame(terminal.Stream())
	if err != nil {
		return nil, release, err
	}
	grant, err := ardp.DecodeJoinResult(frame.Body, request.Nonce)
	if err != nil || frame.Kind != ardp.KindResult || frame.Lane != 1 || grant.Status != 0 ||
		grant.ReceiveCredit != request.ReceiveCredit {
		return nil, release, errors.Join(errors.New("route JOIN refused"), err)
	}
	if err := check(); err != nil {
		return nil, release, err
	}
	session, lane, err := terminal.PrepareJoined(physicalCheck, receive, grant.SendCredit)
	if err != nil {
		return nil, release, err
	}
	joined := &Joined{fund: terminal.FundTraffic, trafficReady: terminal.TrafficReady, acquisition: a, session: session, lane: lane, parent: terminal, retiring: make(chan struct{}), watcherDone: make(chan struct{}), end: config.Deadline,
		setupEnd: config.SetupDeadline, side: side, secretDigest: sha256.Sum256(config.Secret[:]), intent: config.Context}
	go joined.watch(ctx)
	session.Start()
	if err := check(); err != nil {
		return joined, release, err
	}
	if err := a.publish(ctx, joined); err != nil {
		return joined, release, err
	}
	return joined, release, nil
}
