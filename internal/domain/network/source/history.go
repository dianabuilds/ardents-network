package source

import (
	"encoding/binary"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
)

// HistoryPayload carries complete Source bundles in reverse predecessor order.
// The total response shares the ordinary authenticated Source payload limit.
type HistoryPayload []byte

const historyMagic = "ARDEHS01"

func (p *HistoryPayload) Append(bundle Bundle) error {
	raw, err := EncodeBundle(bundle)
	if err != nil {
		return err
	}
	size := len(*p)
	if size == 0 {
		size = len(historyMagic)
	}
	if len(raw)+4 > maximumPayloadBytes-size {
		return errors.New("Source history payload full")
	}
	if len(*p) == 0 {
		*p = append(*p, historyMagic...)
	}
	*p = binary.BigEndian.AppendUint32(*p, uint32(len(raw)))
	*p = append(*p, raw...)
	return nil
}

// DecodeHistory returns owned, structurally valid bundles. State authenticates
// each required link and checks its order against the retained digest.
func DecodeHistory(raw []byte) ([]Bundle, error) {
	if len(raw) <= len(historyMagic) || len(raw) > maximumPayloadBytes || string(raw[:len(historyMagic)]) != historyMagic {
		return nil, ErrFraming
	}
	raw = raw[len(historyMagic):]
	var bundles []Bundle
	for len(raw) > 0 {
		if len(raw) < 4 || len(bundles) >= epoch.MaxEpochChain {
			return nil, ErrFraming
		}
		n := binary.BigEndian.Uint32(raw)
		raw = raw[4:]
		if n == 0 || n > uint32(len(raw)) {
			return nil, ErrFraming
		}
		b, err := DecodeBundle(raw[:n])
		if err != nil {
			return nil, err
		}
		bundles = append(bundles, b)
		raw = raw[n:]
	}
	return bundles, nil
}
