package admission

import (
	"context"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math/big"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuerprofile"
)

const (
	closedTokenBatchMagic = "ARDIBR01"
	shortTokenBatchMagic  = "ARDIBR02"
	// BlindSignatureSize is the selected RSA blind-signature width in bytes.
	BlindSignatureSize = 256
	// TokenBatchElementSize includes the two-byte type, key hint and blinded value.
	TokenBatchElementSize       = 2 + 1 + BlindSignatureSize
	MaximumBatchTokens          = 32
	maximumClosedTokenBatchSize = 16 << 10
)

// ErrStockUnavailable reports missing local stock before token consumption.
var ErrStockUnavailable = errors.New("admission token stock unavailable")

// ErrControlIssuanceExhausted reports a holder refusing a whole Control batch
// because its remaining signed allocation cannot cover it.
var ErrControlIssuanceExhausted = errors.New("admission Control issuance allocation is exhausted")

// ErrForwardIssuanceExhausted reports the same whole-batch refusal for Forward.
var ErrForwardIssuanceExhausted = errors.New("admission Forward issuance allocation is exhausted")

var closedTokenRequestDomain = []byte("ardents-issuance-request-v1\x00")

// ClosedTokenBatchRequest is the signed, bounded blind-token request sent to
// the State-selected issuer. It contains no Target, Endpoint identity, or
// application bytes.
type ClosedTokenBatchRequest struct {
	Permission      Permission
	RequestID       [32]byte
	Class           uint8
	WindowStart     time.Time
	SPKI            [issuerprofile.TokenSPKISize]byte
	BlindedRequests [][]byte
	Signature       [ed25519.SignatureSize]byte
}

// ClosedTokenBatchStatus is the small issuer result vocabulary. Encrypted
// carrier framing pads every value to the same response shape.
type ClosedTokenBatchStatus uint8

const (
	ClosedTokenIssued ClosedTokenBatchStatus = iota + 1
	ClosedTokenExhausted
	ClosedTokenWithdrawn
	ClosedTokenUnavailable
)

// ClosedTokenBatchResult carries blind signatures only for a committed
// issuance. It has no permission, holder, or application context.
type ClosedTokenBatchResult struct {
	Status     ClosedTokenBatchStatus
	Signatures [][]byte
}

// DecodeClosedTokenBatch verifies one exact signed issuance request before an
// issuer reserves a durable batch outcome.
func DecodeClosedTokenBatch(raw []byte) (ClosedTokenBatchRequest, error) {
	request, err := decodeBatch(raw)
	if err != nil {
		return ClosedTokenBatchRequest{}, err
	}
	if err := ValidateTokenBatchRequest(request); err != nil {
		return ClosedTokenBatchRequest{}, err
	}
	return request, nil
}

// UnpadClosedTokenBatch returns the exact batch prefix of a bounded padded
// transport payload. The returned bytes borrow raw. This checks framing and
// zero padding only; the issuer must still verify permission, holder proof and
// current authority through DecodeClosedTokenBatch and its quota owner.
func UnpadClosedTokenBatch(raw []byte) ([]byte, error) {
	size, err := closedTokenBatchSize(raw)
	if err != nil || size > len(raw) {
		return nil, errors.New("closed token padded batch framing is invalid")
	}
	for _, value := range raw[size:] {
		if value != 0 {
			return nil, errors.New("closed token batch padding is invalid")
		}
	}
	return raw[:size], nil
}

func closedTokenBatchSize(raw []byte) (int, error) {
	if len(raw) < 8 || len(raw) > maximumClosedTokenBatchSize {
		return 0, errors.New("closed token batch framing is invalid")
	}
	size, ok := batchPermissionSize(raw[:8])
	if !ok {
		return 0, errors.New("closed token batch framing is invalid")
	}
	base := TokenBatchBaseSize() + size - PermissionSize
	if len(raw) < base+TokenBatchElementSize {
		return 0, errors.New("closed token batch framing is invalid")
	}
	countOffset := base - ed25519.SignatureSize - 2
	count := int(binary.BigEndian.Uint16(raw[countOffset : countOffset+2]))
	if count < 1 || count > MaximumBatchTokens {
		return 0, errors.New("closed token batch count is invalid")
	}
	return base + count*TokenBatchElementSize, nil
}

func batchPermissionSize(magic []byte) (int, bool) {
	switch string(magic) {
	case closedTokenBatchMagic:
		return PermissionSize, true
	case shortTokenBatchMagic:
		return ShortPermissionSize, true
	default:
		return 0, false
	}
}

// InspectClosedTokenBatch preserves permission refusal categories while sharing
// the canonical parser and holder-proof validation with holder and issuer code.
func InspectClosedTokenBatch(ctx context.Context, raw []byte, facts Facts) (ClosedTokenBatchRequest, Outcome) {
	r, err := decodeBatch(raw)
	if err != nil {
		return ClosedTokenBatchRequest{}, Malformed
	}
	if facts.Class != r.Class || facts.Count != uint32(len(r.BlindedRequests)) {
		return ClosedTokenBatchRequest{}, Binding
	}
	size, _ := batchPermissionSize(raw[:8])
	if outcome := Inspect(ctx, raw[8:8+size], facts); outcome != Accepted {
		return ClosedTokenBatchRequest{}, outcome
	}
	if err := ValidateTokenBatchRequest(r); err != nil {
		if errors.Is(err, ErrBatchSignature) {
			return ClosedTokenBatchRequest{}, Signature
		}
		return ClosedTokenBatchRequest{}, Malformed
	}
	return r, Accepted
}

func decodeBatch(raw []byte) (ClosedTokenBatchRequest, error) {
	size, err := closedTokenBatchSize(raw)
	if err != nil || size != len(raw) {
		return ClosedTokenBatchRequest{}, errors.New("closed token batch framing is invalid")
	}
	offset := 8
	permissionSize, _ := batchPermissionSize(raw[:8])
	permission, err := decodePermission(raw[offset:offset+permissionSize], false)
	if err != nil {
		return ClosedTokenBatchRequest{}, err
	}
	offset += permissionSize
	request := ClosedTokenBatchRequest{Permission: permission}
	copy(request.RequestID[:], raw[offset:offset+32])
	offset += 32
	request.Class = raw[offset]
	offset++
	request.WindowStart = time.Unix(int64(binary.BigEndian.Uint64(raw[offset:offset+8])), 0).UTC()
	offset += 8
	copy(request.SPKI[:], raw[offset:offset+len(request.SPKI)])
	offset += len(request.SPKI)
	count := int(binary.BigEndian.Uint16(raw[offset : offset+2]))
	offset += 2
	if count < 1 || count > MaximumBatchTokens || offset+count*TokenBatchElementSize+ed25519.SignatureSize != len(raw) {
		return ClosedTokenBatchRequest{}, errors.New("closed token batch count is invalid")
	}
	request.BlindedRequests = make([][]byte, 0, count)
	for range count {
		request.BlindedRequests = append(request.BlindedRequests, append([]byte(nil), raw[offset:offset+TokenBatchElementSize]...))
		offset += TokenBatchElementSize
	}
	copy(request.Signature[:], raw[offset:])
	return request, nil
}

// IssuableAt bounds signing and release of a verified request to the
// intersection of its original Permission and key issuance intervals.
func (r ClosedTokenBatchRequest) IssuableAt(at time.Time) bool {
	if at.Before(r.Permission.NotBefore) || !at.Before(r.Permission.NotAfter) {
		return false
	}
	if r.Permission.Delegated {
		return !at.Before(r.WindowStart) && at.Before(r.WindowStart.Add(31*time.Minute))
	}
	return true
}

// ValidateTokenBatchRequest checks the canonical batch and holder proof.
// Permission authority and currentness are independently checked by the quota owner.
func ValidateTokenBatchRequest(request ClosedTokenBatchRequest) error {
	if request.Permission.Signature == [ed25519.SignatureSize]byte{} || request.RequestID == [32]byte{} || request.Class < 1 || request.Class > 3 || request.WindowStart.IsZero() || request.WindowStart != request.WindowStart.UTC() || request.WindowStart.Nanosecond() != 0 ||
		len(request.BlindedRequests) < 1 || len(request.BlindedRequests) > MaximumBatchTokens ||
		request.Permission.Maxima[request.Class-1] < uint32(len(request.BlindedRequests)) {
		return errors.New("closed token batch facts are invalid")
	}
	if request.Permission.Delegated {
		if err := validatePermission(request.Permission); err != nil {
			return err
		}
		// The effect owner selects the exact live key from its current schedule.
		// A signed request can name only a cohort intersecting this short grant.
		if !request.WindowStart.Before(request.Permission.NotAfter) || !request.WindowStart.Add(30*time.Minute+60*time.Second).After(request.Permission.NotBefore) {
			return errors.New("short permission and issuance cohort do not overlap")
		}
	} else if request.WindowStart != request.Permission.NotBefore || request.WindowStart.Truncate(time.Hour) != request.WindowStart {
		return errors.New("closed token batch window is invalid")
	}
	public, err := issuerprofile.ParseKey(request.SPKI[:])
	if err != nil {
		return err
	}
	keyID := sha256.Sum256(request.SPKI[:])
	for _, blinded := range request.BlindedRequests {
		if len(blinded) != TokenBatchElementSize || binary.BigEndian.Uint16(blinded[:2]) != 2 || blinded[2] != keyID[len(keyID)-1] ||
			!ValidTokenElement(blinded[3:], public) {
			return errors.New("closed token blinded request is invalid")
		}
	}
	if !ed25519.Verify(request.Permission.HolderKey[:], TokenBatchTranscript(request), request.Signature[:]) {
		return ErrBatchSignature
	}
	return nil
}

// TokenBatchTranscript returns the exact holder-signature input.
func TokenBatchTranscript(request ClosedTokenBatchRequest) []byte {
	transcript := make([]byte, 0, len(closedTokenRequestDomain)+32+32+1+8+2+sha256.Size)
	if request.Permission.Delegated {
		transcript = append(transcript, "ardents-short-permission-batch-v1\x00"...)
		commitment := sha256.Sum256(append(permissionUnsigned(request.Permission), request.Permission.Signature[:]...))
		transcript = append(transcript, commitment[:]...)
		keyDigest := sha256.Sum256(request.SPKI[:])
		transcript = append(transcript, keyDigest[:]...)
	} else {
		transcript = append(transcript, closedTokenRequestDomain...)
	}
	transcript = append(transcript, request.Permission.PermissionID[:]...)
	transcript = append(transcript, request.RequestID[:]...)
	transcript = append(transcript, request.Class)
	transcript = binary.BigEndian.AppendUint64(transcript, uint64(request.WindowStart.Unix()))
	transcript = binary.BigEndian.AppendUint16(transcript, uint16(len(request.BlindedRequests)))
	requests := make([]byte, 0, len(request.BlindedRequests)*TokenBatchElementSize)
	for _, blinded := range request.BlindedRequests {
		requests = append(requests, blinded...)
	}
	digest := sha256.Sum256(requests)
	clear(requests)
	return append(transcript, digest[:]...)
}

// ValidTokenElement checks the selected blind-request element's range.
func ValidTokenElement(encoded []byte, public *rsa.PublicKey) bool {
	if len(encoded) != BlindSignatureSize || public == nil || public.N == nil {
		return false
	}
	value := new(big.Int).SetBytes(encoded)
	return value.Sign() > 0 && value.Cmp(public.N) < 0
}

// TokenBatchBaseSize is the framing width excluding blinded elements.
func TokenBatchBaseSize() int {
	return len(closedTokenBatchMagic) + PermissionSize + 32 + 1 + 8 + issuerprofile.TokenSPKISize + 2 + ed25519.SignatureSize
}

// ErrBatchSignature distinguishes holder proof from malformed batch fields.
var ErrBatchSignature = errors.New("closed token batch holder signature is invalid")

// EncodeClosedTokenBatch returns the canonical signed issuance batch.
func EncodeClosedTokenBatch(request ClosedTokenBatchRequest) ([]byte, error) {
	if err := ValidateTokenBatchRequest(request); err != nil {
		return nil, err
	}
	permission, err := EncodePermission(request.Permission)
	if err != nil {
		return nil, err
	}
	raw := make([]byte, 0, TokenBatchBaseSize()+len(request.BlindedRequests)*TokenBatchElementSize)
	if request.Permission.Delegated {
		raw = append(raw, shortTokenBatchMagic...)
	} else {
		raw = append(raw, closedTokenBatchMagic...)
	}
	raw = append(raw, permission...)
	raw = append(raw, request.RequestID[:]...)
	raw = append(raw, request.Class)
	raw = binary.BigEndian.AppendUint64(raw, uint64(request.WindowStart.Unix()))
	raw = append(raw, request.SPKI[:]...)
	raw = binary.BigEndian.AppendUint16(raw, uint16(len(request.BlindedRequests)))
	for _, blinded := range request.BlindedRequests {
		raw = append(raw, blinded...)
	}
	return append(raw, request.Signature[:]...), nil
}
