package route

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	closedSpendLedgerName       = "closed-token-spends"
	closedSpendLockName         = ".ardents-closed-spend-lock"
	closedSpendLedgerMagic      = "ARDSPN01"
	closedSpendLedgerHeaderSize = 8 + 32 + 32 + 32 + 8
	closedSpendRecordSize       = 32 + 8 + 1
	maximumClosedSpends         = 2 * 65536
)

// ClosedSpendBinding is the complete public receiving duty fact set that
// owns a token spend journal. A journal cannot be rebound to a successor.
type ClosedSpendBinding struct {
	NetworkID, ProfileDigest, ReceiverNodeID [32]byte
	ReceiverDutyGeneration                   uint64
}

// ClosedSpendLedger durably burns a token before Route can enable a lane.
// It stores only the token digest and its receiver-local expiry, never a
// holder key, permission, Target, or Application data.
type ClosedSpendLedger struct {
	closed   bool
	slots    *ClosedIntroductionSlots
	mu       sync.Mutex
	path     string
	root     *os.Root
	identity os.FileInfo
	file     *os.File
	binding  ClosedSpendBinding
	spent    map[[32]byte]time.Time
	lease    closedSpendLease
	failure  error
}

// OpenClosedSpendLedger opens one exclusive receiving-duty spend journal.
func OpenClosedSpendLedger(root string, binding ClosedSpendBinding) (*ClosedSpendLedger, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || !validClosedSpendBinding(binding) {
		return nil, errors.New("closed spend ledger binding is invalid")
	}
	ownedRoot, rootIdentity, err := openClosedSpendRoot(root)
	if err != nil {
		return nil, err
	}
	lease, err := acquireClosedSpendLease(ownedRoot)
	if err != nil {
		return nil, errors.Join(err, ownedRoot.Close())
	}
	var file *os.File
	fail := func(cause error) (*ClosedSpendLedger, error) {
		var closeErr error
		if file != nil {
			closeErr = file.Close()
		}
		return nil, errors.Join(cause, closeErr, lease.release(), ownedRoot.Close())
	}
	file, created, err := openClosedSpendFile(ownedRoot, closedSpendLedgerName, os.O_RDWR, true)
	if err != nil {
		return fail(err)
	}
	if created {
		if err := initializeClosedSpendFile(ownedRoot, closedSpendLedgerName, file, encodeClosedSpendHeader(binding)); err != nil {
			return fail(err)
		}
	}
	ledger := &ClosedSpendLedger{path: root, root: ownedRoot, identity: rootIdentity, file: file, binding: binding, spent: make(map[[32]byte]time.Time), lease: lease}
	if err := ledger.verifyOwner(-1); err != nil {
		return fail(err)
	}
	raw, err := readClosedSpendFile(ownedRoot, closedSpendLedgerName, file, closedSpendLedgerHeaderSize+maximumClosedSpends*closedSpendRecordSize)
	if err != nil {
		return fail(err)
	}
	if err := ledger.verifyOwner(int64(len(raw))); err != nil {
		return fail(err)
	}
	if err := decodeClosedSpendLedger(ledger, raw); err != nil {
		return fail(err)
	}
	return ledger, nil
}

// Close releases the process-held journal lease. It does not erase spent
// records, which remain authoritative for the accepted duty/window.
func (ledger *ClosedSpendLedger) Close() error {
	if ledger == nil {
		return nil
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	ledger.closed = true
	var slotsErr error
	if ledger.slots != nil {
		ledger.slots.closed = true
		if ledger.slots.file != nil {
			slotsErr = ledger.slots.file.Close()
			ledger.slots.file = nil
		}
	}
	var fileErr error
	if ledger.file != nil {
		fileErr = ledger.file.Close()
		ledger.file = nil
	}
	err := errors.Join(slotsErr, fileErr, ledger.lease.release())
	ledger.lease = closedSpendLease{}
	if ledger.root != nil {
		err = errors.Join(err, ledger.root.Close())
		ledger.root = nil
	}
	return err
}

// Spend durably records a token digest before granting the caller work. A
// duplicate or an ambiguous write is unavailable; expiry never revives a
// token in memory and only bounds retained journal history after reopen.
func (ledger *ClosedSpendLedger) Spend(token []byte, window, now time.Time) error {
	if ledger == nil || len(token) != 354 || !validClosedSpendWindow(window) || now.IsZero() {
		return errors.New("closed token spend is invalid")
	}
	now = now.UTC()
	if now.Before(window) || !now.Before(window.Add(time.Hour)) {
		return errors.New("closed token redemption window is unavailable")
	}
	digest := sha256.Sum256(token)
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if ledger.closed || ledger.failure != nil {
		return errors.Join(errors.New("closed spend owner released or unavailable"), ledger.failure)
	}
	if err := ledger.prune(now); err != nil {
		ledger.failure = err
		return err
	}
	if _, found := ledger.spent[digest]; found {
		return errors.New("closed token is already spent")
	}
	if len(ledger.spent) >= maximumClosedSpends {
		return errors.New("closed token spend journal is exhausted")
	}
	if err := ledger.appendRecord(digest, window); err != nil {
		ledger.failure = err
		return err
	}
	ledger.spent[digest] = window
	return nil
}

func (ledger *ClosedSpendLedger) prune(now time.Time) error {
	retained := make(map[[32]byte]time.Time, len(ledger.spent))
	for digest, window := range ledger.spent {
		if now.Before(window.Add(time.Hour + time.Minute)) {
			retained[digest] = window
		}
	}
	if len(retained) == len(ledger.spent) {
		return nil
	}
	if err := ledger.replace(retained); err != nil {
		return err
	}
	ledger.spent = retained
	return nil
}

func (ledger *ClosedSpendLedger) verifyOwner(expectedSize int64) error {
	if err := verifyClosedSpendRoot(ledger.path, ledger.identity, ledger.root); err != nil {
		return err
	}
	if _, err := verifyClosedSpendFile(ledger.root, closedSpendLockName, ledger.lease.file, 0); err != nil {
		return err
	}
	if _, err := verifyClosedSpendFile(ledger.root, closedSpendLedgerName, ledger.file, expectedSize); err != nil {
		return err
	}
	return verifyClosedSpendRoot(ledger.path, ledger.identity, ledger.root)
}

func validClosedSpendBinding(binding ClosedSpendBinding) bool {
	return binding.NetworkID != [32]byte{} && binding.ProfileDigest != [32]byte{} && binding.ReceiverNodeID != [32]byte{} && binding.ReceiverDutyGeneration != 0
}

func validClosedSpendWindow(window time.Time) bool {
	return !window.IsZero() && window == window.UTC() && window == window.Truncate(time.Hour)
}

func encodeClosedSpendHeader(binding ClosedSpendBinding) []byte {
	raw := make([]byte, 0, closedSpendLedgerHeaderSize)
	raw = append(raw, closedSpendLedgerMagic...)
	for _, value := range [][32]byte{binding.NetworkID, binding.ProfileDigest, binding.ReceiverNodeID} {
		raw = append(raw, value[:]...)
	}
	return binary.BigEndian.AppendUint64(raw, binding.ReceiverDutyGeneration)
}

func decodeClosedSpendLedger(ledger *ClosedSpendLedger, raw []byte) error {
	if len(raw) < closedSpendLedgerHeaderSize || !bytes.Equal(raw[:8], []byte(closedSpendLedgerMagic)) ||
		!bytes.Equal(raw[:closedSpendLedgerHeaderSize], encodeClosedSpendHeader(ledger.binding)) {
		return errors.New("closed spend ledger cannot be rebound")
	}
	offset := closedSpendLedgerHeaderSize
	complete := len(raw) - (len(raw)-offset)%closedSpendRecordSize
	for offset < complete {
		digest, window, committed := decodeClosedSpendRecord(raw[offset : offset+closedSpendRecordSize])
		if !committed {
			if err := ledger.verifyOwner(int64(len(raw))); err != nil {
				return err
			}
			if err := truncateClosedSpendFile(ledger.root, closedSpendLedgerName, ledger.file, int64(len(raw)), int64(offset)); err != nil {
				return err
			}
			if err := ledger.verifyOwner(int64(offset)); err != nil {
				return err
			}
			complete = offset
			raw = raw[:offset]
			break
		}
		if !validClosedSpendWindow(window) || digest == [32]byte{} || ledger.spent[digest] != (time.Time{}) || len(ledger.spent) >= maximumClosedSpends {
			return errors.New("closed spend ledger record is invalid")
		}
		ledger.spent[digest] = window
		offset += closedSpendRecordSize
	}
	if complete != len(raw) {
		if err := ledger.verifyOwner(int64(len(raw))); err != nil {
			return err
		}
		if err := truncateClosedSpendFile(ledger.root, closedSpendLedgerName, ledger.file, int64(len(raw)), int64(complete)); err != nil {
			return err
		}
		if err := ledger.verifyOwner(int64(complete)); err != nil {
			return err
		}
	}
	return nil
}

func decodeClosedSpendRecord(raw []byte) ([32]byte, time.Time, bool) {
	var digest [32]byte
	if len(raw) != closedSpendRecordSize {
		return digest, time.Time{}, false
	}
	copy(digest[:], raw[:32])
	return digest, time.Unix(int64(binary.BigEndian.Uint64(raw[32:40])), 0).UTC(), raw[40] == 1
}

func (ledger *ClosedSpendLedger) appendRecord(digest [32]byte, window time.Time) error {
	raw := make([]byte, closedSpendRecordSize)
	copy(raw[:32], digest[:])
	binary.BigEndian.PutUint64(raw[32:40], uint64(window.Unix()))
	expected := int64(closedSpendLedgerHeaderSize + len(ledger.spent)*closedSpendRecordSize)
	if err := ledger.verifyOwner(expected); err != nil {
		return err
	}
	start, err := ledger.file.Seek(0, io.SeekEnd)
	if err == nil && start != expected {
		err = errors.New("closed spend ledger size changed")
	}
	if err == nil {
		var written int
		written, err = ledger.file.Write(raw)
		if err == nil && written != len(raw) {
			err = io.ErrShortWrite
		}
	}
	if err == nil {
		err = ledger.file.Sync()
	}
	if err == nil {
		var written int
		written, err = ledger.file.WriteAt([]byte{1}, start+closedSpendRecordSize-1)
		if err == nil && written != 1 {
			err = io.ErrShortWrite
		}
	}
	if err == nil {
		err = ledger.file.Sync()
	}
	if err != nil {
		return err
	}
	return ledger.verifyOwner(expected + closedSpendRecordSize)
}

func (ledger *ClosedSpendLedger) replace(spends map[[32]byte]time.Time) error {
	if len(spends) > maximumClosedSpends {
		return errors.New("closed spend ledger exceeds bound")
	}
	digests := make([][32]byte, 0, len(spends))
	for digest := range spends {
		digests = append(digests, digest)
	}
	sort.Slice(digests, func(left, right int) bool { return bytes.Compare(digests[left][:], digests[right][:]) < 0 })
	raw := encodeClosedSpendHeader(ledger.binding)
	for _, digest := range digests {
		window := spends[digest]
		if !validClosedSpendWindow(window) {
			return errors.New("closed spend ledger record is invalid")
		}
		record := make([]byte, closedSpendRecordSize)
		copy(record[:32], digest[:])
		binary.BigEndian.PutUint64(record[32:40], uint64(window.Unix()))
		record[40] = 1
		raw = append(raw, record...)
	}
	expected := int64(closedSpendLedgerHeaderSize + len(ledger.spent)*closedSpendRecordSize)
	if err := ledger.verifyOwner(expected); err != nil {
		return err
	}
	next, err := replaceClosedSpendFile(ledger.root, closedSpendLedgerName, ledger.file, expected, raw)
	if err != nil {
		return err
	}
	ledger.file = next
	return ledger.verifyOwner(int64(len(raw)))
}
