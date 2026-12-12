package spending

import "errors"

const (
	freshRootAvailable uint32 = iota + 1
	freshRootTaken
	freshRootInitializing
	freshRootFinished
)

// FreshRoot is a one-use fact of successful exclusive journal creation and
// durability. Retained opens never issue it. It grants no token or peer rights
// and exposes neither the spend journal nor its live lease.
type FreshRoot struct{ owner *Ledger }

// RootInitialization retains the original fresh owner's lifecycle across a
// companion root's independent filesystem effects. Check precedes effects;
// Complete must succeed before that companion is made available to consumers.
// An interrupted initialization cannot be retried with the same fact.
type RootInitialization struct{ owner *Ledger }

// TakeFreshRoot transfers the creation fact once, before any admission attempt.
func (ledger *Ledger) TakeFreshRoot() (*FreshRoot, error) {
	if err := ledger.advanceFreshRoot(freshRootAvailable, freshRootTaken); err != nil {
		return nil, err
	}
	return &FreshRoot{owner: ledger}, nil
}

// InvalidateFreshRoot permanently retires creation evidence on any receiving
// attempt, including one refused before token verification or durable spending.
func (ledger *Ledger) InvalidateFreshRoot() {
	if ledger == nil {
		return
	}
	ledger.freshRootPhase.Store(0)
}

// BeginDuty binds a companion history to the original ledger's exact public
// duty. The journal itself supplies the cohort format from its signed profile.
func (fact *FreshRoot) BeginDuty(network, profile, receiver [32]byte, duty uint64) (*RootInitialization, error) {
	if fact == nil || fact.owner == nil {
		return nil, errors.New("fresh receiving root unavailable")
	}
	return fact.Begin(Binding{NetworkID: network, ProfileDigest: profile, ReceiverNodeID: receiver, ReceiverDutyGeneration: duty, ShortCohorts: fact.owner.binding.ShortCohorts})
}

// Begin consumes the fact for exactly the original public receiving binding.
// A failed consumption also spends the fact; it cannot select another binding.
func (fact *FreshRoot) Begin(binding Binding) (*RootInitialization, error) {
	if fact == nil || fact.owner == nil {
		return nil, errors.New("fresh receiving root unavailable")
	}
	ledger := fact.owner
	next := freshRootInitializing
	if binding != ledger.binding {
		next = freshRootFinished
	}
	if err := ledger.advanceFreshRoot(freshRootTaken, next); err != nil {
		return nil, err
	}
	if next == freshRootFinished {
		return nil, errors.New("fresh receiving root binding differs")
	}
	return &RootInitialization{owner: ledger}, nil
}

// Check refuses stale owners before each initialization effect. A concurrent
// admission or close during independent I/O is caught again by Complete.
func (initialization *RootInitialization) Check() error {
	return initialization.check(false)
}

// Complete consumes the final handoff. Failed or repeated completion never
// authorizes publication, even if the filesystem already contains complete bytes.
func (initialization *RootInitialization) Complete() error {
	return initialization.check(true)
}

func (initialization *RootInitialization) check(complete bool) error {
	if initialization == nil || initialization.owner == nil {
		return errors.New("receiving root initialization unavailable")
	}
	next := freshRootInitializing
	if complete {
		next = freshRootFinished
	}
	return initialization.owner.advanceFreshRoot(freshRootInitializing, next)
}

// The mutex protects the original journal handles through the custody check.
// Revocation can race that I/O: commit even a read-only Check against the
// expected phase afterwards. No transition can restore the revoked phase.
func (ledger *Ledger) advanceFreshRoot(from, to uint32) error {
	if ledger == nil {
		return errors.New("fresh receiving root unavailable")
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if ledger.closed || ledger.Failure().Err() != nil || ledger.freshRootPhase.Load() != from {
		return errors.New("fresh receiving root unavailable")
	}
	if err := ledger.checkOriginal(); err != nil {
		return err
	}
	if !ledger.freshRootPhase.CompareAndSwap(from, to) {
		return errors.New("fresh receiving root unavailable")
	}
	return nil
}
