//go:build connection_limits

package wire

import "encoding/binary"

// Independent edition oracle for the isolated v4 grammar. It spells every
// literal and layout without production constants.
const (
	testConnectionPrefix           = "ardents-service-connection-v4\x00"
	testProfile                    = "ardents-service-connection-profile-v4"
	testVersion                    = uint16(4)
	testExporterLabel              = "EXPORTER-ardents-service-connection-v4"
	testServiceContextDomain       = "ardents-service-context-v4\x00"
	testAttachmentContextDomain    = "ardents-attachment-context-v4\x00"
	testContinuityNonceDomain      = "ardents-service-connection-nonce-v4\x00"
	testContinuityMACDomain        = "ardents-service-connection-continuity-v4\x00"
	testContinuityKeyDomain        = "ardents-service-connection-continuity-key-v4\x00"
	testContinuityExporterDomain   = "ardents-service-connection-exporter-v4\x00"
	testContinuityCommitmentDomain = "ardents-service-connection-continuity-commitment-v4\x00"
	testOrdinaryAckPayloadSize     = 24
)

func testAcknowledgement(generation, offset, limit uint64, terminal, confirmation bool) *Acknowledgement {
	return &Acknowledgement{AttachmentGeneration: generation, Offset: offset, Limit: limit, Terminal: terminal, TerminalConfirmation: confirmation}
}

func testAcknowledgementPayload(generation, offset, limit uint64, terminal, confirmation bool) []byte {
	out := binary.BigEndian.AppendUint64(nil, generation)
	out = binary.BigEndian.AppendUint64(out, offset)
	if terminal {
		marker := byte(1)
		if confirmation {
			marker = 2
		}
		return append(out, marker)
	}
	return binary.BigEndian.AppendUint64(out, limit)
}
