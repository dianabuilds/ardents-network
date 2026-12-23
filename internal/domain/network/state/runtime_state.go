package state

import (
	"context"
	"crypto/ed25519"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
	source2 "github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/durable"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/journal"
)

// State owns verified-decision admission, finite Source work, and publication order.
// The durable package holds its exclusive physical root and persisted bytes.
type State struct {
	mu                  stateLock
	profileMu           sync.Mutex
	runtimeMu           sync.Mutex
	readingProfile      bool          // runtimeMu
	pendingRead         *runtimeRound // runtimeMu; detached before physical I/O
	spareRead           *runtimeRound // runtimeMu; empty, with no remaining readers
	runtimeProfile      []byte        // used only by the active runtime observer
	runtimeAdmission    *runtimeAdmission
	verifiedProfile     *profileVerification
	config              config
	current             *epoch.Decision
	pendingDecision     *epoch.Decision
	distribution        journal.Record
	storage             *durable.Root
	serverDone          chan struct{}
	automaticDone       chan struct{}
	initialRefreshDone  chan struct{}
	initialRefreshOnce  sync.Once
	serverErr           error
	terminalErr         error
	automaticErr        error
	activeSource        uint16
	servingPredecessors []duty.Duty
	workContext         context.Context
	workCancel          context.CancelFunc
	work                sync.WaitGroup
	refreshing          bool
	closed              bool
	closing             bool
	closeOnce           sync.Once
	closeErr            error
	sourceCompletion    *sourceCompletion
}

type config struct {
	root                   string
	networkID              [32]byte
	authorities            map[[32]byte]ed25519.PublicKey
	threshold              int
	closedProfileAuthority ed25519.PublicKey
	acceptedProfile        string
	now                    time.Time
	clock                  func() time.Time
	source                 *source2.Plan
	fetchSourceOperation   func(context.Context, int, source2.Message) (source2.Message, error)
	sourceInfo             source2.Details
	observation            time.Time
	observe                func() time.Time
	automatic              time.Duration
	initialRefreshFirst    bool
	permitWork             func() error
	localRoles             string
	retainedHistory        bool
	anchorWall             time.Time
	anchorMono             time.Time
}
