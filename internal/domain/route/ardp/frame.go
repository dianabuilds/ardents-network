package ardp

import (
	"encoding/binary"
	"errors"
	"io"
	"time"
)

const (
	closedLaneMagic      = "ARDP"
	closedLaneGeneration = uint16(3)
	HeaderSize           = 16
	MaximumBodySize      = 16 << 10
	MaximumJoinBytes     = 64 << 10 // Only on a dedicated paired JOIN lane.

	KindHello            = uint8(1)
	KindAdmit            = uint8(2)
	KindBootstrap        = uint8(3)
	KindOpen             = uint8(4)
	KindAccept           = uint8(5)
	KindBytes            = uint8(6)
	KindCredit           = uint8(7)
	KindEOF              = uint8(8)
	KindClose            = uint8(9)
	KindOperation        = uint8(10)
	KindResult           = uint8(11)
	KindKeepalive        = uint8(12)
	KindForwardingCredit = uint8(13)
	KindForwardRenew     = uint8(14)
	KindForwardReceipt   = uint8(15)

	// ForwardingWindow is the funded receive window of a bulk forwarding child.
	ForwardingWindow = uint32(1536 << 10)
)

func ValidJoinHeader(header []byte) bool {
	return validHeader(header, true)
}

func validHeader(header []byte, joined bool) bool {
	return len(header) == HeaderSize && string(header[:4]) == closedLaneMagic &&
		binary.BigEndian.Uint16(header[4:6]) == closedLaneGeneration && header[7] == 0 &&
		validShape(header[6], binary.BigEndian.Uint32(header[8:12]), int(binary.BigEndian.Uint32(header[12:16])), joined)
}

// validShape uses only the header, before any body allocation or read. Channel
// owners still enforce admission state and their exact 49/50-byte OPEN grammar.
func validShape(kind uint8, lane uint32, size int, joined bool) bool {
	if size < 0 || size > MaximumBodySize {
		return joined && kind == KindBytes && lane == 1 && size > 0 && size <= MaximumJoinBytes
	}
	switch kind {
	case KindHello:
		return lane == 0 && (size == 209 || size == 217)
	case KindAdmit:
		return lane == 0 && size == 355
	case KindBootstrap:
		return lane == 0 && size == 1
	case KindOpen:
		return lane != 0 && (size == 49 || size == 50)
	case KindAccept:
		return lane == 0 && size == 5
	case KindBytes:
		return lane != 0 && size >= 1
	case KindCredit:
		return lane != 0 && size == 4
	case KindEOF:
		return lane != 0 && size == 0
	case KindClose:
		return lane != 0 && size == 1
	case KindOperation:
		return size == 4096 || size == 16384
	case KindResult:
		return size == 16384
	case KindKeepalive:
		return lane == 0 && size == 0
	case KindForwardingCredit:
		return size == 4
	case KindForwardRenew:
		return lane == 0 && size == forwardRequestSize
	case KindForwardReceipt:
		return lane == 0 && size == forwardReceiptSize
	}
	return false
}

// Purpose is the one current recipient role purpose of a v3 channel.
// It is public routing context, never a Target, Name, or holder identity.
type Purpose uint8

const (
	PurposeIssuer        Purpose = 1
	PurposeName          Purpose = 2
	PurposeReachability  Purpose = 3
	PurposeIntroduction  Purpose = 4
	PurposeSubmission    Purpose = 5
	PurposeDataJoin      Purpose = 6
	PurposeForwarding    Purpose = 7
	PurposeAuthorization Purpose = 8
)

// Frame is one bounded generation-3 ARDP frame. Lane zero is used
// for channel admission and ordinary terminal operations; JOIN uses lane one.
// Callers enforce the authenticated allocation and activation of each lane.
type Frame struct {
	Kind uint8
	Lane uint32
	Body []byte
}

// Hello binds one channel to exact State and recipient duty facts.
type Hello struct {
	NetworkID, StateGeneration, StateDigest, ProfileDigest, RecipientNodeID [32]byte
	RecipientDutyGeneration                                                 uint64
	Purpose                                                                 Purpose
	ChannelNonce                                                            [32]byte
	Deadline                                                                time.Time
	FirstUntil                                                              time.Time // optional shorter initial Forward payment, never authority
}

// EncodeFrame writes the one canonical ARDP frame representation.
func EncodeFrame(frame Frame) ([]byte, error) {
	return encodeFrame(frame, false)
}

func EncodeJoinFrame(frame Frame) ([]byte, error) {
	return encodeFrame(frame, true)
}

func encodeFrame(frame Frame, joined bool) ([]byte, error) {
	if !validFrame(frame, joined) {
		return nil, errors.New("closed lane frame is invalid")
	}
	raw := make([]byte, HeaderSize+len(frame.Body))
	putHeader(raw, frame.Kind, frame.Lane)
	copy(raw[HeaderSize:], frame.Body)
	return raw, nil
}

// EncodeBytesInPlace fills the reserved header before an already retained body.
// It uses the same frame grammar as the ordinary allocating encoder.
func EncodeBytesInPlace(raw []byte, lane uint32, joined bool) error {
	if !validShape(KindBytes, lane, len(raw)-HeaderSize, joined) {
		return errors.New("closed lane frame is invalid")
	}
	putHeader(raw, KindBytes, lane)
	return nil
}

func putHeader(raw []byte, kind uint8, lane uint32) {
	copy(raw[:4], closedLaneMagic)
	binary.BigEndian.PutUint16(raw[4:6], closedLaneGeneration)
	raw[6], raw[7] = kind, 0
	binary.BigEndian.PutUint32(raw[8:12], lane)
	binary.BigEndian.PutUint32(raw[12:16], uint32(len(raw)-HeaderSize))
}

// ReadFrame reads one bounded frame without accepting a declared
// body before its header and maximum have been checked.
func ReadFrame(reader io.Reader) (Frame, error) {
	var header [HeaderSize]byte
	return ReadFrameInto(reader, &header, false, nil)
}

// ReadFrameInto uses the caller's header scratch. After validating the header
// of a BYTES frame, it may read into an exact-sized buffer lent by its queue
// owner. The owner keeps that buffer through the read and decides whether to
// publish it. Control bodies remain independently owned.
func ReadFrameInto(reader io.Reader, header *[HeaderSize]byte, joined bool, payload func(lane uint32, size int) []byte) (Frame, error) {
	if reader == nil {
		return Frame{}, errors.New("closed lane reader is missing")
	}
	if header == nil {
		return Frame{}, errors.New("closed lane header storage is missing")
	}
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return Frame{}, err
	}
	if !validHeader(header[:], joined) {
		return Frame{}, errors.New("closed lane header is invalid")
	}
	length := int(binary.BigEndian.Uint32(header[12:16]))
	frame := Frame{Kind: header[6], Lane: binary.BigEndian.Uint32(header[8:12])}
	if frame.Kind == KindBytes && payload != nil {
		frame.Body = payload(frame.Lane, length)
	}
	if frame.Body == nil || len(frame.Body) != length {
		frame.Body = make([]byte, length)
	}
	if _, err := io.ReadFull(reader, frame.Body); err != nil {
		return Frame{}, err
	}
	if !validBody(frame) {
		return Frame{}, errors.New("closed lane frame is invalid")
	}
	return frame, nil
}

// WriteFrame writes one complete validated frame.
func WriteFrame(writer io.Writer, frame Frame) error {
	raw, err := EncodeFrame(frame)
	if err != nil {
		return err
	}
	return writeAll(writer, raw)
}

func writeAll(writer io.Writer, value []byte) error {
	for len(value) != 0 {
		count, err := writer.Write(value)
		if err != nil {
			return err
		}
		if count <= 0 || count > len(value) {
			return io.ErrShortWrite
		}
		value = value[count:]
	}
	return nil
}

// EncodeHello returns the exact lane-zero HELLO body.
func EncodeHello(hello Hello) ([]byte, error) {
	if !ValidHello(hello) {
		return nil, errors.New("closed HELLO is invalid")
	}
	body := make([]byte, 0, 209)
	for _, value := range [][32]byte{hello.NetworkID, hello.StateGeneration, hello.StateDigest, hello.ProfileDigest, hello.RecipientNodeID} {
		body = append(body, value[:]...)
	}
	body = binary.BigEndian.AppendUint64(body, hello.RecipientDutyGeneration)
	body = append(body, byte(hello.Purpose))
	body = append(body, hello.ChannelNonce[:]...)
	body = binary.BigEndian.AppendUint64(body, uint64(hello.Deadline.Unix()))
	if !hello.FirstUntil.IsZero() {
		body = binary.BigEndian.AppendUint64(body, uint64(hello.FirstUntil.Unix()))
	}
	return body, nil
}

// DecodeHello parses the original or explicitly bounded Forward HELLO.
func DecodeHello(body []byte) (Hello, error) {
	if len(body) != 209 && len(body) != 217 {
		return Hello{}, errors.New("closed HELLO length is invalid")
	}
	hello := Hello{}
	offset := 0
	for _, value := range []*[32]byte{&hello.NetworkID, &hello.StateGeneration, &hello.StateDigest, &hello.ProfileDigest, &hello.RecipientNodeID} {
		copy(value[:], body[offset:offset+32])
		offset += 32
	}
	hello.RecipientDutyGeneration = binary.BigEndian.Uint64(body[offset : offset+8])
	offset += 8
	hello.Purpose = Purpose(body[offset])
	offset++
	copy(hello.ChannelNonce[:], body[offset:offset+32])
	offset += 32
	seconds := binary.BigEndian.Uint64(body[offset : offset+8])
	if seconds > 1<<63-1 {
		return Hello{}, errors.New("closed HELLO deadline is invalid")
	}
	hello.Deadline = time.Unix(int64(seconds), 0).UTC()
	if len(body) == 217 {
		paid := binary.BigEndian.Uint64(body[209:])
		if paid == 0 || paid >= seconds {
			return Hello{}, errors.New("invalid first Forward interval")
		}
		hello.FirstUntil = time.Unix(int64(paid), 0).UTC()
	}
	if !ValidHello(hello) {
		return Hello{}, errors.New("closed HELLO facts are invalid")
	}
	return hello, nil
}

// AcceptFrame returns the exact fixed admission acknowledgement. A
// refusal has zero credit and exposes no detailed path-or-policy oracle.
func AcceptFrame(status uint8, credit uint32) (Frame, error) {
	if status > 4 || status != 0 && credit != 0 {
		return Frame{}, errors.New("closed acceptance is invalid")
	}
	body := make([]byte, 5)
	body[0] = status
	binary.BigEndian.PutUint32(body[1:], credit)
	return Frame{Kind: KindAccept, Lane: 0, Body: body}, nil
}

// DecodeAcceptFrame accepts only a lane-zero fixed acknowledgement.
func DecodeAcceptFrame(frame Frame) (status uint8, credit uint32, err error) {
	if frame.Kind != KindAccept || frame.Lane != 0 || len(frame.Body) != 5 || frame.Body[0] > 4 || frame.Body[0] != 0 && binary.BigEndian.Uint32(frame.Body[1:]) != 0 {
		return 0, 0, errors.New("closed acceptance is invalid")
	}
	return frame.Body[0], binary.BigEndian.Uint32(frame.Body[1:]), nil
}

// ValidFrame checks a complete frame's kind, lane, and exact body size.
func ValidFrame(frame Frame) bool {
	return validFrame(frame, false)
}

func ValidJoinFrame(frame Frame) bool {
	return validFrame(frame, true)
}

func validFrame(frame Frame, joined bool) bool {
	return validShape(frame.Kind, frame.Lane, len(frame.Body), joined) && validBody(frame)
}

// validBody checks values after the frame shape has been validated.
func validBody(frame Frame) bool {
	switch frame.Kind {
	case KindBootstrap:
		return frame.Body[0] == 1 || frame.Body[0] == 2
	case KindCredit:
		credit := binary.BigEndian.Uint32(frame.Body)
		return credit != 0 && credit <= 65536
	case KindForwardingCredit:
		return binary.BigEndian.Uint32(frame.Body) == ForwardingWindow
	case KindClose:
		return frame.Body[0] <= 6
	}
	return true
}

// ForwardingCredit binds the fixed window to either the admission exchange
// (lane zero) or the one child borrowing that reservation in this direction.
func ForwardingCredit(lane uint32) Frame {
	return Frame{Kind: KindForwardingCredit, Lane: lane, Body: binary.BigEndian.AppendUint32(nil, ForwardingWindow)}
}

// ValidHello checks the fixed nonzero and canonical HELLO facts.
func ValidHello(hello Hello) bool {
	if first := hello.FirstUntil; !first.IsZero() && ((hello.Purpose != PurposeForwarding && hello.Purpose != PurposeDataJoin) || first.Unix() <= 0 || first != first.UTC().Truncate(time.Second) || !first.Before(hello.Deadline)) {
		return false
	}
	return hello.NetworkID != [32]byte{} && hello.StateGeneration != [32]byte{} && hello.StateDigest != [32]byte{} &&
		hello.ProfileDigest != [32]byte{} && hello.RecipientNodeID != [32]byte{} && hello.RecipientDutyGeneration != 0 &&
		ValidPurpose(hello.Purpose) && hello.ChannelNonce != [32]byte{} && !hello.Deadline.IsZero() &&
		hello.Deadline == hello.Deadline.UTC().Truncate(time.Second)
}

// AdmissionService identifies the two bounded control exchanges with a
// separately held terminal reservation. It grants no choice of recipient.
func (p Purpose) AdmissionService() bool { return p == PurposeIssuer || p == PurposeAuthorization }

// ValidPurpose checks the selected generation-3 purpose vocabulary.
func ValidPurpose(purpose Purpose) bool {
	return purpose >= PurposeIssuer && purpose <= PurposeAuthorization
}

// InitialEnd is the upper bound on the first spend. Deadline independently
// bounds the original authenticated operation and its child openings.
func (h Hello) InitialEnd() time.Time {
	if !h.FirstUntil.IsZero() {
		return h.FirstUntil
	}
	return h.Deadline
}

// PaymentBytes accounts for the optional extension inside the bound HELLO.
func (h Hello) PaymentBytes() uint64 {
	if !h.FirstUntil.IsZero() {
		return 8
	}
	return 0
}
