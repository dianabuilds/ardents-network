package spending

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
)

var errOriginalSpendFile = errors.New("closed spend original file changed")

// A configured pathname can invalidate the original owner, but only the
// retained directory and files supply I/O. The Ledger mutex owns these pins.
type spendCustody struct {
	root      *os.Root
	directory *os.File
	journal   *os.File
	rootInfo  os.FileInfo
}

func openSpendCustody(path string) (*spendCustody, error) {
	before, err := os.Lstat(path)
	if err != nil || !before.IsDir() || before.Mode()&os.ModeSymlink != 0 || !spendRootAdmitted(before) {
		return nil, errors.Join(errors.New("closed spend root must be a direct directory"), err)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	directory, err := openSpendSyncDirectory(root)
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	custody := &spendCustody{root: root, directory: directory, rootInfo: before}
	actual, err := directory.Stat()
	pinned, pinnedErr := root.Stat(".")
	if err != nil || pinnedErr != nil || !os.SameFile(before, actual) || !os.SameFile(before, pinned) {
		return nil, errors.Join(errors.New("closed spend original root changed"), err, pinnedErr, custody.close())
	}
	if err := custody.checkRoot(); err != nil {
		return nil, errors.Join(err, custody.close())
	}
	return custody, nil
}

func (c *spendCustody) checkRoot() error {
	named, err := os.Lstat(c.root.Name())
	if err != nil || !os.SameFile(named, c.rootInfo) || named.Mode() != c.rootInfo.Mode() || !spendRootAdmitted(named) {
		return errors.Join(errors.New("closed spend original root changed"), err)
	}
	return nil
}

func (c *spendCustody) checkFile(name string, file *os.File) error {
	named, nameErr := c.root.Lstat(name)
	pinned, pinErr := file.Stat()
	if nameErr != nil || pinErr != nil || !named.Mode().IsRegular() || named.Mode() != pinned.Mode() || !os.SameFile(named, pinned) {
		return errors.Join(errOriginalSpendFile, nameErr, pinErr)
	}
	return checkSpendFileLinks(file)
}

func (c *spendCustody) close() error {
	if c == nil {
		return nil
	}
	var journalErr error
	if c.journal != nil {
		journalErr = c.journal.Close()
	}
	return errors.Join(journalErr, c.directory.Close(), c.root.Close())
}

func (l *Ledger) checkOriginal() error {
	if cause := context.Cause(l.Failure()); cause != nil {
		return cause
	}
	err := l.originalError()
	if err != nil {
		l.reportFailure(err)
	}
	return err
}

// originalError lets mutations join custody and I/O errors before reporting a
// permanent cause to the owner.
func (l *Ledger) originalError() error {
	return errors.Join(
		l.custody.checkRoot(),
		l.custody.checkFile(closedSpendLockName, l.lease.file),
		l.custody.checkFile(closedSpendLedgerName, l.custody.journal),
	)
}

func openSpendRegular(root *os.Root, name string) (*os.File, error) {
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("closed spend file must be regular")
	}
	file, err := root.OpenFile(name, os.O_RDWR|spendExistingFlags, 0)
	if err != nil {
		return nil, err
	}
	pinned, pinErr := file.Stat()
	named, nameErr := root.Lstat(name)
	if pinErr != nil || nameErr != nil || !os.SameFile(before, pinned) || !os.SameFile(before, named) || named.Mode() != before.Mode() {
		return nil, errors.Join(errors.New("closed spend file changed during open"), nameErr, pinErr, file.Close())
	}
	if err := checkSpendFileLinks(file); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func readSpendJournal(file *os.File, maximum int) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(file, int64(maximum)+1))
	if err == nil && len(raw) > maximum {
		err = errors.New("closed spend ledger exceeds bound")
	}
	return raw, err
}

func (l *Ledger) replaceJournal(raw []byte) (result error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	name := ".closed-spend-" + hex.EncodeToString(nonce[:])
	root := l.custody.root
	staged, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if staged != nil {
			result = errors.Join(result, staged.Close(), root.Remove(name))
		}
	}()
	if _, err := staged.Write(raw); err != nil {
		return err
	}
	if err := staged.Sync(); err != nil {
		return err
	}
	if err := l.originalError(); err != nil {
		return err
	}
	if err := l.custody.checkFile(name, staged); err != nil {
		return err
	}
	if err := root.Rename(name, closedSpendLedgerName); err != nil {
		return err
	}
	previous := l.custody.journal
	l.custody.journal, staged = staged, nil
	return errors.Join(previous.Close(), l.custody.directory.Sync(), l.originalError())
}
