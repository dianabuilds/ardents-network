package quota

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"time"
)

const (
	sealMarker         = "ARDQTS02"
	sealFields         = len(sealMarker) + 8 + 32 + 8 + 4
	sealSize           = sealFields + sha256.Size + 1
	maxObservedJournal = sha256.Size + maximumDebits*(shortRecordSize+sealSize)
)

type unsealedDebit struct {
	record debitRecord
	end    uint64
	hash   [32]byte
}

func (p unsealedDebit) sealBytes(at time.Time) []byte {
	raw := append(make([]byte, 0, sealSize), sealMarker...)
	raw = binary.BigEndian.AppendUint64(raw, p.end)
	raw = append(raw, p.hash[:]...)
	raw = binary.BigEndian.AppendUint64(raw, uint64(at.Unix()))
	raw = binary.BigEndian.AppendUint32(raw, uint32(at.Nanosecond()))
	hash := sha256.New()
	_, _ = hash.Write(p.hash[:])
	_, _ = hash.Write(raw)
	raw = append(raw, hash.Sum(nil)...)
	return append(raw, 0)
}

func (p unsealedDebit) decodeSeal(raw []byte) (time.Time, bool) {
	if len(raw) != sealSize || raw[sealSize-1] != 1 {
		return time.Time{}, false
	}
	sec := binary.BigEndian.Uint64(raw[sealFields-12:])
	nsec := binary.BigEndian.Uint32(raw[sealFields-4:])
	if int64(sec) < 0 || nsec >= 1_000_000_000 {
		return time.Time{}, false
	}
	at := time.Unix(int64(sec), int64(nsec)).UTC()
	canonical := p.sealBytes(at)
	return at, bytes.Equal(canonical[:sealSize-1], raw[:sealSize-1])
}

func (s *ledgerState) validSeal(at time.Time, p *unsealedDebit) bool {
	return at.Unix() >= 0 && uint64(at.Unix()) >= p.record.now &&
		at.Before(s.binding.End) && !at.Before(s.lastSeal)
}

func (s *ledgerState) rememberSeal(at time.Time, p *unsealedDebit) {
	second := uint64(at.Unix())
	if at.Nanosecond() != 0 {
		second++
	}
	s.duty.add(second, uint64(p.record.batch.count))
	s.lastSeal = at
}

// RecoverObserved finishes an exact visible v2 debit whose seal was absent
// when reopened. Open has already validated and synchronized that debit.
func (l *Ledger) RecoverObserved(ctx context.Context, observe func() (time.Time, error)) error {
	if l == nil || l.state == nil || ctx == nil || observe == nil {
		return ErrInvalid
	}
	s := l.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.closed {
		return ErrUnavailable
	}
	if s.failure != nil {
		return errors.Join(ErrUncertain, s.failure)
	}
	if s.observing != nil {
		return ErrBusy
	}
	if s.pending == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.completeSeal(observe); err != nil {
		return err
	}
	return ctx.Err()
}

// completeSeal enters and returns with the mutex held. The pending journal
// record and observer slot retain custody while the original owner reobserves.
func (s *ledgerState) completeSeal(observe func() (time.Time, error)) (err error) {
	p := s.pending
	done := make(chan struct{})
	s.observing = done
	defer func() {
		s.observing = nil
		close(done)
		if err != nil {
			s.failure = err
			err = errors.Join(ErrUncertain, err)
		}
	}()

	s.mu.Unlock()
	at, err := observe()
	s.mu.Lock()
	if s.failure != nil {
		return s.failure
	}
	if err != nil {
		return err
	}
	if p != s.pending || p.hash != s.tail || p.end != uint64(s.files["admission.journal"].Size()) {
		return ErrUnavailable
	}
	if !s.validSeal(at, p) || uint64(at.Unix()) < s.floor {
		return ErrInvalid
	}
	if err := s.checkFiles(); err != nil {
		return err
	}
	if now := uint64(at.Unix()); now > s.floor {
		if err := s.saveFloor(now); err != nil {
			return err
		}
		s.floor = now
	}
	if err := s.appendFrame(p.sealBytes(at), "seal-"); err != nil {
		return err
	}
	s.rememberSeal(at, p)
	s.pending = nil
	return nil
}

func (s *ledgerState) validNewRecord(r debitRecord) bool {
	b := r.batch
	if _, found := s.records[b.request]; found {
		return false
	}
	if prior, found := s.permissions[b.permission]; found && prior.commitment != b.commitment {
		return false
	}
	return s.permissionCapacity(b, r.kind)
}

func (s *ledgerState) replayObserved(input io.Reader, size int64) error {
	var header [sha256.Size]byte
	if _, err := io.ReadFull(input, header[:]); err != nil || header != s.header {
		return ErrUnavailable
	}
	if size == sha256.Size {
		return nil
	}
	reader := bufio.NewReader(input)
	var frame [shortRecordSize]byte
	last := uint64(s.binding.Start.Unix())
	width := recordSize
	if s.binding.PermissionSigner != [32]byte{} {
		width = shortRecordSize
	}
	for offset := sha256.Size; offset < int(size); {
		debit := frame[:width]
		if _, err := io.ReadFull(reader, debit); err != nil {
			return ErrUnavailable
		}
		r, ok := decodeDebit(debit, s.tail)
		b := r.batch
		if !ok || r.now < last || r.now > s.floor || !b.validAt(time.Unix(int64(r.now), 0)) ||
			b.window < uint64(s.binding.Start.Unix()) || b.window >= uint64(s.binding.End.Unix()) {
			return ErrUnavailable
		}
		if width == shortRecordSize && (b.grantStart < uint64(s.binding.Start.Unix()) || b.grantEnd > uint64(s.binding.End.Unix()) || (b.window-uint64(s.binding.Start.Unix()))%1800 != 0) {
			return ErrUnavailable
		}
		if !s.validNewRecord(r) || s.duty.usedAt(r.now) > issuerDutyLimit-uint64(b.count) {
			return ErrUnavailable
		}
		offset += width
		s.accept(r)
		copy(s.tail[:], debit[width-sha256.Size-1:width-1])
		p := unsealedDebit{record: r, end: uint64(offset), hash: s.tail}
		if offset == int(size) {
			pending := p
			s.pending = &pending
			return nil
		}
		seal := frame[:sealSize]
		if _, err := io.ReadFull(reader, seal); err != nil {
			return ErrUnavailable
		}
		at, ok := p.decodeSeal(seal)
		if !ok || !s.validSeal(at, &p) || uint64(at.Unix()) > s.floor {
			return ErrUnavailable
		}
		s.rememberSeal(at, &p)
		last = uint64(at.Unix())
		copy(s.tail[:], seal[sealFields:sealSize-1])
		offset += sealSize
	}
	return nil
}
