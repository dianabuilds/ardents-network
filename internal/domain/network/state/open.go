package state

import (
	"context"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/state/durable"
)

// Open recovers one state root and verifies any current generation before use.
func Open(input Config) (*State, error) {
	return open(input, nil, nil)
}

// OpenRetained opens already-initialized State history.
// It cannot initialize missing State/participation histories. Signed acceptance,
// conflict, time, serving and joined failure rules remain identical to Open.
func OpenRetained(input Config) (*State, error) {
	resolved, err := validateConfig(input)
	if err != nil {
		return nil, err
	}
	transferred := false
	defer func() {
		if !transferred {
			resolved.source.Close()
		}
	}()
	resolved.retainedHistory = true
	if resolved.permitWork != nil {
		if err = resolved.permitWork(); err != nil {
			return nil, err
		}
	}
	storage, err := durable.OpenRetained(resolved.root, storageLimits())
	if err != nil {
		return nil, err
	}
	state, err := activateState(resolved, storage, nil, nil)
	if err == nil {
		transferred = true
	}
	return state, err
}

// OpenFresh is explicit initial preparation, never a recovery or retained
// runtime opening. It requires a vacant existing root and refuses every prior
// attempt. Ordinary signed acceptance and joined Close remain State-owned.
func OpenFresh(input Config) (*State, error) {
	resolved, err := validateConfig(input)
	if err != nil {
		return nil, err
	}
	transferred := false
	defer func() {
		if !transferred {
			resolved.source.Close()
		}
	}()
	if resolved.permitWork != nil {
		if err := resolved.permitWork(); err != nil {
			return nil, err
		}
	}
	storage, err := durable.OpenFresh(resolved.root, storageLimits())
	if err != nil {
		return nil, err
	}
	state, err := activateState(resolved, storage, nil, nil)
	if err == nil {
		transferred = true
	}
	return state, err
}

func open(input Config, automaticTicks <-chan time.Time, automaticResults chan<- error) (openedState *State, resultErr error) {
	resolved, err := validateConfig(input)
	if err != nil {
		return nil, err
	}
	transferred := false
	defer func() {
		if !transferred {
			resolved.source.Close()
		}
	}()
	if resolved.permitWork != nil {
		if err := resolved.permitWork(); err != nil {
			return nil, err
		}
	}
	storage, err := durable.Open(resolved.root, storageLimits())
	if err != nil {
		return nil, err
	}
	state, err := activateState(resolved, storage, automaticTicks, automaticResults)
	if err == nil {
		transferred = true
	}
	return state, err
}

func activateState(resolved config, storage *durable.Root, automaticTicks <-chan time.Time, automaticResults chan<- error) (openedState *State, resultErr error) {
	opened := false
	defer func() {
		if !opened {
			if closeErr := storage.Close(); closeErr != nil {
				resultErr = errors.Join(resultErr, closeErr)
			}
		}
	}()
	workContext, workCancel := context.WithCancel(context.Background())
	defer func() {
		if !opened {
			workCancel()
		}
	}()
	runtime := &State{config: resolved, storage: storage, workContext: workContext,
		workCancel: workCancel}
	if err := runtime.recover(workContext, automaticTicks, automaticResults); err != nil {
		return nil, err
	}
	opened = true
	return runtime, nil
}

func (s *State) recover(workContext context.Context, automaticTicks <-chan time.Time, automaticResults chan<- error) error {
	if err := s.recoverDistributionHistory(); err != nil {
		return err
	}
	if err := s.recoverSourceWaveGuard(); err != nil {
		return err
	}
	if err := s.startSource(workContext); err != nil {
		return err
	}
	if s.config.automatic > 0 {
		if s.config.initialRefreshFirst {
			s.initialRefreshDone = make(chan struct{})
		}
		s.automaticDone = make(chan struct{})
		s.work.Add(1)
		go func() {
			defer close(s.automaticDone)
			s.runAutomaticRefresh(workContext, automaticTicks, automaticResults)
		}()
	}
	return nil
}

func (s *State) startSource(workContext context.Context) error {
	if !s.config.sourceInfo.Serving {
		return nil
	}
	if s.current == nil {
		return errors.New("source mode requires a current generation")
	}
	// Recovery performed native I/O. Reobserve the original external owner
	// outside State locks before publishing any local Source exposure.
	if s.config.permitWork != nil {
		if err := s.config.permitWork(); err != nil {
			return err
		}
	}
	if err := s.retainSourceServer(); err != nil {
		return err
	}
	if s.config.permitWork != nil {
		if err := s.config.permitWork(); err != nil {
			return errors.Join(err, s.releaseSourceServer())
		}
	}
	s.serverDone = make(chan struct{})
	ready := make(chan error, 1)
	go func() {
		err := s.serveSource(workContext, ready)
		s.mu.Lock()
		s.serverErr = err
		close(s.serverDone)
		s.mu.Unlock()
	}()
	if err := <-ready; err != nil {
		s.workCancel()
		<-s.serverDone
		return errors.Join(err, s.releaseSourceServer())
	}
	return nil
}
