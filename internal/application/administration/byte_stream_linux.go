//go:build linux

package administration

import (
	"context"
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	endpointserver "github.com/dianabuilds/ardents-network/internal/application/endpointstream/server"
)

// ByteStreamPublisher admits an operator's local attachment before switching
// the Administration socket to the bounded Application byte framing.
type ByteStreamPublisher interface {
	OpenByteStream(context.Context) (endpointstream.Stream, error)
}

func (server *server) handleByteStream(local *net.UnixConn, raw []byte, started time.Time) bool {
	if string(raw) != endpointstream.PublishByteStreamRequest {
		return false
	}
	publisher, ok := server.owner.(ByteStreamPublisher)
	if !ok {
		_ = endpointserver.WriteSetupRefusal(local, endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.ServiceUnavailable}))
		return true
	}
	deadline := started.Add(endpointstream.PublisherSetupTimeout)
	if !time.Now().Before(deadline) {
		_ = endpointserver.WriteSetupRefusal(local, context.DeadlineExceeded)
		return true
	}
	ctx, cancel := context.WithCancel(server.ctx)
	defer cancel()
	if err := local.SetDeadline(deadline); err != nil {
		return true
	}
	timer := time.AfterFunc(time.Until(deadline), cancel)
	stream, err := publisher.OpenByteStream(ctx)
	if !timer.Stop() || !time.Now().Before(deadline) {
		cancel()
		err = context.DeadlineExceeded
	}
	if err != nil || stream == nil || ctx.Err() != nil {
		if err == nil {
			err = ctx.Err()
		}
		cancel()
		if stream != nil {
			_ = stream.Close()
		}
		_ = endpointserver.WriteSetupRefusal(local, err)
		return true
	}
	if err := local.SetDeadline(time.Time{}); err != nil {
		cancel()
		_ = stream.Close()
		return true
	}
	_ = endpointserver.ServeStream(ctx, local, stream, true)
	return true
}
