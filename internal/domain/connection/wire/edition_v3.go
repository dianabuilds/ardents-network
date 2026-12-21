//go:build !connection_limits

package wire

import (
	"encoding/binary"
	"errors"
)

const (
	connectionPrefix = "ardents-service-connection-v3\x00"
	version          = uint16(3)
	// Profile is fixed independently of the Route profile; peers cannot select it.
	Profile = "ardents-service-connection-profile-v3"

	ExporterLabel = "EXPORTER-ardents-service-connection-v3"

	serviceContextDomain       = "ardents-service-context-v3\x00"
	attachmentContextDomain    = "ardents-attachment-context-v3\x00"
	continuityNonceDomain      = "ardents-service-connection-nonce-v3\x00"
	continuityMACDomain        = "ardents-service-connection-continuity-v3\x00"
	continuityKeyDomain        = "ardents-service-connection-continuity-key-v3\x00"
	continuityExporterDomain   = "ardents-service-connection-exporter-v3\x00"
	continuityCommitmentDomain = "ardents-service-connection-continuity-commitment-v3\x00"
)

// Acknowledgement carries a data ACK, Terminal receipt (marker 1), or receipt
// confirmation (marker 2). Confirmation always implies Terminal.
type Acknowledgement struct {
	AttachmentGeneration           uint64
	Offset                         uint64
	Terminal, TerminalConfirmation bool
}

func acknowledgementEncodeSize(value *Acknowledgement) (int, error) {
	if value.AttachmentGeneration == 0 {
		return 0, errors.New("native Acknowledgement is invalid")
	}
	if value.Terminal {
		return 17, nil
	}
	if value.TerminalConfirmation {
		return 0, errors.New("native Terminal Acknowledgement confirmation is invalid")
	}
	return 16, nil
}

func appendAcknowledgementPayload(dst []byte, value *Acknowledgement) {
	binary.BigEndian.PutUint64(dst[0:8], value.AttachmentGeneration)
	binary.BigEndian.PutUint64(dst[8:16], value.Offset)
	if value.Terminal {
		marker := byte(1)
		if value.TerminalConfirmation {
			marker = 2
		}
		dst[16] = marker
	}
}

func decodeAcknowledgement(payload []byte) (*Acknowledgement, error) {
	terminal, confirmation := false, false
	if len(payload) == 17 {
		switch payload[16] {
		case 1:
			terminal = true
		case 2:
			terminal, confirmation = true, true
		default:
			return nil, errors.New("native Terminal Acknowledgement marker is invalid")
		}
		payload = payload[:16]
	}
	value, err := decodeOffset(payload, "Acknowledgement")
	if err != nil {
		return nil, err
	}
	return &Acknowledgement{AttachmentGeneration: value[0], Offset: value[1], Terminal: terminal, TerminalConfirmation: confirmation}, nil
}
