package quic

import (
	"time"

	"github.com/quic-go/quic-go"
)

// Each Carrier exposes one bidirectional stream. Let it use the connection's
// full fixed receive allowance before the peer must wait for more credit.
const receiveWindow = 192 << 10

func nodeConfig() *quic.Config {
	return &quic.Config{Versions: []quic.Version{quic.Version1}, HandshakeIdleTimeout: time.Second,
		MaxIdleTimeout: 5 * time.Second, KeepAlivePeriod: time.Second, MaxIncomingStreams: -1, MaxIncomingUniStreams: -1,
		InitialPacketSize: 1200, InitialStreamReceiveWindow: receiveWindow, MaxStreamReceiveWindow: receiveWindow,
		InitialConnectionReceiveWindow: receiveWindow, MaxConnectionReceiveWindow: receiveWindow,
		AllowConnectionWindowIncrease: func(*quic.Conn, uint64) bool { return false }, EnableDatagrams: false, Allow0RTT: false}
}
