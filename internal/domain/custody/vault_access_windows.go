package custody

import (
	"errors"
	"os"
	"reflect"
	"strings"

	"golang.org/x/sys/windows"
)

func normalizeVaultRoot(path string) string { return path }

func createVaultDirectory(path string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return errors.Join(ErrInvalid, err)
	}
	sid := user.User.Sid.String()
	security, err := windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;OICI;GA;;;" + sid + ")")
	if err != nil {
		return err
	}
	attributes := windows.SecurityAttributes{SecurityDescriptor: security}
	attributes.Length = uint32(reflect.TypeOf(attributes).Size())
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.CreateDirectory(name, &attributes)
}

func openVaultDirectoryAnchor(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Deny deletion of each retained directory so the native exclusive lock
	// and write-through replacement keep addressing the original namespace.
	handle, err := windows.CreateFile(name, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(handle), path)
	if file == nil {
		return nil, errors.Join(ErrInvalid, windows.CloseHandle(handle))
	}
	return file, nil
}

func vaultDirectoryAccess(file *os.File, info os.FileInfo, private bool) error {
	if !info.IsDir() {
		return ErrInvalid
	}
	return validateVaultWindowsAccess(file, true, private)
}

func vaultReadFlags() int { return os.O_RDONLY }

func vaultRegularAccess(file *os.File, info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return ErrInvalid
	}
	return validateVaultWindowsAccess(file, false, true)
}

func validateVaultWindowsAccess(file *os.File, directory, private bool) error {
	handle := windows.Handle(file.Fd())
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(directory != (info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0)) || !directory && info.NumberOfLinks != 1 {
		return errors.Join(ErrInvalid, err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return errors.Join(ErrInvalid, err)
	}
	security, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil || security == nil {
		return errors.Join(ErrInvalid, err)
	}
	owner, _, err := security.Owner()
	if err != nil || owner == nil || private && !owner.Equals(user.User.Sid) || !trustedVaultSID(owner.String(), user.User.Sid.String()) {
		return errors.Join(ErrInvalid, err)
	}
	acl, defaulted, err := security.DACL()
	if err != nil || defaulted || acl == nil {
		return errors.Join(ErrInvalid, err)
	}
	return validateVaultWindowsACL(security.String(), acl, user.User.Sid.String(), private)
}

func trustedVaultSID(sid, user string) bool {
	switch sid {
	case user, "SY", "BA", "S-1-5-18", "S-1-5-32-544", "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464":
		return true
	default:
		return false
	}
}

func validateVaultWindowsACL(descriptor string, acl *windows.ACL, user string, private bool) error {
	_, raw, ok := strings.Cut(descriptor, "D:")
	if !ok {
		return ErrInvalid
	}
	if dacl, _, ok := strings.Cut(raw, "S:"); ok {
		raw = dacl
	}
	entries := strings.Split(raw, "(")[1:]
	if len(entries) != int(acl.AceCount) {
		return ErrInvalid
	}
	for index, entry := range entries {
		fields := strings.Split(strings.TrimSuffix(entry, ")"), ";")
		if len(fields) != 6 {
			return ErrInvalid
		}
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, uint32(index), &ace); err != nil || ace == nil {
			return errors.Join(ErrInvalid, err)
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE || trustedVaultSID(fields[5], user) {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || fields[0] != "A" {
			return ErrInvalid
		}
		if private {
			// Creator Owner in an inheritance-only ACE controls only children
			// it owns. Every selected child is independently owner-checked.
			if fields[5] == "CO" && ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
				continue
			}
			return ErrInvalid
		}
		const fileDeleteChild = 0x0040
		const namespaceWrite = windows.DELETE | fileDeleteChild | windows.WRITE_DAC |
			windows.WRITE_OWNER | windows.FILE_WRITE_ATTRIBUTES | windows.GENERIC_WRITE | windows.GENERIC_ALL
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE == 0 && ace.Mask&namespaceWrite != 0 {
			return ErrInvalid
		}
	}
	return nil
}
