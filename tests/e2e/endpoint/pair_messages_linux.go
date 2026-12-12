//go:build linux && document_worker_installed

package endpoint

import (
	"bytes"

	"encoding/binary"

	"encoding/json"
	"io"

	"net"

	"testing"
)

// RolloverProbeBytes is the size of each of the two short payloads delivered
// before the fixture releases the remainder of the file.
const RolloverProbeBytes = 256 << 10

// PairMessage belongs to the local test controller.
// It carries public signed inputs, Permission and Service Credential exchanges and
// explicit fixture commands. No private key, live owner or accepting flag is sent.
type PairMessage struct {
	Operation            string
	Role                 string
	Nonce                string
	Network              *SignedNetwork
	ServiceCredential    bool  `json:",omitempty"`
	LargeTransfer        bool  `json:",omitempty"`
	OutputBytesPerSecond int64 `json:",omitempty"`
	PermissionRollover   bool  `json:",omitempty"`
	Body                 []byte
	Stream               *JourneyStream      `json:",omitempty"`
	Reference            *[2]JourneyStream   `json:",omitempty"`
	Proof                *JourneyStreamProof `json:",omitempty"`
	Timing               *JourneyTiming      `json:",omitempty"`
	PeakRSSKiB           uint64              `json:",omitempty"`
	Link                 string
	Failure              string
	Original             [3]string
	Principals           [3]string
}

// SendPairMessage writes one bounded controller message.
func SendPairMessage(t *testing.T, conn net.Conn, value PairMessage) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > 4<<20 {
		t.Fatal("invalid pair fixture message", err)
	}
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(raw)))
	packet = append(packet, raw...)
	if _, err := io.Copy(conn, bytes.NewReader(packet)); err != nil {
		t.Fatal("pair fixture output", err)
	}
}

// ReceivePairMessage decodes one bounded controller message.
func ReceivePairMessage(t *testing.T, conn net.Conn) PairMessage {
	t.Helper()
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		t.Fatal("pair fixture input", err)
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > 4<<20 {
		t.Fatal("pair fixture message bound")
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(conn, raw); err != nil {
		t.Fatal(err)
	}
	var value PairMessage
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		t.Fatal("pair fixture trailing input", err)
	}
	return value
}
