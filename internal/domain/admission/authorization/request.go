package authorization

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

var errRequest = errors.New("invalid Permission authorization request")

type operation byte

const (
	activate operation = iota + 1
	status
	grant
)

// The non-signature portion is stable across connections. The proof also
// binds the current authenticated TLS exporter, never retained in a receipt.
type request struct {
	operation                                       operation
	cold                                            bool
	scope, key, nonce, session, replacement, holder [32]byte
	sequence                                        uint64
	maxima                                          [3]uint32
	proof                                           [64]byte
}

const requestMagic = "ARDPAQ01"
const requestSize = 8 + 2 + 6*32 + 8 + 12 + ed25519.SignatureSize

func (r request) body() []byte {
	raw := make([]byte, 0, requestSize)
	raw = append(raw, requestMagic...)
	raw = append(raw, byte(r.operation))
	if r.cold {
		raw = append(raw, 1)
	} else {
		raw = append(raw, 0)
	}
	for _, f := range [][32]byte{r.scope, r.key, r.nonce, r.session, r.replacement, r.holder} {
		raw = append(raw, f[:]...)
	}
	raw = binary.BigEndian.AppendUint64(raw, r.sequence)
	for _, amount := range r.maxima {
		raw = binary.BigEndian.AppendUint32(raw, amount)
	}
	return raw
}

func (r request) valid() bool {
	zero := [32]byte{}
	if r.scope == zero || r.key == zero || r.nonce == zero {
		return false
	}
	switch r.operation {
	case activate:
		return !r.cold && r.session != zero && r.replacement != zero && r.key != r.session && r.key != r.replacement && r.session != r.replacement && r.holder == zero && r.sequence == 0 && r.maxima == [3]uint32{}
	case status:
		// nonce is the exact activation commitment whose staged key asks for status.
		return !r.cold && r.session == zero && r.replacement == zero && r.holder == zero && r.sequence == 0 && r.maxima == [3]uint32{}
	case grant:
		return r.session == zero && r.replacement == zero && r.holder != zero && r.key != r.holder && r.sequence != 0 && r.maxima != [3]uint32{} && r.maxima[0] <= 32 && r.maxima[1] <= 32 && r.maxima[2] <= 2
	default:
		return false
	}
}

func proofTranscript(raw []byte, exporter [32]byte) []byte {
	t := append([]byte("ardents-permission-session-proof-v1\x00"), exporter[:]...)
	return append(t, raw...)
}

func decodeRequest(raw []byte, exporter, scope [32]byte) (request, [32]byte, error) {
	var r request
	if len(raw) != requestSize || string(raw[:8]) != requestMagic || raw[9] > 1 || exporter == [32]byte{} {
		return r, [32]byte{}, errRequest
	}
	r.operation, r.cold = operation(raw[8]), raw[9] == 1
	at := 10
	for _, f := range []*[32]byte{&r.scope, &r.key, &r.nonce, &r.session, &r.replacement, &r.holder} {
		copy(f[:], raw[at:at+32])
		at += 32
	}
	r.sequence = binary.BigEndian.Uint64(raw[at:])
	at += 8
	for i := range r.maxima {
		r.maxima[i] = binary.BigEndian.Uint32(raw[at:])
		at += 4
	}
	copy(r.proof[:], raw[at:])
	if r.scope != scope || !r.valid() || !ed25519.Verify(r.key[:], proofTranscript(raw[:at], exporter), r.proof[:]) {
		return request{}, [32]byte{}, errRequest
	}
	return r, sha256.Sum256(raw[:at]), nil
}

func (r request) sign(key ed25519.PrivateKey, exporter [32]byte) ([]byte, [32]byte, error) {
	if !r.valid() || len(key) != ed25519.PrivateKeySize || r.key != [32]byte(key[ed25519.SeedSize:]) || exporter == [32]byte{} {
		return nil, [32]byte{}, errRequest
	}
	raw := r.body()
	return append(raw, ed25519.Sign(key, proofTranscript(raw, exporter))...), sha256.Sum256(raw), nil
}
