package custody

import (
	"errors"
	"fmt"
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
	// Request traversal so Windows applies the share modes to this handle.
	// Omitting delete sharing retains the directory name through the Vault
	// lifetime, including the absolute paths used by the native lock and rename.
	handle, err := windows.CreateFile(name, windows.FILE_TRAVERSE|windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL,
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
	if err := validateVaultWindowsObject(file, true); err != nil {
		return err
	}
	return validateVaultWindowsAccess(file, private)
}

func vaultReadFlags() int { return os.O_RDONLY }

func vaultRegularAccess(file *os.File, info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return ErrInvalid
	}
	if err := validateVaultWindowsObject(file, false); err != nil {
		return err
	}
	return validateVaultWindowsAccess(file, true)
}

func validateVaultWindowsObject(file *os.File, directory bool) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return fmt.Errorf("inspect original Vault handle: %w", errors.Join(ErrInvalid, err))
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		directory != (info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) ||
		!directory && info.NumberOfLinks != 1 {
		return fmt.Errorf("Vault handle type or link count: %w", ErrInvalid)
	}
	return nil
}

func validateVaultWindowsAccess(file *os.File, private bool) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return fmt.Errorf("identify Vault process owner: %w", errors.Join(ErrInvalid, err))
	}
	security, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil || security == nil {
		return fmt.Errorf("read Vault security descriptor: %w", errors.Join(ErrInvalid, err))
	}
	owner, _, err := security.Owner()
	if err != nil || owner == nil {
		return fmt.Errorf("read Vault owner: %w", errors.Join(ErrInvalid, err))
	}
	if private && !owner.Equals(user.User.Sid) {
		return fmt.Errorf("verify private Vault owner: %w", ErrInvalid)
	}
	if !private && !trustedVaultTrustee(owner.String(), user.User.Sid) {
		return fmt.Errorf("verify Vault ancestor owner: %w", ErrInvalid)
	}
	acl, defaulted, err := security.DACL()
	if err != nil || acl == nil || acl.AceCount == 0 || private && defaulted {
		return fmt.Errorf("read Vault DACL: %w", errors.Join(ErrInvalid, err))
	}
	return validateVaultWindowsACL(security.String(), acl, user.User.Sid, private)
}

func trustedVaultTrustee(trustee string, user *windows.SID) bool {
	switch trustee {
	case user.String(), "SY", "BA", "S-1-5-18", "S-1-5-32-544", "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464":
		return true
	}
	// Windows may render the current user as an SDDL alias, such as LA for
	// the local built-in Administrator. Resolve it to its native SID first.
	descriptor, err := windows.SecurityDescriptorFromString("O:" + trustee)
	if err != nil {
		return false
	}
	sid, _, err := descriptor.Owner()
	return err == nil && sid != nil && sid.Equals(user)
}

func validateVaultWindowsACL(descriptor string, acl *windows.ACL, user *windows.SID, private bool) error {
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
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE || trustedVaultTrustee(fields[5], user) {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || fields[0] != "A" {
			return fmt.Errorf("unsupported Vault DACL entry type: %w", ErrInvalid)
		}
		if private {
			// Creator Owner controls only children it owns. Each selected
			// child is independently owner-checked.
			if fields[5] == "CO" && ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
				continue
			}
			return fmt.Errorf("private Vault DACL grants access to another principal: %w", ErrInvalid)
		}
		// Share modes guard a live Vault. Ancestor DACLs must also prevent
		// a less-trusted account from moving its directories between opens.
		const fileDeleteChild = 0x0040
		const namespaceWrite = windows.DELETE | fileDeleteChild | windows.WRITE_DAC |
			windows.WRITE_OWNER | windows.FILE_WRITE_ATTRIBUTES | windows.GENERIC_WRITE | windows.GENERIC_ALL
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE == 0 && ace.Mask&namespaceWrite != 0 {
			return fmt.Errorf("Vault ancestor DACL grants namespace changes to another principal: %w", ErrInvalid)
		}
	}
	return nil
}
