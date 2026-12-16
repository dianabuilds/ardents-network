package quota

import "github.com/dianabuilds/ardents-network/internal/domain/admission"

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"os"
	"sync"
	"time"
)

// Kind separates bootstrap accounting from admitted accounting. Neither
// category is proof that a transport or authenticated lane exists.
type Kind uint8

const (
	Bootstrap Kind = 1
	Admitted  Kind = 2
)

const (
	Initialized    admission.Outcome = "initialized-offline"
	Debited        admission.Outcome = "debited-offline"
	AlreadyDebited admission.Outcome = "already-debited"
	Exhausted      admission.Outcome = "quota-exhausted"
	Conflict       admission.Outcome = "request-conflict"
	Unavailable    admission.Outcome = "storage-unavailable"
	Uncertain      admission.Outcome = "storage-uncertain"
	Busy           admission.Outcome = "busy"
	Unsupported    admission.Outcome = "unsupported-platform"
)

var (
	ErrInvalid     = errors.New("admission input invalid")
	ErrUnavailable = errors.New("admission storage unavailable")
	ErrUncertain   = errors.New("admission storage uncertain")
	ErrBusy        = errors.New("admission root busy")
	ErrUnsupported = errors.New("admission unsupported platform")
)

const (
	issuerDutyLimit         = 65536
	issuerDutyWindowSeconds = 3600
	maximumDebits           = 6 * issuerDutyLimit
)

type quotaKey struct {
	permission [32]byte
	window     uint64
	class      uint8
}
type permissionQuota struct {
	commitment [32]byte
	maxima     [3]uint32
	bootstrap  uint8
}
type debitRecord struct {
	batch verifiedBatch
	kind  Kind
	now   uint64
}
type ledgerState struct {
	mu          sync.Mutex
	root        *os.Root
	path        string
	identity    os.FileInfo
	files       map[string]os.FileInfo
	lock        *os.File
	binding     LedgerBinding
	header      [32]byte
	tail        [32]byte
	floor       uint64
	records     map[[32]byte]debitRecord
	duty        dutyWindow
	used        map[quotaKey]uint64
	permissions map[[32]byte]permissionQuota
	failure     error
	pending     *unsealedDebit
	observing   chan struct{}
	lastSeal    time.Time
	closing     bool
	closed      bool
	closeErr    error
	// Fault controls stay private and instance-local; tests still use real files.
	fault func(string) error
}

// Ledger copies share one state, lease, mutation lock and terminal identity.
type Ledger struct{ state *ledgerState }

// Supported reports availability without touching files.
func Supported() bool { return admissionPlatform() == nil }

func Initialize(path string, binding LedgerBinding) error {
	if err := admissionPlatform(); err != nil {
		return err
	}
	if !binding.valid() {
		return ErrInvalid
	}
	return initializeLedger(path, binding)
}

func Open(path string, binding LedgerBinding) (*Ledger, error) {
	if err := admissionPlatform(); err != nil {
		return nil, err
	}
	if !binding.valid() {
		return nil, ErrInvalid
	}
	return openLedger(path, cloneBinding(binding), nil)
}

func (l *Ledger) debit(ctx context.Context, raw []byte, f admission.Facts, kind Kind, observe func() (time.Time, error), mint func()) admission.Outcome {
	if l == nil || l.state == nil || ctx == nil || kind != Bootstrap && kind != Admitted {
		return admission.InvalidInput
	}
	s := l.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failure != nil {
		return Uncertain
	}
	if s.closing || s.closed {
		return Unavailable
	}
	if s.pending != nil {
		return Busy
	}
	if ctx.Err() != nil {
		return admission.Canceled
	}
	b, result := verifyBatch(ctx, raw, f, s.binding)
	if result != admission.Accepted {
		return result
	}
	if f.Now.Unix() < 0 || f.Now.Nanosecond() != 0 || uint64(f.Now.Unix()) < s.floor {
		return admission.Validity
	}
	if err := s.checkFiles(); err != nil {
		s.failure = err
		return Uncertain
	}
	if ctx.Err() != nil {
		return admission.Canceled
	}
	// After the first filesystem mutation, finish or terminalize; cancellation
	// cannot erase a potentially committed debit.
	now := uint64(f.Now.Unix())
	if now > s.floor {
		if err := s.saveFloor(now); err != nil {
			s.failure = err
			return Uncertain
		}
		s.floor = now
	}
	if prior, ok := s.records[b.request]; ok {
		if prior.batch.digest != b.digest || prior.kind != kind {
			return Conflict
		}
		if ctx.Err() != nil {
			return admission.Canceled
		}
		mint()
		return AlreadyDebited
	}
	if prior, ok := s.permissions[b.permission]; ok && prior.commitment != b.commitment {
		return Conflict
	}
	if !s.permissionCapacity(b, kind) || s.duty.usedAt(now) > issuerDutyLimit-uint64(b.count) {
		return Exhausted
	}
	record := debitRecord{b, kind, now}
	if err := s.appendRecord(record); err != nil {
		s.failure = err
		return Uncertain
	}
	s.accept(record)
	s.pending = &unsealedDebit{record: record, end: uint64(s.files["admission.journal"].Size()), hash: s.tail}
	if err := s.completeSeal(observe); err != nil {
		return Uncertain
	}
	if s.closing || ctx.Err() != nil {
		return admission.Canceled
	}
	// A committed debit consumes capacity even if the grant or key expired during I/O.
	if !b.validAt(s.lastSeal) {
		return admission.Validity
	}
	mint()
	return Debited
}

func (s *ledgerState) permissionCapacity(b verifiedBatch, kind Kind) bool {
	q := s.permissions[b.permission]
	count, maximum := uint64(b.count), uint64(b.maxima[b.class-1])
	limit := uint8(2)
	if b.grantEnd != 0 {
		limit = b.bootstrapLimit
		if kind == Bootstrap && b.class == 3 {
			return false
		}
	}
	return len(s.records) < maximumDebits && count <= maximum &&
		s.used[b.quotaKey()] <= maximum-count &&
		(kind != Bootstrap || q.bootstrap < limit)
}
func (s *ledgerState) accept(r debitRecord) {
	b := r.batch
	s.records[b.request] = r
	s.used[b.quotaKey()] += uint64(b.count)
	q := s.permissions[b.permission]
	q.commitment = b.commitment
	q.maxima = b.maxima
	if r.kind == Bootstrap {
		q.bootstrap++
	}
	s.permissions[b.permission] = q
}

// Close preserves debits and reports the same cleanup result on repeated calls.
func (l *Ledger) Close() error {
	if l == nil || l.state == nil {
		return nil
	}
	s := l.state
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closing = true
	if done := s.observing; done != nil {
		s.mu.Unlock()
		<-done
		s.mu.Lock()
	}
	if s.closed {
		return s.closeErr
	}
	s.closed = true
	s.closeErr = errors.Join(s.inject("close"), releaseAdmissionLock(s.lock), s.root.Close())
	s.records = nil
	s.used = nil
	s.permissions = nil
	s.duty = dutyWindow{}
	return s.closeErr
}

// Check retains original storage failure before a dependent effect. It grants
// no confirmation, changes no quota and cannot repair or revive this ledger.
func (l *Ledger) Check() error {
	if l == nil || l.state == nil {
		return ErrUnavailable
	}
	s := l.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrUnavailable
	}
	if s.failure == nil {
		s.failure = s.checkFiles()
	}
	if s.failure != nil {
		return errors.Join(ErrUncertain, s.failure)
	}
	return nil
}
func (s *ledgerState) inject(phase string) error {
	if s.fault != nil {
		return s.fault(phase)
	}
	return nil
}

// Hash-chained fixed records retain the complete permission commitment to
// prevent changed maxima/holder under one permission ID from enlarging quota.
const recordSize = 32*4 + 8 + 1 + 1 + 2 + 12 + 8 + 32 + 1

const shortRecordSize = recordSize + 2*8 + 1

func recordBytes(r debitRecord, tail [32]byte) []byte {
	b := r.batch
	raw := make([]byte, 0, recordSize)
	for _, id := range [][32]byte{b.request, b.digest, b.permission, b.commitment} {
		raw = append(raw, id[:]...)
	}
	raw = binary.BigEndian.AppendUint64(raw, b.window)
	raw = append(raw, b.class, byte(r.kind))
	raw = binary.BigEndian.AppendUint16(raw, b.count)
	for _, max := range b.maxima {
		raw = binary.BigEndian.AppendUint32(raw, max)
	}
	raw = binary.BigEndian.AppendUint64(raw, r.now)
	if b.grantEnd != 0 {
		raw = binary.BigEndian.AppendUint64(raw, b.grantStart)
		raw = binary.BigEndian.AppendUint64(raw, b.grantEnd)
		raw = append(raw, b.bootstrapLimit)
	}
	digest := debitDigest(tail, raw)
	raw = append(raw, digest[:]...)
	return append(raw, 0)
}

func debitDigest(tail [32]byte, fields []byte) (digest [32]byte) {
	hash := sha256.New()
	_, _ = hash.Write(tail[:])
	_, _ = hash.Write(fields)
	_ = hash.Sum(digest[:0])
	return digest
}
