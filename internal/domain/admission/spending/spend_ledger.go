package spending

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

const (
	closedSpendLedgerName       = "closed-token-spends"
	closedSpendLockName         = ".ardents-closed-spend-lock"
	closedSpendLedgerMagic      = "ARDSPN01"
	closedSpendLedgerHeaderSize = 8 + 32 + 32 + 32 + 8
	closedSpendRecordSize       = 32 + 8 + 1
	maximumClosedSpends         = 2 * 65536
)

// Binding is the complete public receiving duty fact set that
// owns a token spend journal. A journal cannot be rebound to a successor.
type Binding struct {
	NetworkID, ProfileDigest, ReceiverNodeID [32]byte
	ReceiverDutyGeneration                   uint64
	ShortCohorts                             bool
}

// Ledger durably burns a token before Route can enable a lane.
// It stores only the token digest and its receiver-local expiry, never a
// holder key, permission, Target, or Application data.
type Ledger struct {
	closed         bool
	closeErr       error
	failure        context.Context
	reportFailure  context.CancelCauseFunc
	mu             sync.Mutex
	path           string
	binding        Binding
	spent          map[[32]byte]time.Time
	earliestWindow time.Time // minimum retained window; zero when spent is empty
	pruningFloor   time.Time
	lease          closedSpendLease
	custody        *spendCustody
	openAppendFile func(string) (closedSpendAppendFile, error)
	freshRootPhase atomic.Uint32
}

func newSpendLedger(path string, binding Binding) *Ledger {
	failure, report := context.WithCancelCause(context.Background())
	return &Ledger{path: path, binding: binding, spent: make(map[[32]byte]time.Time), failure: failure, reportFailure: report}
}

type closedSpendAppendFile interface {
	io.Seeker
	io.Writer
	Sync() error
	WriteAt([]byte, int64) (int, error)
	Close() error
}

// Open opens one exclusive receiving-duty spend journal.
func Open(root string, binding Binding) (*Ledger, error) {
	return openLedger(root, binding, nil)
}

// OpenRetained requires an existing exclusive lease and complete spend history.
// It never initializes an empty directory, repairs a crash tail or issues a fresh
// root fact. Missing or damaged history remains unavailable for explicit restart.
func OpenRetained(root string, binding Binding) (*Ledger, error) {
	return openSpendHistory(root, binding, nil, retainedSpendHistory)
}

type spendOpening uint8

const (
	createOrReopenSpendHistory spendOpening = iota
	retainedSpendHistory
)

// The private persistence seam exercises unavailable durability on the same
// initialization/reopen path without replacing authority or journal behavior.
func openLedger(root string, binding Binding, syncRoot func(string) error) (*Ledger, error) {
	return openSpendHistory(root, binding, syncRoot, createOrReopenSpendHistory)
}

func openSpendHistory(root string, binding Binding, syncRoot func(string) error, opening spendOpening) (*Ledger, error) {
	if !pathsyntax.IsCleanAbsolute(root) || !validBinding(binding) {
		return nil, errors.New("closed spend ledger binding is invalid")
	}
	custody, err := openSpendCustody(root)
	if err != nil {
		return nil, err
	}
	file, created, err := openClosedSpendLeaseFile(custody.root, opening == retainedSpendHistory)
	if err != nil {
		return nil, errors.Join(err, custody.close())
	}
	lease, err := lockClosedSpendLease(file, created)
	if err != nil {
		return nil, errors.Join(err, custody.close())
	}
	fail := func(cause error) (*Ledger, error) { return nil, errors.Join(cause, custody.close(), lease.release()) }
	path := filepath.Join(root, closedSpendLedgerName)
	ledger := newSpendLedger(path, binding)
	ledger.custody, ledger.lease = custody, lease
	fresh := false
	custody.journal, err = openSpendRegular(custody.root, closedSpendLedgerName)
	if errors.Is(err, os.ErrNotExist) && lease.created {
		custody.journal, err = custody.root.OpenFile(closedSpendLedgerName, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fail(err)
		}
		if err := ledger.checkOriginal(); err != nil {
			return fail(err)
		}
		if _, err := custody.journal.Write(encodeClosedSpendHeader(binding)); err != nil {
			return fail(err)
		}
		fresh = true
	} else {
		if err != nil {
			return fail(err)
		}
		if err := ledger.checkOriginal(); err != nil {
			return fail(err)
		}
		original, err := custody.journal.Stat()
		if err != nil {
			return fail(err)
		}
		decoded, err := decodeLedgerWithRepair(path, binding, custody.journal, original.Size(), func(_ string, limit int64) error {
			if opening == retainedSpendHistory {
				return errors.New("retained closed spend history is incomplete")
			}
			if err := ledger.checkOriginal(); err != nil {
				return err
			}
			current, err := custody.journal.Stat()
			if err != nil {
				return err
			}
			if current.Size() != original.Size() || !current.ModTime().Equal(original.ModTime()) {
				return errOriginalSpendFile
			}
			return custody.journal.Truncate(limit)
		})
		if err != nil {
			return fail(err)
		}
		ledger.spent, ledger.earliestWindow, ledger.pruningFloor = decoded.spent, decoded.earliestWindow, decoded.pruningFloor
	}
	// Establish durability before publishing a fresh or reopened owner.
	if err := custody.journal.Sync(); err != nil {
		return fail(err)
	}
	if syncRoot != nil {
		err = syncRoot(path)
	} else {
		err = custody.directory.Sync()
	}
	if err != nil {
		return fail(err)
	}
	if err := ledger.checkOriginal(); err != nil {
		return fail(err)
	}
	if fresh {
		ledger.freshRootPhase.Store(freshRootAvailable)
	}
	return ledger, nil
}

// Failure signals the first retained failure of this open Spend journal.
// Its cause remains available through physical Close.
func (ledger *Ledger) Failure() context.Context {
	if ledger == nil || ledger.failure == nil {
		return context.Background()
	}
	return ledger.failure
}

// Close releases the process-held journal lease. It does not erase spent
// records, which remain authoritative for the accepted duty/window.
func (ledger *Ledger) Close() error {
	if ledger == nil {
		return nil
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if ledger.closed {
		return ledger.closeErr
	}
	ledger.closed = true
	ledger.spent = nil
	err := errors.Join(ledger.custody.close(), ledger.lease.release())
	ledger.lease = closedSpendLease{}
	ledger.closeErr = errors.Join(context.Cause(ledger.Failure()), err)
	return ledger.closeErr
}

// Spend durably records a token digest before granting the caller work. A
// duplicate or an ambiguous write is unavailable. Pruning atomically retains
// its time floor, so a backward clock cannot revive deleted spends after reopen.
func (ledger *Ledger) Spend(token []byte, window, now time.Time) error {
	ledger.InvalidateFreshRoot()
	if ledger == nil || ledger.reportFailure == nil || len(token) != 354 || !ledger.ValidWindow(window) || now.IsZero() {
		return errors.New("closed token spend is invalid")
	}
	now = now.UTC()
	if now.Before(window) || !now.Before(window.Add(ledger.redemptionLifetime())) {
		return errors.New("closed token redemption window is unavailable")
	}
	digest := sha256.Sum256(token)
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if ledger.closed {
		return errors.New("closed spend owner released")
	}
	if err := ledger.checkOriginal(); err != nil {
		return err
	}
	if err := ledger.prune(now); err != nil {
		ledger.reportFailure(err)
		return err
	}
	if _, found := ledger.spent[digest]; found {
		return errors.New("closed token is already spent")
	}
	if len(ledger.spent) >= maximumClosedSpends {
		return errors.New("closed token spend journal is exhausted")
	}
	if err := errors.Join(ledger.appendRecord(digest, window), ledger.originalError()); err != nil {
		ledger.reportFailure(err)
		return err
	}
	ledger.spent[digest] = window
	if ledger.earliestWindow.IsZero() || window.Before(ledger.earliestWindow) {
		ledger.earliestWindow = window
	}
	return nil
}

func (ledger *Ledger) prune(now time.Time) error {
	if now.Before(ledger.pruningFloor) {
		return errors.New("closed spend clock below retained pruning floor")
	}
	// Nothing expires before the earliest retained window lapses; skip the
	// full-map scan (audit AD-4). This is exactly the prior len-equality
	// early-return, reached without copying the map on every Spend.
	if len(ledger.spent) == 0 || now.Before(ledger.earliestWindow.Add(ledger.redemptionLifetime()+time.Minute)) {
		return nil
	}
	// Count survivors before sizing the replacement. After idle time even a
	// full journal can shrink to zero, and the old index must survive failed I/O.
	cutoff := now.Add(-(ledger.redemptionLifetime() + time.Minute))
	count := 0
	for _, window := range ledger.spent {
		if window.After(cutoff) {
			count++
		}
	}
	if count == len(ledger.spent) {
		return nil
	}
	retained := make(map[[32]byte]time.Time, count)
	var earliest time.Time
	for digest, window := range ledger.spent {
		if window.After(cutoff) {
			retained[digest] = window
			if earliest.IsZero() || window.Before(earliest) {
				earliest = window
			}
		}
	}
	if err := ledger.pruneJournal(retained, now.UTC().Truncate(time.Second)); err != nil {
		return err
	}
	ledger.spent = retained
	ledger.earliestWindow = earliest
	ledger.pruningFloor = now.UTC().Truncate(time.Second)
	return nil
}

func (ledger *Ledger) appendRecord(digest [32]byte, window time.Time) error {
	openFile := ledger.openAppendFile
	if openFile == nil {
		openFile = func(string) (closedSpendAppendFile, error) {
			file, err := openSpendRegular(ledger.custody.root, closedSpendLedgerName)
			if err != nil {
				return nil, err
			}
			current, err := file.Stat()
			pinned, pinErr := ledger.custody.journal.Stat()
			if err != nil || pinErr != nil || !os.SameFile(pinned, current) {
				return nil, errors.Join(errors.New("closed spend append opened a different journal"), err, pinErr, file.Close())
			}
			return file, nil
		}
	}
	return appendClosedSpendRecord(openFile, ledger.path, digest, window)
}

func validBinding(binding Binding) bool {
	return binding.NetworkID != [32]byte{} && binding.ProfileDigest != [32]byte{} && binding.ReceiverNodeID != [32]byte{} && binding.ReceiverDutyGeneration != 0
}

// ValidWindow checks the window grammar selected when this journal was opened.
func (ledger *Ledger) ValidWindow(window time.Time) bool {
	if ledger == nil || window.IsZero() || window != window.UTC() || window.Unix() < 0 || window.Nanosecond() != 0 {
		return false
	}
	return ledger.binding.ShortCohorts || window == window.Truncate(time.Hour)
}
func (ledger *Ledger) redemptionLifetime() time.Duration {
	if ledger.binding.ShortCohorts {
		return 32 * time.Minute
	}
	return time.Hour
}

func encodeClosedSpendHeader(binding Binding) []byte {
	raw := make([]byte, 0, closedSpendLedgerHeaderSize)
	magic := closedSpendLedgerMagic
	if binding.ShortCohorts {
		magic = "ARDSPN02"
	}
	raw = append(raw, magic...)
	for _, value := range [][32]byte{binding.NetworkID, binding.ProfileDigest, binding.ReceiverNodeID} {
		raw = append(raw, value[:]...)
	}
	return binary.BigEndian.AppendUint64(raw, binding.ReceiverDutyGeneration)
}

// decodeLedgerWithRepair accepts only one final crash tail. A
// complete record after an incomplete one is ambiguous and must remain intact
// for operator investigation rather than silently discarding a spent token.
func decodeLedgerWithRepair(path string, binding Binding, input io.Reader, size int64, repair func(string, int64) error) (*Ledger, error) {
	if size > closedSpendLedgerHeaderSize+(maximumClosedSpends+1)*closedSpendRecordSize {
		return nil, errors.New("closed spend ledger exceeds bound")
	}
	reader := bufio.NewReader(input)
	var header [closedSpendLedgerHeaderSize]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}
	if size < closedSpendLedgerHeaderSize || !bytes.Equal(header[:], encodeClosedSpendHeader(binding)) {
		return nil, errors.New("closed spend ledger cannot be rebound")
	}
	ledger := newSpendLedger(path, binding)
	offset := closedSpendLedgerHeaderSize
	complete := int(size) - (int(size)-offset)%closedSpendRecordSize
	ledger.spent = make(map[[32]byte]time.Time, (complete-offset)/closedSpendRecordSize)
	record := make([]byte, closedSpendRecordSize)
	repairAt := -1
	for offset < complete {
		if _, err := io.ReadFull(reader, record); err != nil {
			return nil, err
		}
		if record[40] == 2 {
			seconds := binary.BigEndian.Uint64(record[32:40])
			if offset != closedSpendLedgerHeaderSize || !bytes.Equal(record[:32], make([]byte, 32)) || seconds == 0 || seconds > 1<<63-1 {
				return nil, errors.New("closed spend pruning floor invalid")
			}
			ledger.pruningFloor = time.Unix(int64(seconds), 0).UTC()
			offset += closedSpendRecordSize
			continue
		}
		digest, window, committed := decodeClosedSpendRecord(record)
		if !committed {
			// A zero marker is written before the commit byte. It is recoverable
			// only when this is the exact final record, with no later bytes.
			if record[closedSpendRecordSize-1] != 0 || offset+closedSpendRecordSize != int(size) {
				return nil, errors.New("closed spend ledger recovery is ambiguous")
			}
			repairAt = offset
			break
		}
		if !ledger.ValidWindow(window) || digest == [32]byte{} || ledger.spent[digest] != (time.Time{}) || len(ledger.spent) >= maximumClosedSpends {
			return nil, errors.New("closed spend ledger record is invalid")
		}
		ledger.spent[digest] = window
		if ledger.earliestWindow.IsZero() || window.Before(ledger.earliestWindow) {
			ledger.earliestWindow = window
		}
		offset += closedSpendRecordSize
	}
	// A short read or extra byte must never authorize truncation.
	if complete != int(size) {
		if _, err := io.ReadFull(reader, record[:int(size)-complete]); err != nil {
			return nil, err
		}
		repairAt = complete
	}
	if _, err := reader.Peek(1); err != io.EOF {
		return nil, errors.Join(errOriginalSpendFile, err)
	}
	if repairAt >= 0 {
		if err := repair(path, int64(repairAt)); err != nil {
			return nil, err
		}
	}
	return ledger, nil
}

func decodeClosedSpendRecord(raw []byte) ([32]byte, time.Time, bool) {
	var digest [32]byte
	if len(raw) != closedSpendRecordSize {
		return digest, time.Time{}, false
	}
	copy(digest[:], raw[:32])
	return digest, time.Unix(int64(binary.BigEndian.Uint64(raw[32:40])), 0).UTC(), raw[40] == 1
}

func appendClosedSpendRecord(openFile func(string) (closedSpendAppendFile, error), path string, digest [32]byte, window time.Time) error {
	raw := make([]byte, closedSpendRecordSize)
	copy(raw[:32], digest[:])
	binary.BigEndian.PutUint64(raw[32:40], uint64(window.Unix()))
	file, err := openFile(path)
	if err != nil {
		return err
	}
	start, err := file.Seek(0, io.SeekEnd)
	if err == nil {
		_, err = file.Write(raw)
	}
	if err == nil {
		err = file.Sync()
	}
	if err == nil {
		_, err = file.WriteAt([]byte{1}, start+closedSpendRecordSize-1)
	}
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

func (ledger *Ledger) pruneJournal(spends map[[32]byte]time.Time, floor time.Time) error {
	if len(spends) > maximumClosedSpends {
		return errors.New("closed spend ledger exceeds bound")
	}
	digests := make([][32]byte, 0, len(spends))
	for digest := range spends {
		digests = append(digests, digest)
	}
	sort.Slice(digests, func(left, right int) bool { return bytes.Compare(digests[left][:], digests[right][:]) < 0 })
	if floor.Unix() <= 0 {
		return errors.New("closed spend pruning floor invalid")
	}
	raw := slices.Grow(encodeClosedSpendHeader(ledger.binding), (len(spends)+1)*closedSpendRecordSize)
	// The leading marker-2 record is committed only by atomic replacement.
	// Older readers refuse it; marker-1 spend records keep their exact grammar.
	record := make([]byte, closedSpendRecordSize)
	binary.BigEndian.PutUint64(record[32:40], uint64(floor.Unix()))
	record[40] = 2
	raw = append(raw, record...)
	for _, digest := range digests {
		window := spends[digest]
		if !ledger.ValidWindow(window) {
			return errors.New("closed spend ledger record is invalid")
		}
		record := make([]byte, closedSpendRecordSize)
		copy(record[:32], digest[:])
		binary.BigEndian.PutUint64(record[32:40], uint64(window.Unix()))
		record[40] = 1
		raw = append(raw, record...)
	}
	return ledger.replaceJournal(raw)
}
