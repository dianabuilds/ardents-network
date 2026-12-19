//go:build join_limits

package ardp

import (
	"encoding/binary"
	"errors"
)

// InitialJoinEnd counts complete lane-1 BYTES frames in one direction.
const InitialJoinEnd = 256 << 10

// DecodeInitialJoinRequest accepts only two exact initial ends. The common
// identity has no consumption CREDIT. No negotiation follows a bad version.
func DecodeInitialJoinRequest(body []byte) (JoinRequest, error) {
	if len(body) != 4096 || body[0] != 5 || body[106] != 3 ||
		binary.BigEndian.Uint64(body[107:115]) != InitialJoinEnd ||
		binary.BigEndian.Uint64(body[115:123]) != InitialJoinEnd {
		return JoinRequest{}, errors.New("route initial JOIN offer invalid")
	}
	request, err := decodeJoinIdentity(body)
	if err != nil {
		return JoinRequest{}, err
	}
	return checkJoinPadding(request, body[123:])
}

// EncodeInitialJoinResult echoes the only accepted local pair of ends.
// No other side's nonce or values cross this boundary.
func EncodeInitialJoinResult(nonce [32]byte, accepted bool) ([]byte, error) {
	if nonce == [32]byte{} {
		return nil, errors.New("route initial JOIN nonce absent")
	}
	body := make([]byte, 16384)
	copy(body, nonce[:])
	body[33] = 3
	if accepted {
		binary.BigEndian.PutUint64(body[34:42], InitialJoinEnd)
		binary.BigEndian.PutUint64(body[42:50], InitialJoinEnd)
	} else {
		body[32] = 1
	}
	return body, nil
}
