package ardp

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"time"
)

// Each side of each original protected channel has its own sequence and local
// exporter binding. Sequence one follows admission; the predecessor of every
// later request is the commitment of that side's last committed request.
const (
	forwardTokenSize   = 354
	forwardRequestSize = 32 + 8 + 32 + 1 + 8 + forwardTokenSize
	forwardReceiptSize = 8 + 32 + 8 + 8
)

type ForwardRequest struct {
	Binding, Previous [32]byte
	Sequence          uint64
	RefillBytes       bool
	Until             time.Time
	Token             []byte
}

func (r ForwardRequest) Frame() (Frame, error) {
	if r.Binding == [32]byte{} || r.Sequence == 0 || (r.Sequence == 1) != (r.Previous == [32]byte{}) ||
		len(r.Token) != forwardTokenSize || r.Until.Unix() <= 0 || r.Until.Nanosecond() != 0 {
		return Frame{}, errors.New("invalid forward renewal request")
	}
	body := make([]byte, forwardRequestSize)
	copy(body[:32], r.Binding[:])
	binary.BigEndian.PutUint64(body[32:40], r.Sequence)
	copy(body[40:72], r.Previous[:])
	if r.RefillBytes {
		body[72] = 1
	}
	binary.BigEndian.PutUint64(body[73:81], uint64(r.Until.Unix()))
	copy(body[81:], r.Token)
	return Frame{Kind: KindForwardRenew, Body: body}, nil
}

// DecodeForwardRequest borrows the token from this bounded input frame.
// The receiver clears that frame after its admission operation joins.
func DecodeForwardRequest(f Frame) (ForwardRequest, error) {
	if f.Kind != KindForwardRenew || f.Lane != 0 || len(f.Body) != forwardRequestSize {
		return ForwardRequest{}, errors.New("invalid forward renewal frame")
	}
	seconds := binary.BigEndian.Uint64(f.Body[73:81])
	r := ForwardRequest{Binding: [32]byte(f.Body[:32]), Sequence: binary.BigEndian.Uint64(f.Body[32:40]), Previous: [32]byte(f.Body[40:72]), RefillBytes: f.Body[72] == 1, Until: time.Unix(int64(seconds), 0).UTC(), Token: f.Body[81:]}
	if r.Binding == [32]byte{} || r.Sequence == 0 || (r.Sequence == 1) != (r.Previous == [32]byte{}) || f.Body[72] > 1 || seconds == 0 || seconds > math.MaxInt64 {
		return ForwardRequest{}, errors.New("invalid forward renewal fields")
	}
	return r, nil
}

type ForwardReceipt struct {
	Sequence uint64
	Request  [32]byte
	Until    time.Time
	Bytes    uint64
}

// CommitForward describes the granted effects at the accounted request
// position. It encodes no permission to perform a spend or change any timer.
func CommitForward(request Frame, until time.Time, bytes uint64) (ForwardReceipt, error) {
	r, err := DecodeForwardRequest(request)
	if err != nil || !until.Equal(r.Until) || bytes == 0 {
		return ForwardReceipt{}, errors.New("forward commitment disagrees with request")
	}
	return ForwardReceipt{Sequence: r.Sequence, Request: sha256.Sum256(request.Body), Until: r.Until, Bytes: bytes}, nil
}

// RefuseForward records an authenticated decision with no new bytes or time.
// The next sequence follows its commitment, while the prior grant stays live.
func RefuseForward(frame Frame, current time.Time) (ForwardReceipt, error) {
	r, err := DecodeForwardRequest(frame)
	if err != nil || current.Unix() <= 0 || current.Nanosecond() != 0 || current.After(r.Until) {
		return ForwardReceipt{}, errors.New("invalid retained forward horizon")
	}
	return ForwardReceipt{Sequence: r.Sequence, Request: sha256.Sum256(frame.Body), Until: current}, nil
}

func (r ForwardReceipt) Frame() (Frame, error) {
	if r.Sequence == 0 || r.Request == [32]byte{} || r.Until.Unix() <= 0 || r.Until.Nanosecond() != 0 {
		return Frame{}, errors.New("invalid forward renewal receipt")
	}
	body := make([]byte, forwardReceiptSize)
	binary.BigEndian.PutUint64(body[:8], r.Sequence)
	copy(body[8:40], r.Request[:])
	binary.BigEndian.PutUint64(body[40:48], uint64(r.Until.Unix()))
	binary.BigEndian.PutUint64(body[48:], r.Bytes)
	return Frame{Kind: KindForwardReceipt, Body: body}, nil
}

func DecodeForwardReceipt(f Frame) (ForwardReceipt, error) {
	if f.Kind != KindForwardReceipt || f.Lane != 0 || len(f.Body) != forwardReceiptSize {
		return ForwardReceipt{}, errors.New("invalid forward receipt frame")
	}
	seconds := binary.BigEndian.Uint64(f.Body[40:48])
	r := ForwardReceipt{Sequence: binary.BigEndian.Uint64(f.Body[:8]), Request: [32]byte(f.Body[8:40]), Until: time.Unix(int64(seconds), 0).UTC(), Bytes: binary.BigEndian.Uint64(f.Body[48:])}
	if r.Sequence == 0 || r.Request == [32]byte{} || seconds == 0 || seconds > math.MaxInt64 {
		return ForwardReceipt{}, errors.New("invalid forward receipt fields")
	}
	return r, nil
}

// CheckNext applies to one original receiver after verifying its live role
// and before any new capacity or token effect. A duplicate returns the saved
// receipt; the receiving owner never installs the byte limit again.
func (last ForwardReceipt) CheckNext(request Frame, binding [32]byte) (ForwardRequest, bool, error) {
	r, err := DecodeForwardRequest(request)
	if err != nil || r.Binding != binding {
		return ForwardRequest{}, false, errors.New("forward renewal binding differs")
	}
	if last.Sequence == r.Sequence && last.Request == sha256.Sum256(request.Body) {
		return r, true, nil
	}
	if last.Sequence == math.MaxUint64 || r.Sequence != last.Sequence+1 || r.Previous != last.Request {
		return ForwardRequest{}, false, errors.New("forward renewal predecessor differs")
	}
	return r, false, nil
}
