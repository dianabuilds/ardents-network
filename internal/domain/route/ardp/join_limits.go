package ardp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
)

const (
	KindJoinOffer  = uint8(14)
	KindJoinGrant  = uint8(15)
	KindJoinDemand = uint8(16)
)

var errJoinLimits = errors.New("invalid limited JOIN frame")

// EncodeInitialJoinRequest uses the original operation identity with two
// absolute ends. Never interpret a serving CREDIT as one of those ends.
func EncodeInitialJoinRequest(r JoinRequest) ([]byte, error) {
	if !validJoinIdentity(r) || r.ReceiveCredit != 0 {
		return nil, errJoinLimits
	}
	b := make([]byte, 4096)
	b[0], b[65], b[106] = 5, r.Side, 3
	copy(b[1:33], r.Nonce[:])
	copy(b[33:65], r.Secret[:])
	copy(b[66:98], r.Context[:])
	binary.BigEndian.PutUint64(b[98:], uint64(r.Deadline.Unix()))
	binary.BigEndian.PutUint64(b[107:], InitialJoinEnd)
	binary.BigEndian.PutUint64(b[115:], InitialJoinEnd)
	return b, nil
}

// CheckInitialJoinResult requires exact success, including the local nonce,
// both echoed limits and the entire padding.
func CheckInitialJoinResult(f Frame, nonce [32]byte) error {
	want, err := EncodeInitialJoinResult(nonce, true)
	if err != nil || f.Kind != KindResult || f.Lane != 1 || !bytes.Equal(f.Body, want) {
		return errJoinLimits
	}
	return nil
}

// JoinFeedback produces one lane-local report. An empty demand contains
// neither a position nor a direction identifier.
func JoinFeedback(kind uint8, ends ...uint64) []byte {
	if kind < KindJoinOffer || kind > KindJoinDemand || len(ends) != int(KindJoinDemand-kind) {
		return nil
	}
	raw := make([]byte, HeaderSize+8*len(ends))
	putHeader(raw, kind, 1)
	for i, end := range ends {
		binary.BigEndian.PutUint64(raw[HeaderSize+8*i:], end)
	}
	return raw
}

// ReadLimitedJoin reads into the pump's sole scratch frame. Only this
// dedicated reader admits feedback. The ordinary ARDP grammar stays closed.
// Check the remaining BYTES grant at the header, before reading the body.
func ReadLimitedJoin(r io.Reader, buf []byte, holder bool, remaining func() uint64, refill func() bool) ([]byte, error) {
	return readLimitedJoin(r, buf, buf, holder, remaining, refill, nil)
}

// ReadLimitedRelay may consume an OFFER while its single payload buffer
// is on loan. Check BYTES credit when its header arrives. Wait for
// physical return before reusing the buffer or admitting a refill.
func ReadLimitedRelay(r io.Reader, buf []byte, control *[HeaderSize + 16]byte, remaining func() uint64, refill func() bool, drain func() error) ([]byte, error) {
	if control == nil || drain == nil {
		return nil, errJoinLimits
	}
	return readLimitedJoin(r, buf, control[:], false, remaining, refill, drain)
}

// ReadLimitedHolder lets the holder drain feedback while its only BYTES
// body is lent to Service. The next BYTES body and terminal effects wait
// for that loan to end. The control scratch never holds a payload.
func ReadLimitedHolder(r io.Reader, buf []byte, control *[HeaderSize + 8]byte, remaining func() uint64, refill func() bool, drain func() error) ([]byte, error) {
	if control == nil || drain == nil {
		return nil, errJoinLimits
	}
	return readLimitedJoin(r, buf, control[:], true, remaining, refill, drain)
}

func readLimitedJoin(r io.Reader, buf, control []byte, holder bool, remaining func() uint64, refill func() bool, drain func() error) ([]byte, error) {
	if r == nil || remaining == nil || len(buf) < HeaderSize {
		return nil, errJoinLimits
	}
	h := control[:HeaderSize]
	if _, err := io.ReadFull(r, h); err != nil {
		return nil, err
	}
	if string(h[:4]) != closedLaneMagic || binary.BigEndian.Uint16(h[4:]) != closedLaneGeneration || h[7] != 0 {
		return nil, errJoinLimits
	}
	n := int(binary.BigEndian.Uint32(h[12:]))
	if n < 0 || n > len(buf)-HeaderSize {
		return nil, errJoinLimits
	}
	lane := binary.BigEndian.Uint32(h[8:])
	if lane == 0 {
		if !holder && drain != nil {
			if err := drain(); err != nil {
				return nil, err
			}
			copy(buf, h)
			control = buf
		}
		if !(holder && h[6] == KindAccept || !holder && h[6] == KindAdmit) ||
			!validShape(h[6], lane, n, true) || refill == nil || !refill() {
			return nil, errJoinLimits
		}
		raw := control[:HeaderSize+n]
		if _, err := io.ReadFull(r, raw[HeaderSize:]); err != nil {
			return nil, err
		}
		if !holder && raw[HeaderSize] != 2 {
			return nil, errJoinLimits
		}
		return raw, nil
	}
	if lane != 1 {
		return nil, errJoinLimits
	}
	switch h[6] {
	case KindBytes:
		if n == 0 || n > MaximumJoinBytes || uint64(HeaderSize+n) > remaining() {
			return nil, errJoinLimits
		}
	case KindJoinOffer:
		if holder || n != 16 {
			return nil, errJoinLimits
		}
	case KindJoinGrant:
		if !holder || n != 8 {
			return nil, errJoinLimits
		}
	case KindJoinDemand, KindEOF:
		if n != 0 {
			return nil, errJoinLimits
		}
	case KindClose:
		if n != 1 {
			return nil, errJoinLimits
		}
	default:
		return nil, errJoinLimits
	}
	if drain != nil && (h[6] == KindBytes || h[6] == KindEOF || h[6] == KindClose || !holder && h[6] == KindJoinDemand) {
		if err := drain(); err != nil {
			return nil, err
		}
		if h[6] == KindBytes {
			copy(buf, h)
			control = buf
		}
	}
	raw := control[:HeaderSize+n]
	if _, err := io.ReadFull(r, raw[HeaderSize:]); err != nil {
		return nil, err
	}
	if h[6] == KindClose && raw[HeaderSize] > 6 {
		return nil, errJoinLimits
	}
	return raw, nil
}
