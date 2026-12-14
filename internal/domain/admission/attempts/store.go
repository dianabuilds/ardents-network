//go:build linux || darwin

package attempts

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

const journalMarker = "ardents-token-attempts-v1\n"

// Open claims one existing private root and refuses ambiguous retained state.
func Open(root string, network [32]byte, clock func() time.Time) (*Journal, error) {
	return openJournal(root, network, clock, syncJournalRoot, true)
}

// OpenRetained requires an existing complete journal and never initializes an
// empty root. It does not prove whether an absent history was ever created.
func OpenRetained(root string, network [32]byte, clock func() time.Time) (*Journal, error) {
	return openJournal(root, network, clock, syncJournalRoot, false)
}

// Only persistence can be substituted by fault tests; validation, lease and
// retained attempt handling follow the same production path.
func openJournal(root string, network [32]byte, clock func() time.Time, syncRoot func(string) error, allowFresh bool) (*Journal, error) {
	if !pathsyntax.IsCleanAbsolute(root) || network == [32]byte{} || clock == nil || clock().IsZero() {
		return nil, errors.New("admission token journal configuration invalid")
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("admission token journal root unavailable")
	}
	entries, err := readJournalInventory(root, 9)
	if err != nil || len(entries) > 8 {
		return nil, errors.New("admission token journal root shape unavailable")
	}
	fresh := len(entries) == 0
	if fresh && !allowFresh {
		return nil, errors.New("retained admission token journal is missing")
	}
	for _, entry := range entries {
		name := entry.Name()
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil || !info.Mode().IsRegular() || name != "owner.lock" && name != "root.marker" && name != "attempts" && !strings.HasPrefix(name, ".attempts-") {
			return nil, errors.New("admission token journal root entry invalid")
		}
	}
	if !fresh {
		file, err := os.Open(filepath.Join(root, "root.marker"))
		if err != nil {
			return nil, errors.New("admission token journal marker unavailable")
		}
		valid := validJournalMarker(file)
		_ = file.Close()
		if !valid {
			return nil, errors.New("admission token journal marker unavailable")
		}
	}
	if err := secureRoot(root); err != nil {
		return nil, err
	}
	lease, err := acquireLease(filepath.Join(root, "owner.lock"), fresh)
	if err != nil {
		return nil, err
	}
	journal := &Journal{root: root, network: network, clock: clock, lease: lease, records: make(map[[32]byte]Attempt)}
	fail := func(cause error) (*Journal, error) { return nil, errors.Join(cause, lease.release()) }
	if fresh {
		current, err := readJournalInventory(root, 2)
		if err != nil || len(current) != 1 || current[0].Name() != "owner.lock" {
			return fail(errors.New("admission token journal changed before claim"))
		}
		if err := writeJournalFile(filepath.Join(root, "root.marker"), []byte(journalMarker)); err != nil {
			return fail(err)
		}
		journal.floor = clock().UTC().Truncate(time.Second)
		if err := writeJournalFile(filepath.Join(root, "attempts"), journal.header(journal.floor)); err != nil {
			return fail(err)
		}
	} else if err := journal.load(); err != nil {
		return fail(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".attempts-") {
			if err := os.Remove(filepath.Join(root, entry.Name())); err != nil {
				return fail(err)
			}
		}
	}
	pinned, err := pinJournalFile(root)
	if err != nil {
		return fail(err)
	}
	if prior := journal.identity; prior != nil && (!os.SameFile(prior, pinned) || prior.Size() != pinned.Size() || !prior.ModTime().Equal(pinned.ModTime())) {
		return fail(errors.New("admission token journal changed while opening"))
	}
	journal.identity = pinned
	// Complete bytes can survive an initialization whose final flush failed.
	// Validated reopen must establish durability before acknowledging ownership.
	if err := syncRoot(root); err != nil {
		return fail(err)
	}
	return journal, nil
}

func validJournalMarker(reader io.Reader) bool {
	var marker [len(journalMarker) + 1]byte
	n, err := io.ReadFull(reader, marker[:])
	return err == io.ErrUnexpectedEOF && n == len(journalMarker) && string(marker[:n]) == journalMarker
}

func (journal *Journal) header(floor time.Time) []byte {
	raw := append([]byte(journalMagic), journal.network[:]...)
	return binary.BigEndian.AppendUint64(raw, uint64(floor.Unix()))
}

func (journal *Journal) load() (result error) {
	file, err := os.OpenFile(filepath.Join(journal.root, "attempts"), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	if size < journalHeader || size > journalHeader+maximumAttempts*attemptSize || (size-journalHeader)%attemptSize != 0 {
		return errors.New("admission token journal is incomplete or foreign")
	}
	reader := bufio.NewReader(file)
	var header [journalHeader]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return err
	}
	if string(header[:8]) != journalMagic || !bytes.Equal(header[8:40], journal.network[:]) {
		return errors.New("admission token journal is incomplete or foreign")
	}
	journal.floor = time.Unix(int64(binary.BigEndian.Uint64(header[40:])), 0).UTC()
	count := int(size-journalHeader) / attemptSize
	journal.records = make(map[[32]byte]Attempt, count)
	var frame [attemptSize]byte
	for range count {
		if _, err := io.ReadFull(reader, frame[:]); err != nil {
			return err
		}
		record, err := decodeAttempt(frame[:])
		if err != nil {
			return err
		}
		if _, exists := journal.records[record.digest]; exists {
			return errors.New("admission token journal duplicate")
		}
		journal.records[record.digest] = record
		if journal.earliestWindow.IsZero() || record.Window.Before(journal.earliestWindow) {
			journal.earliestWindow = record.Window
		}
		if record.observed.After(journal.floor) {
			journal.floor = record.observed
		}
	}
	if _, err := reader.Peek(1); err != io.EOF {
		return errors.Join(errors.New("admission token journal changed while reading"), err)
	}
	journal.identity = info
	if journal.floor.IsZero() || journal.clock().UTC().Before(journal.floor) {
		return errors.New("admission token journal time regressed")
	}
	return nil
}

func (journal *Journal) replace(records map[[32]byte]Attempt, floor time.Time) error {
	raw := slices.Grow(journal.header(floor), len(records)*attemptSize)
	keys := make([][32]byte, 0, len(records))
	for hash := range records {
		keys = append(keys, hash)
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	for _, hash := range keys {
		raw = appendAttempt(raw, records[hash])
	}
	file, err := os.CreateTemp(journal.root, ".attempts-")
	if err != nil {
		return err
	}
	path := file.Name()
	defer os.Remove(path)
	if err = file.Chmod(0o600); err == nil {
		_, err = file.Write(raw)
	}
	if err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return err
	}
	if err := os.Rename(path, filepath.Join(journal.root, "attempts")); err != nil {
		return err
	}
	if err := syncDirectory(journal.root); err != nil {
		return err
	}
	info, err := pinJournalFile(journal.root)
	if err != nil {
		return err
	}
	journal.identity = info
	return nil
}

func writeJournalFile(path string, raw []byte) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(raw)
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

// Pin the opened file's identity; later appends check their actual descriptor
// against this retained identity before changing the journal.
func pinJournalFile(root string) (os.FileInfo, error) {
	file, err := os.OpenFile(filepath.Join(root, "attempts"), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	return info, errors.Join(err, file.Close())
}

// readJournalInventory bounds the inventory before applying the owner's rules.
func readJournalInventory(root string, limit int) ([]os.DirEntry, error) {
	file, err := os.OpenFile(root, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	entries, err := file.ReadDir(limit)
	_ = file.Close()
	if errors.Is(err, io.EOF) {
		err = nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, err
}
