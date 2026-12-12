//go:build linux || darwin

package closedprofile

import (
	"crypto/ed25519"
	"errors"
)

// SigningTranscript validates the unsigned ARDCPR03 or ARDCPR04 body against
// the public State context and binds the message to its version-specific domain.
// It grants no State acceptance or private-key access. Authority is the pinned
// State signer, distinct from the Admission authority carried inside the body.
// The offline producers are Linux-only. Verification uses the same portable
// transcript encoding.
func SigningTranscript(body []byte, context Context) ([]byte, error) {
	if len(body)+ed25519.SignatureSize > MaxSize || len(context.Authority) != ed25519.PublicKeySize {
		return nil, errors.New("closed profile framing is invalid")
	}
	if _, err := parseAt(body, context.StateGeneration, context.NetworkID, context.EpochDigest, context.Epoch, context.Now.UTC(), false); err != nil {
		return nil, err
	}
	return signingTranscript(body), nil
}
