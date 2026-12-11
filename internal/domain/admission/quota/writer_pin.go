package quota

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
)

const (
	observedLedgerMarker = "ardents-admission-ledger-v2\n"
	pendingFile          = "admission.pending"
	pinLimit             = 16 << 10
	pinFields            = 4 + 8 + 8 + 32 // record count, prefix end, floor, and tail
)

type writerPin struct {
	records uint32
	end     uint64
	floor   uint64
	tail    [32]byte
	chain   [32]byte
}

func (p writerPin) encode(binding []byte) []byte {
	raw := append([]byte(observedLedgerMarker), binding...)
	raw = binary.BigEndian.AppendUint32(raw, p.records)
	raw = binary.BigEndian.AppendUint64(raw, p.end)
	raw = binary.BigEndian.AppendUint64(raw, p.floor)
	raw = append(raw, p.tail[:]...)
	hash := sha256.Sum256(raw)
	return append(raw, hash[:]...)
}

func decodeWriterPin(raw, binding []byte) (*writerPin, error) {
	prefix := append([]byte(observedLedgerMarker), binding...)
	if len(raw) != len(prefix)+pinFields+sha256.Size || !bytes.HasPrefix(raw, prefix) {
		return nil, ErrUnavailable
	}
	fields := raw[len(prefix):]
	p := &writerPin{
		records: binary.BigEndian.Uint32(fields[:4]),
		end:     binary.BigEndian.Uint64(fields[4:12]),
		floor:   binary.BigEndian.Uint64(fields[12:20]),
	}
	copy(p.tail[:], fields[20:pinFields])
	p.chain = sha256.Sum256(raw[:len(raw)-sha256.Size])
	if p.records > maximumDebits || p.end != sha256.Size+uint64(p.records)*recordSize ||
		!bytes.Equal(fields[pinFields:], p.chain[:]) {
		return nil, ErrUnavailable
	}
	return p, nil
}

// PromoteWriterV2 fences v1 writers under the retained exclusive lease. The
// bounded transition preserves any legacy history, which keeps issuance on
// that root unavailable pending an approved legacy-retention rule.
func (l *Ledger) PromoteWriterV2() error {
	if l == nil || l.state == nil {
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
	if s.pending != nil {
		return ErrBusy
	}
	if err := s.checkFiles(); err != nil {
		s.failure = err
		return errors.Join(ErrUncertain, err)
	}
	if s.pin != nil {
		return nil
	}
	if err := s.syncRetained(); err != nil {
		s.failure = err
		return errors.Join(ErrUncertain, err)
	}
	p := writerPin{
		records: uint32(len(s.records)), end: uint64(s.files["admission.journal"].Size()),
		floor: s.floor, tail: s.tail,
	}
	canonical, err := json.Marshal(s.binding)
	if err == nil {
		raw := p.encode(canonical)
		copy(p.chain[:], raw[len(raw)-sha256.Size:])
		err = s.stageWriterPin(raw)
	}
	if err != nil {
		s.failure = err
		return errors.Join(ErrUncertain, err)
	}
	s.pin = &p
	s.tail = s.pin.chain
	return nil
}

func (s *ledgerState) stageWriterPin(raw []byte) error {
	if len(raw) > pinLimit {
		return ErrInvalid
	}
	if err := s.inject("writer-stage"); err != nil {
		return err
	}
	if err := createLedgerFile(s.root, pendingFile, raw); err != nil {
		return err
	}
	_, info, err := readLedgerFile(s.root, pendingFile, pinLimit)
	if err != nil {
		return err
	}
	s.files[pendingFile] = info
	if err := syncLedgerRoot(s.root); err != nil {
		return err
	}
	return s.publishWriterPin(raw)
}

func (s *ledgerState) publishWriterPin(raw []byte) error {
	if err := s.checkFiles(); err != nil {
		return err
	}
	staged := s.files[pendingFile]
	if staged == nil {
		return ErrUnavailable
	}
	if err := s.inject("writer-rename"); err != nil {
		return err
	}
	if err := s.root.Rename(pendingFile, "admission.pin"); err != nil {
		return err
	}
	if err := s.inject("writer-sync"); err != nil {
		return err
	}
	if err := syncLedgerRoot(s.root); err != nil {
		return err
	}
	check, info, err := readLedgerFile(s.root, "admission.pin", pinLimit)
	if err != nil || !os.SameFile(staged, info) || !bytes.Equal(check, raw) {
		return ErrUnavailable
	}
	delete(s.files, pendingFile)
	s.files["admission.pin"] = info
	return s.checkFiles()
}
