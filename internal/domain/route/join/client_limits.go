//go:build join_limits

package join

import (
	"context"
	"crypto/rand"
	"crypto/sha256"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
)

// establishJoin performs the isolated S initial JOIN exchange through the
// already admitted terminal. No receive offer or serving RESULT credit is
// negotiated here: the paid initial pair supplies both windows.
func (a *Acquisition) establishJoin(ctx context.Context, terminal *prefix.JoinChannel, side uint8, config Config, check, physicalCheck func() error) (_ *Joined, release func(), result error) {
	request := ardp.JoinRequest{Secret: config.Secret, Context: config.Context, Side: side, Deadline: config.SetupDeadline}
	if _, err := rand.Read(request.Nonce[:]); err != nil {
		return nil, nil, err
	}
	limited, err := terminal.PrepareLimitedJoin(request, physicalCheck)
	clear(request.Secret[:])
	clear(request.Context[:])
	if err != nil {
		return nil, nil, err
	}
	joined := &Joined{fund: terminal.FundTraffic, trafficReady: terminal.TrafficReady, acquisition: a, limited: limited, parent: terminal, retiring: make(chan struct{}), watcherDone: make(chan struct{}), end: config.Deadline,
		setupEnd: config.SetupDeadline, side: side, secretDigest: sha256.Sum256(config.Secret[:]), intent: config.Context}
	go joined.watch(ctx)
	if err := check(); err != nil {
		return joined, nil, err
	}
	if err := a.publish(ctx, joined); err != nil {
		return joined, nil, err
	}
	return joined, nil, nil
}
