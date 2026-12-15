package hosting

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

const (
	periodStateFile      = "budget.json"
	periodLeaseFile      = "budget.lock"
	periodPolicyPinFile  = "budget.pin"
	periodPendingFile    = "budget.pending"
	maxPeriodStateBytes  = 16 << 10
	periodPolicyPinBytes = 2 * sha256.Size // Hex-encoded SHA-256.
	hostingSchema        = "ardents-hosting-budget-v1"
)

type periodJournal struct {
	root     *os.Root
	syncFile func(*os.File) error
}

func openHostingRoot(path string) (*os.Root, error) {
	if !pathsyntax.IsCleanAbsolute(path) {
		return nil, errors.New("hosting root is invalid")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0002 != 0 {
		return nil, errors.New("hosting root is unavailable")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.Join(errors.New("hosting root changed"), root.Close())
	}
	return root, nil
}

// currentDirectory checks the original descriptor against the operator's
// current directory entry. Never follow a replacement for cleanup.
func (j periodJournal) currentDirectory() bool {
	if j.root == nil {
		return false
	}
	pinned, err := j.root.Stat(".")
	if err != nil {
		return false
	}
	named, err := os.Lstat(j.root.Name())
	return err == nil && named.IsDir() && named.Mode().Perm()&0002 == 0 && os.SameFile(named, pinned)
}

func initializeHosting(path string, policy Policy, reading counters.Reading, now time.Time) (outcome error) {
	if _, err := policy.limit(); err != nil {
		return err
	}
	if now.Before(policy.Start) || !now.Before(policy.End) || reading.Boot == "" || len(reading.Interfaces) != len(policy.Interfaces) {
		return errors.New("hosting initial observation is invalid")
	}
	for index, name := range policy.Interfaces {
		if reading.Interfaces[index].Name != name || reading.Interfaces[index].Index == 0 {
			return errors.New("hosting initial interface is invalid")
		}
	}
	if !pathsyntax.IsCleanAbsolute(path) {
		return errors.New("hosting root is invalid")
	}
	if err := os.Mkdir(path, 0700); err != nil {
		return errors.New("hosting period already exists or cannot be initialized")
	}
	// Any failure after creating the root leaves a potentially committed or
	// partially initialized budget. Never invite automatic reinitialization.
	defer func() {
		if outcome != nil {
			outcome = errors.Join(ErrUncertain, outcome)
		}
	}()
	root, err := openHostingRoot(path)
	if err != nil {
		return err
	}
	// The initializer owns this directory through actual close. A late close
	// failure remains an uncertain initialization, including after readback.
	defer func() { outcome = errors.Join(outcome, root.Close()) }()
	journal := periodJournal{root: root, syncFile: (*os.File).Sync}
	policyBytes, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(policyBytes)
	if err := journal.createFile(periodPolicyPinFile, []byte(hex.EncodeToString(digest[:]))); err != nil {
		return err
	}
	if err := journal.createFile(periodLeaseFile, nil); err != nil {
		return err
	}
	state := hostingState{Schema: hostingSchema, Policy: policy, Used: policy.InitialUsedBytes, Observed: now, Reading: reading}
	if err := journal.writeState(state); err != nil {
		return err
	}
	parent, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(parent.Sync(), parent.Close())
}

func (j periodJournal) createFile(name string, body []byte) error {
	file, err := j.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	count, writeErr := file.Write(body)
	if writeErr == nil && count != len(body) {
		writeErr = io.ErrShortWrite
	}
	syncErr := j.syncFile(file)
	_, statErr := file.Stat()
	return errors.Join(writeErr, syncErr, statErr, file.Close())
}

func readHostingFile(root *os.Root, name string, maximum int64) ([]byte, error) {
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() < 0 || before.Size() > maximum {
		return nil, errors.New("hosting state file is unavailable")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return nil, errors.Join(errors.New("hosting state file changed"), file.Close())
	}
	body, readErr := io.ReadAll(io.LimitReader(file, maximum+1))
	closeErr := file.Close()
	after, afterErr := root.Lstat(name)
	if readErr != nil || closeErr != nil || afterErr != nil || !os.SameFile(opened, after) || int64(len(body)) != before.Size() {
		return nil, errors.New("hosting state read is ambiguous")
	}
	return body, nil
}

func (j periodJournal) readState(forSample bool) (checkedPeriod, error) {
	if _, err := j.root.Lstat(periodPendingFile); err == nil {
		return checkedPeriod{}, errors.Join(ErrUncertain, errors.New("hosting state has an unfinished write"))
	} else if !errors.Is(err, os.ErrNotExist) {
		return checkedPeriod{}, errors.New("hosting pending file is unavailable")
	}
	// Rename can make a file-synced replacement visible even when the writer's
	// directory sync failed. Sample may reuse these bytes without a write of
	// its own, so confirm the directory before readback under the same lease.
	if forSample {
		if err := j.syncDirectory(); err != nil {
			return checkedPeriod{}, errors.Join(ErrUncertain, err)
		}
	}
	return readCommittedHostingState(j.root)
}

func readCommittedHostingState(root *os.Root) (checkedPeriod, error) {
	raw, err := readHostingFile(root, periodStateFile, maxPeriodStateBytes)
	if err != nil {
		return checkedPeriod{}, err
	}
	pin, err := readHostingFile(root, periodPolicyPinFile, periodPolicyPinBytes)
	if err != nil {
		return checkedPeriod{}, err
	}
	return decodeCommittedHostingState(raw, pin)
}

// Shared byte validation lends no root, lease or live accounting authority.
func decodeCommittedHostingState(raw, pin []byte) (checkedPeriod, error) {
	var state hostingState
	var envelope struct {
		State  json.RawMessage `json:"state"`
		SHA256 string          `json:"sha256"`
	}
	if err := decodeHostingCanonical(raw, &envelope); err != nil {
		return checkedPeriod{}, err
	}
	digest := sha256.Sum256(envelope.State)
	if envelope.SHA256 != hex.EncodeToString(digest[:]) {
		return checkedPeriod{}, errors.New("hosting state checksum differs")
	}
	if err := decodeHostingCanonical(envelope.State, &state); err != nil {
		return checkedPeriod{}, err
	}
	limit, err := state.Policy.limit()
	if err != nil || state.Schema != hostingSchema || state.Used < state.Policy.InitialUsedBytes || state.Reserved > limit ||
		state.Observed.Before(state.Policy.Start) || state.Reading.Boot == "" || len(state.Reading.Interfaces) != len(state.Policy.Interfaces) {
		return checkedPeriod{}, errors.New("hosting state is invalid")
	}
	for index, name := range state.Policy.Interfaces {
		if state.Reading.Interfaces[index].Name != name || state.Reading.Interfaces[index].Index == 0 {
			return checkedPeriod{}, errors.New("hosting state interface differs")
		}
	}
	policyBytes, err := json.Marshal(state.Policy)
	if err != nil {
		return checkedPeriod{}, err
	}
	policyDigest := sha256.Sum256(policyBytes)
	if string(pin) != hex.EncodeToString(policyDigest[:]) {
		return checkedPeriod{}, errors.New("hosting policy binding differs")
	}
	return checkedPeriod{hostingState: state, limit: limit}, nil
}

func decodeHostingCanonical(raw []byte, output any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return errors.New("hosting state encoding is invalid")
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return errors.New("hosting state has trailing data")
	}
	canonical, err := json.Marshal(output)
	if err != nil || !bytes.Equal(raw, canonical) {
		return errors.New("hosting state is not canonical")
	}
	return nil
}

func (j periodJournal) writeState(state hostingState) error {
	return j.writeRecord(state)
}

// Both formats use the same bounded write, sync and confirmation path.
// Their decoders and policy bindings remain disjoint.
func (j periodJournal) writeRecord(state any) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(body)
	envelope := struct {
		State  json.RawMessage `json:"state"`
		SHA256 string          `json:"sha256"`
	}{State: body, SHA256: hex.EncodeToString(digest[:])}
	raw, err := json.Marshal(envelope)
	if err != nil || len(raw) > maxPeriodStateBytes {
		return errors.New("hosting state exceeds its bound")
	}
	if err := j.createFile(periodPendingFile, raw); err != nil {
		return err
	}
	if err := j.root.Rename(periodPendingFile, periodStateFile); err != nil {
		return err
	}
	if err := j.syncDirectory(); err != nil {
		return err
	}
	confirmed, err := readHostingFile(j.root, periodStateFile, maxPeriodStateBytes)
	if err != nil || !bytes.Equal(raw, confirmed) {
		return errors.New("hosting commit could not be confirmed")
	}
	return nil
}

func (j periodJournal) syncDirectory() error {
	directory, err := j.root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(j.syncFile(directory), directory.Close())
}
