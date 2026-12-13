package source

import (
	"encoding/binary"
)

const profileBundleMagic = "ARDHSB02"

// AttachProfile extends a complete Source bundle only for a requester that
// explicitly selected a profile response. Both objects share the 1 MiB bound.
func AttachProfile(bundle, profile []byte) ([]byte, error) {
	if len(bundle) == 0 || len(profile) == 0 || len(profile) > 64<<10 || len(bundle) > maximumPayloadBytes-len(profile)-12 {
		return nil, ErrFraming
	}
	raw := make([]byte, 0, 12+len(bundle)+len(profile))
	raw = append(raw, profileBundleMagic...)
	raw = binary.BigEndian.AppendUint32(raw, uint32(len(profile)))
	raw = append(raw, profile...)
	return append(raw, bundle...), nil
}

// SplitProfile returns borrowed object bytes. Absence is explicit in a plain
// bundle from a Source with no current profile. State verifies both objects.
func SplitProfile(raw []byte) (bundle, profile []byte, err error) {
	if len(raw) < 8 || len(raw) > maximumPayloadBytes {
		return nil, nil, ErrFraming
	}
	if string(raw[:8]) != profileBundleMagic {
		return raw, nil, nil
	}
	if len(raw) < 12 {
		return nil, nil, ErrFraming
	}
	n := binary.BigEndian.Uint32(raw[8:12])
	if n == 0 || n > 64<<10 || n >= uint32(len(raw)-12) {
		return nil, nil, ErrFraming
	}
	return raw[12+n:], raw[12 : 12+n], nil
}
