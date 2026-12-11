package issuance

import "github.com/dianabuilds/ardents-network/internal/domain/admission/quota"

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"

	"github.com/cloudflare/circl/blindsign/blindrsa"
)

func matchingInventory(store Store, b quota.LedgerBinding) (Inventory, error) {
	v, err := store.Inventory()
	if err != nil {
		return Inventory{}, err
	}
	if _, err = quota.BindingDigest(b); err != nil {
		return Inventory{}, ErrInvalid
	}
	if (b.PermissionSigner != [32]byte{}) != v.Binding.ShortCohorts || b.Network != v.Binding.Network || b.Issuer != v.Binding.Issuer || !b.Start.Equal(v.Binding.Start) || !b.End.Equal(v.Binding.End) || len(b.Keys) != len(v.Keys) {
		return Inventory{}, ErrInvalid
	}
	for i, k := range b.Keys {
		p := v.Keys[i]
		if k.Window != p.Window || k.Class != p.Class || !bytes.Equal(k.SPKI, p.SPKI) {
			return Inventory{}, ErrInvalid
		}
	}
	return v, nil
}

// The only callers are confirmed issuance and private retained-result checking.
// No method exposes arbitrary blinded signing to a command or another package.
func (store Store) sign(ctx context.Context, batch []byte) ([]byte, error) {
	request, err := admission.DecodeClosedTokenBatch(batch)
	if store.state == nil || err != nil {
		return nil, ErrInvalid
	}
	s := store.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	if err := s.checkRetained(); err != nil {
		return nil, err
	}
	raw, _, err := readOwned(s.root, "issuer.keys", maximumMaterial)
	if err != nil {
		s.failure = err
		return nil, err
	}
	defer clear(raw)
	// Open fully validated these exact material bytes and their inventory.
	// Equality to the retained material digest preserves that proof without
	// reparsing every immutable private key (the same argument checkRetained
	// makes); only the target key is parsed below.
	if sha256.Sum256(raw) != s.material {
		s.failure = ErrUnavailable
		return nil, ErrUnavailable
	}
	target := -1
	window := uint64(request.WindowStart.Unix())
	class := request.Class
	for i, k := range s.inventory.Keys {
		if k.Window == window && k.Class == class && bytes.Equal(k.SPKI, request.SPKI[:]) {
			target = i
		}
	}
	if target < 0 {
		return nil, ErrInvalid
	}
	offset := 8 + len(bindingBytes(s.inventory.Binding)) + 2
	for i := 0; i < target; i++ {
		offset += 11 + int(binary.BigEndian.Uint16(raw[offset+9:]))
	}
	n := int(binary.BigEndian.Uint16(raw[offset+9:]))
	key, err := x509.ParsePKCS1PrivateKey(raw[offset+11 : offset+11+n])
	if err != nil {
		s.failure = ErrUnavailable
		return nil, ErrUnavailable
	}
	result := admission.ClosedTokenBatchResult{Status: admission.ClosedTokenIssued}
	signer := blindrsa.NewSigner(key)
	for _, blinded := range request.BlindedRequests {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		sig, err := signer.BlindSign(blinded[3:])
		if errors.Is(err, blindrsa.ErrUnexpectedSize) || errors.Is(err, blindrsa.ErrInvalidMessageLength) {
			return nil, ErrInvalid
		}
		if err != nil || len(sig) != 256 {
			s.failure = errors.Join(ErrUnavailable, err)
			return nil, s.failure
		}
		result.Signatures = append(result.Signatures, sig)
	}
	if err := s.checkRetained(); err != nil {
		return nil, err
	}
	return admission.EncodeClosedTokenBatchResult(result)
}
