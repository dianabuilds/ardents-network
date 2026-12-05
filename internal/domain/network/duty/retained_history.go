package duty

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func inspectRetainedEntries(root string) (result error) {
	directory, err := os.Open(root)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, directory.Close()) }()
	entries, err := directory.ReadDir(10)
	if err != nil && err != io.EOF {
		return err
	}
	if len(entries) > 9 {
		return errors.New("retained participation inventory exceeds bound")
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") && entry.Name() != rootLockName && entry.Name() != rootMarkerName {
			return errors.New("retained participation has an uncertain prefix")
		}
		info, err := os.Lstat(filepath.Join(root, entry.Name()))
		if err != nil || !retainedRecordMode(info.Mode()) {
			return errors.New("retained participation record access differs")
		}
	}
	return nil
}

func readRetainedHistory(root string) (durableState, string, error) {
	if err := inspectRetainedEntries(root); err != nil {
		return durableState{}, "", err
	}
	generation, name, present, err := loadWatermark(root)
	if err != nil || !present {
		return durableState{}, "", errors.New("retained participation watermark is absent or invalid")
	}
	pointer, err := readBounded(filepath.Join(root, "current"), 65)
	if err != nil || string(pointer) != name+"\n" {
		return durableState{}, "", errors.New("retained participation pointer requires recovery")
	}
	state, err := loadGeneration(root, name)
	if err != nil || state.Generation != generation {
		return durableState{}, "", errors.New("retained participation generation differs")
	}
	return state, name, nil
}

// CheckSourceProducer verifies the exact retained serving obligation without a
// Claim probe or write. Any other record refuses this serving-only repair.
// Native process death remains the State
// repair adapter's independent prerequisite; this method grants no repair right.
func (store *Store) CheckSourceProducer(producer [32]byte, expected Duty) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.closed || store.failed != nil || producer == ([32]byte{}) || expected.Class != "direct-source" || expected.State != "live" {
		return errors.New("source producer inspection is unavailable")
	}
	found := false
	for _, record := range store.state.Duties {
		if record.Producer == producer {
			if found || record.Identity != expected.Identity || record.Family != expected.Family || record.Class != expected.Class || record.State != expected.State || record.NotAfter != expected.NotAfter.Unix() {
				return errors.New("retained Source serving obligation differs")
			}
			found = true
		} else {
			return errors.New("another unresolved participation obligation remains")
		}
	}
	if !found {
		return errors.New("no retained Source serving producer")
	}
	return nil
}

// CheckRetainedSourceGuard checks existing participation under its original
// lease without using the clock or making any changes. With a non-nil expected
// pair it checks the exact outbound Source producer and exposure bound. A nil
// pair checks complete retained history for a wave with no recorded contacts.
func CheckRetainedSourceGuard(ctx context.Context, path string, producer [32]byte, expected *[2]Duty, bound time.Time) (result error) {
	if ctx == nil || path == "" || expected != nil && (producer == ([32]byte{}) || bound.IsZero()) {
		return errors.New("source exposure inspection is unavailable")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if err := inspectRoot(root, false); err != nil {
		return err
	}
	if err := inspectRetainedEntries(root); err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, operationLeaseWait)
	defer cancel()
	lease, err := acquireOperationLeaseMode(bounded, root, false)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, lease.release()) }()
	if err := validateRootPermissions(root); err != nil {
		return err
	}
	if err := verifyRootClaim(root, false); err != nil {
		return err
	}
	state, _, err := readRetainedHistory(root)
	if err != nil || expected == nil {
		return err
	}
	return checkSourceExposures(state.Duties, producer, *expected, bound)
}

func checkSourceExposures(records []dutyRecord, producer [32]byte, expected [2]Duty, bound time.Time) error {
	var found [2]bool
	for _, record := range records {
		if record.Producer != producer {
			continue
		}
		matched := false
		for index, want := range expected {
			if record.Identity == want.Identity && record.Family == want.Family && !found[index] && record.Class == "direct-source" &&
				(record.State == "live" || record.State == "exposed" && record.NotAfter >= bound.Unix()) {
				found[index], matched = true, true
				break
			}
		}
		if !matched {
			return errors.New("retained Source exposure differs")
		}
	}
	if !found[0] || !found[1] {
		return errors.New("retained Source exposures are incomplete")
	}
	return nil
}

// CheckNodeProducer discovers the exact retained live node-duty participation
// fence without a Claim probe or write. Unlike the deterministic Source serving
// producer, the original Node producer identity is random, so the repair finds it
// by the sole live node-duty record and returns its producer key and obligation.
// Any other record refuses this participation-only repair. Native process death
// remains the repair adapter's independent prerequisite; this method grants no
// repair right, and slot claims or spend obligations are never repairable here.
func (store *Store) CheckNodeProducer() ([32]byte, Duty, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.closed || store.failed != nil {
		return [32]byte{}, Duty{}, errors.New("node producer inspection is unavailable")
	}
	var found bool
	var producer [32]byte
	var obligation Duty
	for _, record := range store.state.Duties {
		if record.Class == "node-duty" && record.State == "live" {
			if found {
				return [32]byte{}, Duty{}, errors.New("multiple retained node-duty producers")
			}
			found = true
			producer = record.Producer
			obligation = Duty{Identity: record.Identity, Family: record.Family, Class: record.Class, State: record.State, NotAfter: time.Unix(record.NotAfter, 0).UTC()}
		} else {
			return [32]byte{}, Duty{}, errors.New("another unresolved participation obligation remains")
		}
	}
	if !found {
		return [32]byte{}, Duty{}, errors.New("no retained node-duty producer")
	}
	return producer, obligation, nil
}
