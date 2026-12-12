package stock

import (
	"errors"
	"time"
)

// ErrRetainedIssuerControl reports a presentation refused to preserve the
// original Reader successor's exact issuer Control.
var ErrRetainedIssuerControl = errors.New("admission issuer Control retained for the next Reader Source")

// ExchangeBinding is the opaque application-selected delivery identity.
// It selects no route and has no transport capabilities.
type ExchangeBinding struct{ ID, ProfileDigest [32]byte }

// Presentation binds token consumption to the intended receiver and operation.
type Presentation struct {
	NetworkID, StateGeneration, StateDigest, ProfileDigest [32]byte
	RecipientNodeID, ChannelNonce                          [32]byte
	RecipientDutyGeneration                                uint64
	Deadline                                               time.Time

	// KeepForward leaves one token for this exact Forward challenge in Stock.
	// Only local runtime composition can request it.
	KeepForward bool `json:"-"`
	// KeepIssuerControl leaves one token for this exact issuer Control challenge.
	KeepIssuerControl bool `json:"-"`
}
