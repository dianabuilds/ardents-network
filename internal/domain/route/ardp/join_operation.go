package ardp

import (
	"encoding/binary"
	"errors"
	"time"
)

const joinCreditVersion = 2

// JoinReceiveOffers lists the exact wire offers in descending order.
func JoinReceiveOffers() [5]uint32 {
	return [...]uint32{768 << 10, 704 << 10, 256 << 10, 128 << 10, 64 << 10}
}

// ValidJoinReceiveCredit reports the finite offers of the versioned JOIN.
func ValidJoinReceiveCredit(bytes uint32) bool {
	for _, offer := range JoinReceiveOffers() {
		if bytes == offer {
			return true
		}
	}
	return false
}

// JoinRequest carries one channel-local request for an opposite-side match.
// Parsing these bytes grants no admission, pairing or Service authority.
type JoinRequest struct {
	Nonce, Secret, Context [32]byte
	Side                   uint8
	Deadline               time.Time
	ReceiveCredit          uint32
}

func validJoinRequest(request JoinRequest) bool {
	return validJoinIdentity(request) && ValidJoinReceiveCredit(request.ReceiveCredit)
}

func validJoinIdentity(request JoinRequest) bool {
	return request.Nonce != [32]byte{} && request.Secret != [32]byte{} && request.Context != [32]byte{} &&
		(request.Side == 1 || request.Side == 2) && request.Deadline.Unix() > 0 &&
		request.Deadline == request.Deadline.UTC().Truncate(time.Second)
}

// EncodeJoinRequest returns exactly one canonical 4096-byte operation 5.
// The transport owner enforces dedicated lane 1 and the original setup bounds.
func EncodeJoinRequest(request JoinRequest) ([]byte, error) {
	if !validJoinRequest(request) {
		return nil, errors.New("route JOIN request invalid")
	}
	body := make([]byte, 4096)
	body[0] = 5
	copy(body[1:33], request.Nonce[:])
	copy(body[33:65], request.Secret[:])
	body[65] = request.Side
	copy(body[66:98], request.Context[:])
	binary.BigEndian.PutUint64(body[98:106], uint64(request.Deadline.Unix()))
	body[106] = joinCreditVersion
	binary.BigEndian.PutUint32(body[107:111], request.ReceiveCredit)
	return body, nil
}

// DecodeJoinRequest accepts only the selected exact grammar and zero padding.
func DecodeJoinRequest(body []byte) (JoinRequest, error) {
	if len(body) != 4096 || body[0] != 5 || body[106] != joinCreditVersion {
		return JoinRequest{}, errors.New("route JOIN operation invalid")
	}
	request, err := decodeJoinIdentity(body)
	if err != nil {
		return JoinRequest{}, err
	}
	request.ReceiveCredit = binary.BigEndian.Uint32(body[107:111])
	if !ValidJoinReceiveCredit(request.ReceiveCredit) {
		return JoinRequest{}, errors.New("route JOIN binding invalid")
	}
	return checkJoinPadding(request, body[111:])
}

// The identity and deadline have the same offsets in both fixed bodies.
// Each caller validates its own version and exact tail before use.
func decodeJoinIdentity(body []byte) (JoinRequest, error) {
	request := JoinRequest{Side: body[65]}
	copy(request.Nonce[:], body[1:33])
	copy(request.Secret[:], body[33:65])
	copy(request.Context[:], body[66:98])
	seconds := binary.BigEndian.Uint64(body[98:106])
	if seconds == 0 || seconds > 1<<63-1 {
		return JoinRequest{}, errors.New("route JOIN deadline invalid")
	}
	request.Deadline = time.Unix(int64(seconds), 0).UTC()
	if !validJoinIdentity(request) {
		return JoinRequest{}, errors.New("route JOIN binding invalid")
	}
	return request, nil
}

func checkJoinPadding(request JoinRequest, padding []byte) (JoinRequest, error) {
	for _, value := range padding {
		if value != 0 {
			return JoinRequest{}, errors.New("route JOIN padding invalid")
		}
	}
	return request, nil
}

// JoinResult binds the local receive offer and the paired send grant.
type JoinResult struct {
	Status                    uint8
	SendCredit, ReceiveCredit uint32
}

func (r JoinResult) valid() bool {
	if r.Status == 0 {
		return ValidJoinReceiveCredit(r.SendCredit) && ValidJoinReceiveCredit(r.ReceiveCredit)
	}
	return r.Status <= 4 && r.SendCredit == 0 && r.ReceiveCredit == 0
}

// EncodeJoinResult keeps acceptance and refusal at exactly 16384 bytes.
// Only the receiving pair owner may authorize an accepted result.
func EncodeJoinResult(nonce [32]byte, result JoinResult) ([]byte, error) {
	if nonce == [32]byte{} || !result.valid() {
		return nil, errors.New("route JOIN result invalid")
	}
	body := make([]byte, 16384)
	copy(body[:32], nonce[:])
	body[32], body[33] = result.Status, joinCreditVersion
	binary.BigEndian.PutUint32(body[34:38], result.SendCredit)
	binary.BigEndian.PutUint32(body[38:42], result.ReceiveCredit)
	return body, nil
}

// DecodeJoinResult binds the fixed result to this channel's request.
// The caller independently enforces its lane and original live bounds.
func DecodeJoinResult(body []byte, nonce [32]byte) (JoinResult, error) {
	if len(body) != 16384 || nonce == [32]byte{} || body[33] != joinCreditVersion {
		return JoinResult{}, errors.New("route JOIN result invalid")
	}
	var actual [32]byte
	copy(actual[:], body[:32])
	if actual != nonce {
		return JoinResult{}, errors.New("route JOIN result nonce differs")
	}
	result := JoinResult{
		Status: body[32], SendCredit: binary.BigEndian.Uint32(body[34:38]),
		ReceiveCredit: binary.BigEndian.Uint32(body[38:42]),
	}
	if !result.valid() {
		return JoinResult{}, errors.New("route JOIN result credit invalid")
	}
	for _, value := range body[42:] {
		if value != 0 {
			return JoinResult{}, errors.New("route JOIN result payload or padding invalid")
		}
	}
	return result, nil
}
