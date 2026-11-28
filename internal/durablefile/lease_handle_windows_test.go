//go:build windows

package durablefile

import (
	"os"
	"strings"
	"syscall"
	"testing"
)

func openTestHandle(t *testing.T, path string, directory bool) syscall.Handle {
	t.Helper()
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	flags := uint32(syscall.FILE_ATTRIBUTE_NORMAL | syscall.FILE_FLAG_OPEN_REPARSE_POINT)
	share := uint32(syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE)
	if directory {
		flags = syscall.FILE_FLAG_BACKUP_SEMANTICS | syscall.FILE_FLAG_OPEN_REPARSE_POINT
		share |= syscall.FILE_SHARE_DELETE
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, share, nil,
		syscall.OPEN_EXISTING, flags, 0)
	if err != nil {
		t.Fatal(err)
	}
	return handle
}

func TestCheckLeaseIdentityRetainsRegularFile(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "lease")
	if err != nil {
		t.Fatal(err)
	}
	path := file.Name()
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	handle := openTestHandle(t, path, false)
	if err := CheckLeaseIdentity(handle, "lease is not a regular file"); err != nil {
		t.Fatalf("CheckLeaseIdentity(regular): %v", err)
	}
	if err := ReleaseLeaseHandle(handle); err != nil {
		t.Fatalf("ReleaseLeaseHandle: %v", err)
	}
}

func TestCheckLeaseIdentityRefusesDirectory(t *testing.T) {
	handle := openTestHandle(t, t.TempDir(), true)
	err := CheckLeaseIdentity(handle, "lease is not a regular file")
	if err == nil || !strings.Contains(err.Error(), "lease is not a regular file") {
		t.Fatalf("CheckLeaseIdentity(directory) = %v, want the caller refusal prose", err)
	}
}

func TestCheckLeaseIdentityRefusesInvalidHandle(t *testing.T) {
	err := CheckLeaseIdentity(0, "lease is not a regular file")
	if err == nil || !strings.Contains(err.Error(), "lease is not a regular file") {
		t.Fatalf("CheckLeaseIdentity(invalid) = %v, want the caller refusal prose", err)
	}
}

func TestReleaseLeaseHandleAlreadyReleased(t *testing.T) {
	if err := ReleaseLeaseHandle(0); err != nil {
		t.Fatalf("ReleaseLeaseHandle(0): %v", err)
	}
	if err := ReleaseLeaseHandle(syscall.InvalidHandle); err != nil {
		t.Fatalf("ReleaseLeaseHandle(InvalidHandle): %v", err)
	}
}
