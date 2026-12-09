package store

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/dianabuilds/ardents-network/internal/domain/reachability"
)

const (
	storeMarkerName         = ".ardents-reachability-store-v3"
	storeMarker             = "ardents-reachability-store-v3\n"
	storeLockName           = ".ardents-reachability-store-lock"
	storeRecords            = "records"
	storedRecordVersion     = 3
	storedRecordHeaderSize  = 2
	publicationConflictFlag = 1 << 0
	revisionConflictFlag    = 1 << 1
	// The single serialized writer owns this exact reserved staging name. Its
	// contents are never a committed proof, including a complete synced write.
	storeStage = ".record-stage"
)

// storeStagePolicy selects how a restore treats the reserved uncertain staging
// name after every committed floor has validated. Only the fresh opener and the
// bounded repair (RepairStage, called after independent dead-unit
// proofs while holding the exclusive lease) may remove it; a retained opening
// or stopped inspection refuses it.
type storeStagePolicy uint8

const (
	storeStageRemove storeStagePolicy = iota
	storeStageRefuse
)

var syncRecordsDirectory = (*os.File).Sync

func (store *Store) restore(retained bool) error {
	policy := storeStageRemove
	if retained {
		policy = storeStageRefuse
	}
	return restoreStoreFloors(store.custody, store.network, store.floors, policy)
}

// Read the same closed grammar for a live owner or the bounded repair. Only
// the fresh opener and repair may remove staging; a retained opening refuses it.
func restoreStoreFloors(custody *storeCustody, network [32]byte, floors map[[32]byte]reachability.RetainedFloor, policy storeStagePolicy) error {
	root := custody.records
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, readErr := directory.ReadDir(reachability.MaximumTargets + 2)
	if errors.Is(readErr, io.EOF) {
		readErr = nil
	}
	err = errors.Join(readErr, directory.Close())
	if err != nil {
		return err
	}
	if len(entries) > reachability.MaximumTargets+1 {
		return errors.New("reachability directory population exceeds bound")
	}
	stage := false
	for _, entry := range entries {
		if entry.Name() == storeStage {
			info, err := root.Lstat(storeStage)
			if stage || err != nil || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > reachability.MaximumDescriptorSize+2 {
				return errors.New("reachability staging invalid")
			}
			stage = true
			continue
		}
		if len(floors) >= reachability.MaximumTargets || len(entry.Name()) != 64 {
			return errors.New("reachability record population or name invalid")
		}
		raw, err := readOriginalStoreFile(root, entry.Name(), reachability.MaximumDescriptorSize+2)
		if err != nil {
			return err
		}
		floor, err := decodeStoredFloor(raw, network)
		if err != nil {
			return err
		}
		target := floor.Proof.Target
		if entry.Name() != storeTargetName(target) {
			return errors.New("reachability retained Target name differs")
		}
		if _, exists := floors[target]; exists {
			return errors.New("reachability duplicate Target")
		}
		floors[target] = floor
		if err := custody.remember(entry.Name(), raw); err != nil {
			return err
		}
	}
	// Validate every committed floor before touching the interrupted transaction.
	// Never rename/promote unacknowledged staging, reset the root or delete foreign
	// entries.
	if stage {
		if policy == storeStageRefuse {
			return errors.New("reachability retained history has uncertain stage")
		}
		if err := root.Remove(storeStage); err != nil {
			return err
		}
	}
	// An absent stage can follow a rename or unlink whose directory sync
	// failed in a previous owner. Confirm the visible names under this lease
	// before a live Store can acknowledge a floor or repair can return success.
	return syncRecordsDirectory(custody.syncDirectory)
}

func (store *Store) write(floor reachability.RetainedFloor) (result error) {
	store.custody.mu.Lock()
	defer store.custody.mu.Unlock()
	if err := store.inspectCustody(); err != nil {
		return store.fail(err)
	}
	if err := store.localCheck(); err != nil {
		return err
	}
	// Latch actual native failures before releasing the physical mutation gate.
	// An earlier caller-denial notice never masks a failed write/sync/readback.
	defer func() {
		if result != nil {
			result = store.fail(result)
		}
	}()
	flags := byte(0)
	if floor.PublicationConflict {
		flags |= publicationConflictFlag
	}
	if floor.RevisionConflict {
		flags |= revisionConflictFlag
	}
	raw := floor.Proof.AppendTo([]byte{storedRecordVersion, flags})
	file, err := store.custody.records.OpenFile(storeStage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = file.Chmod(0600); err == nil {
		var n int
		n, err = file.Write(raw)
		if err == nil && n != len(raw) {
			err = io.ErrShortWrite
		}
	}
	if err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return err
	}
	name := storeTargetName(floor.Proof.Target)
	if err = store.custody.records.Rename(storeStage, name); err != nil {
		return err
	}
	if err := syncRecordsDirectory(store.custody.syncDirectory); err != nil {
		return err
	}
	if err := store.custody.remember(name, raw); err != nil {
		return err
	}
	// A fresh Lookup cannot pass the native custody gate after this physical
	// commit but before observing its retained floor. Close/denial may already
	// have happened; the durable floor is still retained and no ACK is granted.
	store.mu.Lock()
	store.floors[floor.Proof.Target] = floor
	store.mu.Unlock()
	return nil
}

func decodeStoredFloor(raw []byte, network [32]byte) (reachability.RetainedFloor, error) {
	if len(raw) < storedRecordHeaderSize || raw[0] != storedRecordVersion || raw[1]&^(publicationConflictFlag|revisionConflictFlag) != 0 {
		return reachability.RetainedFloor{}, errors.New("reachability stored envelope invalid")
	}
	proof, err := reachability.VerifyRetainedDescriptor(raw[storedRecordHeaderSize:], network)
	if err != nil {
		return reachability.RetainedFloor{}, err
	}
	return reachability.RetainedFloor{Proof: proof, PublicationConflict: raw[1]&publicationConflictFlag != 0, RevisionConflict: raw[1]&revisionConflictFlag != 0}, nil
}

func storeTargetName(target [32]byte) string { return fmt.Sprintf("%x", target) }

func readStoreFile(path string, maximum int) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() <= 0 || info.Size() > int64(maximum) {
		return nil, errors.New("reachability file type or size invalid")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(file, int64(maximum)+1))
	err = errors.Join(readErr, file.Close())
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > maximum {
		return nil, errors.New("reachability file length invalid")
	}
	return raw, nil
}

func boundedStoreEntries(path string, maximum int) ([]os.DirEntry, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	entries, readErr := file.ReadDir(maximum + 1)
	if errors.Is(readErr, io.EOF) {
		readErr = nil
	}
	if err = errors.Join(readErr, file.Close()); err != nil {
		return nil, err
	}
	if len(entries) > maximum {
		return nil, errors.New("reachability directory population exceeds bound")
	}
	return entries, nil
}

func prepareStoreRoot(root string, flush func(string) error) error {
	if err := createStoreDirectory(root, flush); err != nil {
		return err
	}
	entries, err := boundedStoreEntries(root, 3)
	if err != nil {
		return err
	}
	marked := false
	for _, entry := range entries {
		switch entry.Name() {
		case storeMarkerName:
			marked = true
		case storeLockName, storeRecords:
		default:
			return errors.New("reachability root contains foreign entry")
		}
	}
	lock := filepath.Join(root, storeLockName)
	if marked {
		info, err := os.Lstat(lock)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("reachability initialized lock missing or invalid")
		}
	} else {
		if info, err := os.Lstat(filepath.Join(root, storeRecords)); err == nil {
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return errors.New("reachability records directory invalid")
			}
			entries, err := boundedStoreEntries(filepath.Join(root, storeRecords), 0)
			if err != nil || len(entries) != 0 {
				return errors.New("reachability unmarked root retains records")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := ensureStoreFile(lock, nil); err != nil {
			return err
		}
	}
	return flush(root)
}

func createStoreDirectory(path string, flush func(string) error) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		parent := filepath.Dir(path)
		if parent == path {
			return errors.New("reachability root has no parent")
		}
		if err := createStoreDirectory(parent, flush); err != nil {
			return err
		}
		if err := os.Mkdir(path, 0700); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("reachability directory invalid")
	}
	return flush(filepath.Dir(path))
}

func initializeStoreRoot(root *os.Root) error {
	if _, err := root.Lstat(storeMarkerName); err == nil {
		raw, err := readOriginalStoreFile(root, storeMarkerName, len(storeMarker))
		if err != nil || !bytes.Equal(raw, []byte(storeMarker)) {
			if interruptedStoreMarker(root) {
				return errors.New("reachability marker is incomplete from an interrupted first initialization")
			}
			return errors.Join(errors.New("reachability root format unsupported"), err)
		}
		info, err := root.Lstat(storeRecords)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("reachability initialized records missing or invalid")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info, err := root.Lstat(storeRecords); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("reachability records directory invalid")
		}
		directory, err := root.Open(storeRecords)
		if err != nil {
			return err
		}
		entries, readErr := directory.ReadDir(1)
		if errors.Is(readErr, io.EOF) {
			readErr = nil
		}
		if err := errors.Join(readErr, directory.Close()); err != nil || len(entries) != 0 {
			return errors.Join(errors.New("reachability unmarked root retains records"), err)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := root.Mkdir(storeRecords, 0700); err != nil {
			return err
		}
	} else {
		return err
	}
	records, err := root.OpenRoot(storeRecords)
	if err != nil {
		return err
	}
	err = errors.Join(syncRetainedStoreDirectory(records), records.Close())
	if err != nil {
		return err
	}
	if err := syncRetainedStoreDirectory(root); err != nil {
		return err
	}
	file, err := root.OpenFile(storeMarkerName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, writeErr := file.Write([]byte(storeMarker))
	if writeErr == nil && n != len(storeMarker) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return syncRetainedStoreDirectory(root)
}

// interruptedStoreMarker reports a marker that holds only the beginning of
// the expected bytes, which a first initialization leaves when it is interrupted
// between creating the marker and finishing its write. No opening completes it:
// a root with records keeps its refusal, and a root without records never held
// history, so the first initialization starts over on a new vacant root.
func interruptedStoreMarker(root *os.Root) bool {
	info, err := root.Lstat(storeMarkerName)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() >= int64(len(storeMarker)) {
		return false
	}
	file, err := root.Open(storeMarkerName)
	if err != nil {
		return false
	}
	raw, readErr := io.ReadAll(io.LimitReader(file, int64(len(storeMarker))+1))
	return errors.Join(readErr, file.Close()) == nil && bytes.HasPrefix([]byte(storeMarker), raw)
}

func syncRetainedStoreDirectory(root *os.Root) error {
	file, err := retainStoreSyncDirectory(root)
	if err != nil {
		return err
	}
	expected, expectedErr := root.Stat(".")
	actual, actualErr := file.Stat()
	if expectedErr != nil || actualErr != nil || !os.SameFile(expected, actual) {
		return errors.Join(errors.New("reachability original directory sync differs"), expectedErr, actualErr, file.Close())
	}
	return errors.Join(file.Sync(), file.Close())
}

func readOriginalStoreFile(root *os.Root, name string, maximum int) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > int64(maximum) {
		return nil, errors.New("reachability original file type or length invalid")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	opened, statErr := file.Stat()
	if statErr != nil || !os.SameFile(info, opened) {
		return nil, errors.Join(errors.New("reachability original file changed during open"), statErr, file.Close())
	}
	raw, readErr := io.ReadAll(io.LimitReader(file, int64(maximum)+1))
	err = errors.Join(readErr, file.Close())
	if err != nil || len(raw) > maximum {
		return nil, errors.Join(errors.New("reachability original file read unavailable"), err)
	}
	return raw, nil
}

func ensureStoreFile(path string, expected []byte) error {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if len(expected) != 0 {
			var n int
			n, err = file.Write(expected)
			if err == nil && n != len(expected) {
				err = io.ErrShortWrite
			}
		}
		if err == nil {
			err = file.Sync()
		}
		return errors.Join(err, file.Close())
	} else if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("reachability root file invalid")
	}
	if len(expected) == 0 {
		return nil
	}
	raw, err := readStoreFile(path, len(expected))
	if err != nil {
		return err
	}
	if !bytes.Equal(raw, expected) {
		return errors.New("reachability root format unsupported")
	}
	return nil
}

// Validate only existing original-relative entries under the already retained
// root and exclusive existing lease. Missing history never selects creation.
func checkRetainedStoreRoot(root *os.Root) (result error) {
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, readErr := directory.ReadDir(4)
	if errors.Is(readErr, io.EOF) {
		readErr = nil
	}
	if result = errors.Join(readErr, directory.Close()); result != nil {
		return result
	}
	if len(entries) != 3 {
		return errors.New("reachability retained root inventory incomplete")
	}
	for _, entry := range entries {
		info, err := root.Lstat(entry.Name())
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("reachability retained entry invalid")
		}
		switch entry.Name() {
		case storeMarkerName, storeLockName:
			if !info.Mode().IsRegular() {
				return errors.New("reachability retained file invalid")
			}
		case storeRecords:
			if !info.IsDir() {
				return errors.New("reachability retained records invalid")
			}
		default:
			return errors.New("reachability retained root contains foreign entry")
		}
	}
	raw, err := readOriginalStoreFile(root, storeMarkerName, len(storeMarker))
	if err != nil || !bytes.Equal(raw, []byte(storeMarker)) {
		if interruptedStoreMarker(root) {
			return errors.New("reachability retained marker is incomplete from an interrupted first initialization")
		}
		return errors.Join(errors.New("reachability retained marker invalid"), err)
	}
	return nil
}
