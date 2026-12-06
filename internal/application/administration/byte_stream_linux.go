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
	closed, _ := endpointserver.ServeAttachment(server.ctx, local, deadline, publisher.OpenByteStream)
	// The full Publisher Close result includes the outcome of waiting for a
	// Reader. Only the original Stream knows its joined physical result.
	original, ok := closed.(interface{ JoinedCleanup() error })
	if !ok {
		return true
	}
	if cleanup := original.JoinedCleanup(); cleanup != nil {
		server.mu.Lock()
		if server.streamCleanup == nil {
			server.streamCleanup = cleanup
		}
		server.mu.Unlock()
	}
	return true
}
