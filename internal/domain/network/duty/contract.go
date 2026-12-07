package duty

import (
	"sync"
	"time"
)

// Config identifies one owner-only local-role root. Create is reserved for an
// explicit Endpoint initialization or a maintained role producer.
type Config struct {
	Root   string
	Clock  func() time.Time
	Create bool

	syncDirectory func(string) error
}

// Duty is one authenticated or locally retained conflict fact. NotAfter is the
// terminal bound for time-held records; direct-source/live remains effective
// until its producer replaces or removes it after joined work, or the explicit
// bounded State repair abandons a verified dead Source invocation. Family is
// the canonical family digest.
type Duty struct {
	Identity [32]byte
	Family   [32]byte
	Class    string
	State    string
	NotAfter time.Time
}

// Store serializes one bounded durable generation and owns its root lease.
type Store struct {
	mu       sync.Mutex
	root     string
	clock    func() time.Time
	lease    rootLease
	state    durableState
	current  string
	closed   bool
	failed   error
	closeErr error
}

// durableState is the one current root format (version 2). ADR-0107 retired
// the historical receiving one-use Transit Grant spend field; the bounded
// version-1 conversion lives in persistence.go.
type durableState struct {
	Version    uint8        `json:"version"`
	Generation uint64       `json:"generation"`
	Previous   string       `json:"previous,omitempty"`
	Duties     []dutyRecord `json:"duties"`
}

type dutyRecord struct {
	Producer [32]byte `json:"producer"`
	Identity [32]byte `json:"identity"`
	Family   [32]byte `json:"family"`
	Class    string   `json:"class"`
	State    string   `json:"state"`
	NotAfter int64    `json:"not_after"`
}

const maximumStateBytes = 64 << 10

// durableStateVersion is the sole written schema version.
const durableStateVersion = uint8(2)
