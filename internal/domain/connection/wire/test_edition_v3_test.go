//go:build !connection_limits

package wire

import "encoding/binary"

// Independent edition oracle for the serving v3 grammar. It spells every
// literal and layout without production constants.
const (
	testConnectionPrefix           = "ardents-service-connection-v3\x00"
	testProfile                    = "ardents-service-connection-profile-v3"
	testVersion                    = uint16(3)
	testExporterLabel              = "EXPORTER-ardents-service-connection-v3"
	testServiceContextDomain       = "ardents-service-context-v3\x00"
	testAttachmentContextDomain    = "ardents-attachment-context-v3\x00"
	testContinuityNonceDomain      = "ardents-service-connection-nonce-v3\x00"
	testContinuityMACDomain        = "ardents-service-connection-continuity-v3\x00"
	testContinuityKeyDomain        = "ardents-service-connection-continuity-key-v3\x00"
	testContinuityExporterDomain   = "ardents-service-connection-exporter-v3\x00"
	testContinuityCommitmentDomain = "ardents-service-connection-continuity-commitment-v3\x00"
	testOrdinaryAckPayloadSize     = 16
)

func testAcknowledgement(generation, offset, limit uint64, terminal, confirmation bool) *Acknowledgement {
	return &Acknowledgement{AttachmentGeneration: generation, Offset: offset, Terminal: terminal, TerminalConfirmation: confirmation}
}

func testAcknowledgementPayload(generation, offset, limit uint64, terminal, confirmation bool) []byte {
	out := binary.BigEndian.AppendUint64(nil, generation)
	out = binary.BigEndian.AppendUint64(out, offset)
	if terminal {
		marker := byte(1)
		if confirmation {
			marker = 2
		}
		out = append(out, marker)
	}
	return out
}
