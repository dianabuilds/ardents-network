//go:build !windows

package route

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

type closedSpendAccessInfo struct {
	os.FileInfo
	status *syscall.Stat_t
}

func (info closedSpendAccessInfo) Sys() any { return info.status }

func TestClosedSpendLedgerRejectsUnsafeRootAndFiles(t *testing.T) {
	binding := ClosedSpendBinding{NetworkID: [32]byte{1}, ProfileDigest: [32]byte{2}, ReceiverNodeID: [32]byte{3}, ReceiverDutyGeneration: 4}
	t.Run("permissive root", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Chmod(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenClosedSpendLedger(root, binding); err == nil {
			t.Fatal("accepted a group-readable spend root")
		}
	})
	t.Run("symlinked root", func(t *testing.T) {
		parent := t.TempDir()
		root := filepath.Join(parent, "root")
		if err := os.Symlink(t.TempDir(), root); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenClosedSpendLedger(root, binding); err == nil {
			t.Fatal("accepted a symlinked spend root")
		}
	})
	t.Run("symlinked lease", func(t *testing.T) {
		root := t.TempDir()
		target := filepath.Join(root, "target")
		if err := os.WriteFile(target, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(root, closedSpendLockName)); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenClosedSpendLedger(root, binding); err == nil {
			t.Fatal("accepted a symlinked spend lease")
		}
	})
	t.Run("hard-linked ledger", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, closedSpendLedgerName)
		if err := os.WriteFile(path, encodeClosedSpendHeader(binding), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(path, path+".link"); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenClosedSpendLedger(root, binding); err == nil {
			t.Fatal("accepted a multiply linked spend journal")
		}
	})
}

func TestClosedSpendAccessRejectsWrongOwner(t *testing.T) {
	root, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wrong := uint32(os.Geteuid()) ^ 1
	if err := validateClosedSpendRootAccess("unused", closedSpendAccessInfo{FileInfo: root, status: &syscall.Stat_t{Uid: wrong}}); err == nil {
		t.Fatal("accepted a spend root owned by another user")
	}
	file, err := os.CreateTemp(t.TempDir(), "journal")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := validateClosedSpendFileAccess(file, closedSpendAccessInfo{FileInfo: info, status: &syscall.Stat_t{Uid: uint32(os.Geteuid()), Nlink: 2}}); err == nil {
		t.Fatal("accepted a multiply linked spend file")
	}
}
