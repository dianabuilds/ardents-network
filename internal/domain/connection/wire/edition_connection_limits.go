//go:build connection_limits

package wire

import (
	"encoding/binary"
	"errors"
)

const (
	connectionPrefix = "ardents-service-connection-v4\x00"
	version          = uint16(4)
	// Profile is fixed independently of the Route profile; peers cannot select it.
	Profile = "ardents-service-connection-profile-v4"

	ExporterLabel = "EXPORTER-ardents-service-connection-v4"

	serviceContextDomain       = "ardents-service-context-v4\x00"
	attachmentContextDomain    = "ardents-attachment-context-v4\x00"
	continuityNonceDomain      = "ardents-service-connection-nonce-v4\x00"
	continuityMACDomain        = "ardents-service-connection-continuity-v4\x00"
	continuityKeyDomain        = "ardents-service-connection-continuity-key-v4\x00"
	continuityExporterDomain   = "ardents-service-connection-exporter-v4\x00"
	continuityCommitmentDomain = "ardents-service-connection-continuity-commitment-v4\x00"
)

// Acknowledgement carries an ordinary report (AttachmentGeneration, R, L) or a
// Terminal receipt (marker 1) / receipt confirmation (marker 2) with its exact
// end offset. Confirmation always implies Terminal. Terminal forms carry no
// limit or grant.
type Acknowledgement struct {
	AttachmentGeneration           uint64
	Offset                         uint64
	Limit                          uint64
	Terminal, TerminalConfirmation bool
}

func acknowledgementEncodeSize(value *Acknowledgement) (int, error) {
	if value.AttachmentGeneration == 0 {
		return 0, errors.New("native Acknowledgement is invalid")
	}
	if value.Terminal {
		if value.Limit != 0 {
			return 0, errors.New("native Terminal Acknowledgement limit is invalid")
		}
		return 17, nil
	}
	if value.TerminalConfirmation {
		return 0, errors.New("native Terminal Acknowledgement confirmation is invalid")
	}
	return 24, nil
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
		return
	}
	binary.BigEndian.PutUint64(dst[16:24], value.Limit)
}

func decodeAcknowledgement(payload []byte) (*Acknowledgement, error) {
	if len(payload) == 17 {
		terminal, confirmation := false, false
		switch payload[16] {
		case 1:
			terminal = true
		case 2:
			terminal, confirmation = true, true
		default:
			return nil, errors.New("native Terminal Acknowledgement marker is invalid")
		}
		value, err := decodeOffset(payload[:16], "Acknowledgement")
		if err != nil {
			return nil, err
		}
		return &Acknowledgement{AttachmentGeneration: value[0], Offset: value[1], Terminal: terminal, TerminalConfirmation: confirmation}, nil
	}
	if len(payload) != 24 {
		return nil, errors.New("native Acknowledgement length is invalid")
	}
	generation := binary.BigEndian.Uint64(payload[:8])
	if generation == 0 {
		return nil, errors.New("native Acknowledgement attachment generation is invalid")
	}
	return &Acknowledgement{AttachmentGeneration: generation, Offset: binary.BigEndian.Uint64(payload[8:16]),
		Limit: binary.BigEndian.Uint64(payload[16:24])}, nil
}
