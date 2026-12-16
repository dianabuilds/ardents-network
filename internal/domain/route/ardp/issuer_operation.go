package ardp

import (
	"encoding/binary"
	"errors"
	"io"
)

const IssuerBodySize = 16384

// EncodeIssuerRequest wraps the Admission-owned batch without interpreting it.
// Admission owns its exact length, proof and zero padding validation.
func EncodeIssuerRequest(nonce [32]byte, batch []byte) ([]byte, error) {
	body := make([]byte, IssuerBodySize)
	if err := wrapIssuerRequest(body, nonce, len(batch)); err != nil {
		return nil, err
	}
	copy(body[33:], batch)
	return body, nil
}

// Leave the batch region untouched so the holder can fill it directly.
func wrapIssuerRequest(body []byte, nonce [32]byte, size int) error {
	if nonce == [32]byte{} || size < 1 || size > IssuerBodySize-33 {
		return errors.New("route issuer request invalid")
	}
	body[0] = 1
	copy(body[1:33], nonce[:])
	clear(body[33+size:])
	return nil
}

// IssuerFrame belongs to one holder exchange through joined Stock completion.
// Its request and result occupy the same storage at disjoint times.
type IssuerFrame [HeaderSize + IssuerBodySize]byte

// RequestBuffer lends only the opaque batch area during caller preparation.
func (f *IssuerFrame) RequestBuffer() []byte { return f[HeaderSize+33:] }

// WriteRequest sends one ordinary lane-zero OPERATION with canonical padding.
func (f *IssuerFrame) WriteRequest(w io.Writer, nonce [32]byte, size int) error {
	if err := wrapIssuerRequest(f[HeaderSize:], nonce, size); err != nil {
		return err
	}
	putHeader(f[:], KindOperation, 0)
	return writeAll(w, f[:])
}

// ReadResult borrows the payload until the holder clears the frame.
func (f *IssuerFrame) ReadResult(r io.Reader, nonce [32]byte) (uint8, []byte, error) {
	header := f[:HeaderSize]
	if _, err := io.ReadFull(r, header); err != nil {
		return 0, nil, err
	}
	if !validHeader(header, false) {
		return 0, nil, errors.New("closed lane header is invalid")
	}
	// As with ReadFrame, consume a valid bounded frame before checking purpose.
	body := f[HeaderSize:][:binary.BigEndian.Uint32(header[12:16])]
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, err
	}
	frame := Frame{Kind: header[6], Lane: binary.BigEndian.Uint32(header[8:12]), Body: body}
	if !validBody(frame) {
		return 0, nil, errors.New("closed lane frame is invalid")
	}
	if frame.Kind != KindResult || frame.Lane != 0 {
		return 0, nil, errors.New("route issuer RESULT required")
	}
	return DecodeIssuerResult(body, nonce)
}

// DecodeIssuerRequest borrows the padded Admission payload from body. It grants
// no permission and does not duplicate the Admission batch grammar.
func DecodeIssuerRequest(body []byte) ([32]byte, []byte, error) {
	var nonce [32]byte
	if len(body) != IssuerBodySize || body[0] != 1 {
		return nonce, nil, errors.New("route issuer operation invalid")
	}
	copy(nonce[:], body[1:33])
	if nonce == [32]byte{} {
		return nonce, nil, errors.New("route issuer nonce invalid")
	}
	return nonce, body[33:], nil
}

// EncodeIssuerResult returns the exact terminal envelope around the fixed
// Admission result payload. The caller owns the truthful outcome decision.
func EncodeIssuerResult(nonce [32]byte, status uint8, payload []byte) ([]byte, error) {
	if nonce == [32]byte{} || status > 4 || len(payload) != IssuerBodySize-37 {
		return nil, errors.New("route issuer result invalid")
	}
	body := make([]byte, IssuerBodySize)
	copy(body[:32], nonce[:])
	body[32] = status
	binary.BigEndian.PutUint32(body[33:37], uint32(len(payload)))
	copy(body[37:], payload)
	return body, nil
}

// DecodeIssuerResult checks this terminal's own nonce and fixed payload width.
// Admission and Stock separately verify outcome grammar and blinded signatures.
func DecodeIssuerResult(body []byte, nonce [32]byte) (uint8, []byte, error) {
	if len(body) != IssuerBodySize || nonce == [32]byte{} || body[32] > 4 || binary.BigEndian.Uint32(body[33:37]) != IssuerBodySize-37 {
		return 0, nil, errors.New("route issuer result invalid")
	}
	var actual [32]byte
	copy(actual[:], body[:32])
	if actual != nonce {
		return 0, nil, errors.New("route issuer result nonce differs")
	}
	return body[32], body[37:], nil
}
