package custody

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	recordPrefix        = "record-"
	recordSuffix        = ".json"
	recordIDBytes       = 16
	maximumVaultRecords = 1024
	maximumVaultBytes   = 1 << 30
)

// recordPath uses the same filename grammar for creation and reopening.
func recordPath(directory, recordID string) string {
	return filepath.Join(directory, recordPrefix+recordID+recordSuffix)
}

func (vault *Vault) publishActiveRecord(recordID string, body []byte) error {
	return vault.publishRecord(vault.records, recordID, body)
}

func (vault *Vault) publishQuarantineRecord(recordID string, body []byte) error {
	return vault.publishRecord(vault.quarantine, recordID, body)
}

func (vault *Vault) publishRecord(directory, recordID string, body []byte) (resultErr error) {
	if err := vault.check(); err != nil {
		return err
	}
	dir := vault.storage.directory(directory)
	name := filepath.Base(recordPath(directory, recordID))
	if err := vault.reserveRecordSpace(int64(len(body))); err != nil {
		return err
	}
	file, temporary, err := dir.temporary(".record-")
	if err != nil {
		return fmt.Errorf("create encrypted vault temporary: %w", err)
	}
	defer func() {
		if err := dir.root.Remove(temporary); err != nil && !os.IsNotExist(err) {
			resultErr = errors.Join(resultErr, err)
		}
	}()
	if err := file.Chmod(0o600); err != nil {
		err = errors.Join(err, file.Close())
		return fmt.Errorf("protect vault temporary: %w", err)
	}
	if _, err := file.Write(body); err != nil {
		err = errors.Join(err, file.Close())
		return fmt.Errorf("write vault record: %w", err)
	}
	if err := file.Sync(); err != nil {
		err = errors.Join(err, file.Close())
		return fmt.Errorf("flush vault record: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close vault record: %w", err)
	}
	if _, err := dir.root.Lstat(name); err == nil {
		return fmt.Errorf("vault record collision: %w", ErrInvalid)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect vault record destination: %w", err)
	}
	if err := vault.check(); err != nil {
		return err
	}
	if err := dir.root.Link(temporary, name); err != nil {
		return fmt.Errorf("publish vault record: %w", err)
	}
	if err := dir.root.Remove(temporary); err != nil {
		return fmt.Errorf("remove vault record temporary: %w", err)
	}
	if err := dir.sync(); err != nil {
		return fmt.Errorf("flush vault record directory: %w", err)
	}
	if err := verifyPersistedEnvelope(dir, name, body); err != nil {
		return err
	}
	return nil
}

// verifyPersistedEnvelope confirms that the completed encrypted bytes were
// published unchanged and still meet the canonical envelope profile. It does
// not run another KDF: one custody operation has one explicit password attempt.
func verifyPersistedEnvelope(directory *vaultDirectory, name string, expected []byte) error {
	persisted, err := directory.read(name, maximumEnvelopeBytes)
	if err != nil {
		return fmt.Errorf("reopen encrypted vault record: %w", err)
	}
	defer clear(persisted)
	if !bytes.Equal(persisted, expected) {
		return ErrInvalid
	}
	if _, err := inspectEnvelope(persisted); err != nil {
		return err
	}
	return nil
}

func (vault *Vault) reserveRecordSpace(incoming int64) error {
	if incoming < 0 || incoming > maximumVaultBytes {
		return ErrInvalid
	}
	space := recordSpace{slots: maximumVaultRecords, bytes: maximumVaultBytes - incoming}
	for _, directory := range []string{vault.records, vault.quarantine} {
		if err := space.accountDirectory(vault.storage.directory(directory)); err != nil {
			return err
		}
	}
	return nil
}

type recordSpace struct {
	slots int
	bytes int64
}

func (space *recordSpace) accountDirectory(dir *vaultDirectory) (resultErr error) {
	file, err := dir.root.Open(".")
	if err != nil {
		return fmt.Errorf("open vault records: %w", err)
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	const batchSize = 128
	for {
		entries, err := file.ReadDir(min(batchSize, space.slots))
		if err != nil && err != io.EOF {
			return fmt.Errorf("list vault records: %w", err)
		}
		// The incoming record needs one slot. A full batch can prove
		// refusal without inspecting any of its files.
		if len(entries) >= space.slots {
			return ErrInvalid
		}
		space.slots -= len(entries)
		for _, entry := range entries {
			if entry.IsDir() || !validRecordFilename(entry.Name()) {
				return fmt.Errorf("vault record root: %w", ErrInvalid)
			}
			info, err := dir.root.Lstat(entry.Name())
			if err != nil || !info.Mode().IsRegular() {
				return fmt.Errorf("inspect vault record: %w", errors.Join(ErrInvalid, err))
			}
			if info.Size() > space.bytes {
				return ErrInvalid
			}
			space.bytes -= info.Size()
		}
		if err == io.EOF {
			return nil
		}
	}
}

func validRecordFilename(value string) bool {
	if len(value) != len(recordPrefix)+2*recordIDBytes+len(recordSuffix) || !strings.HasPrefix(value, recordPrefix) || !strings.HasSuffix(value, recordSuffix) {
		return false
	}
	return validRecordID(value[len(recordPrefix) : len(value)-len(recordSuffix)])
}

func readEnvelopeFile(path string) ([]byte, error) {
	return readRegularFile(path, maximumEnvelopeBytes)
}

// readRegularFile excludes directories, symlinks, devices, and other special
// objects before bounded reading. Platform handle/reparse resistance remains a
// separate qualification obligation for external paths. Vault-owned files use
// the retained directory owner.
func readRegularFile(path string, maximum uint64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrInvalid
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, int64(maximum)+1))
	if err != nil {
		return nil, err
	}
	if uint64(len(body)) > maximum {
		clear(body)
		return nil, ErrInvalid
	}
	return body, nil
}

func freshRecordID() (string, error) {
	bytes := make([]byte, recordIDBytes)
	if _, err := io.ReadFull(rand.Reader, bytes); err != nil {
		return "", fmt.Errorf("record identifier: %w", err)
	}
	defer clear(bytes)
	return hex.EncodeToString(bytes), nil
}

func validRecordID(value string) bool {
	if len(value) != 2*recordIDBytes {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && hex.EncodeToString(decoded) == value
}
