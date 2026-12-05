//go:build windows

package custody

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

const windowsDirectoryWriteMask = uint64(0x00000002 | 0x00000004 | 0x00000010 | 0x00000040 |
	0x00000100 | 0x00010000 | 0x00040000 | 0x00080000 | 0x10000000 | 0x40000000)

func prepareVaultRootAccess(path string, created bool) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return ErrInvalid
	}
	if !created {
		descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
		if err != nil || descriptor == nil {
			return ErrInvalid
		}
		owner, _, err := descriptor.Owner()
		if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
			return ErrInvalid
		}
		entries, err := os.ReadDir(path)
		if err != nil || len(entries) != 0 {
			return nil
		}
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{AccessPermissions: windows.GENERIC_ALL,
		AccessMode: windows.GRANT_ACCESS, Inheritance: windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(user.User.Sid)}}}, nil)
	if err != nil {
		return ErrInvalid
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		return ErrInvalid
	}
	return nil
}

func protectVaultPrivateHandle(*os.File, bool) error {
	// New children inherit the protected root's sole owner ACE. The handle is
	// still validated below; os.File does not request WRITE_DAC on Windows.
	return nil
}

func validateVaultPathObject(path string, _ os.FileInfo) error {
	encoded, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ErrInvalid
	}
	attributes, err := windows.GetFileAttributes(encoded)
	if err != nil || attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return ErrInvalid
	}
	return nil
}

func validateVaultRootAccess(path string, _ os.FileInfo) error {
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	return validateOwnerOnlyVaultDescriptor(descriptor, err, true)
}

func validateVaultAncestorAccess(path string, _ os.FileInfo) error {
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil || descriptor == nil {
		return ErrInvalid
	}
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil || !windowsTrustedTrustees()[owner.String()] {
		return ErrInvalid
	}
	return validateWindowsAncestorDACL(descriptor.String())
}

func validateVaultPrivateDirectory(file *os.File, _ os.FileInfo) error {
	return validateVaultHandle(file)
}

func validateVaultPrivateFile(file *os.File, _ os.FileInfo) error {
	return validateVaultHandle(file)
}

func validateVaultHandle(file *os.File) error {
	descriptor, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	return validateOwnerOnlyVaultDescriptor(descriptor, err, false)
}

func validateOwnerOnlyVaultDescriptor(descriptor *windows.SECURITY_DESCRIPTOR, descriptorErr error, requireProtected bool) error {
	if descriptorErr != nil || descriptor == nil {
		return ErrInvalid
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return ErrInvalid
	}
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
		return ErrInvalid
	}
	dacl, defaulted, err := descriptor.DACL()
	if err != nil || dacl == nil || defaulted || dacl.AceCount == 0 ||
		strings.Count(descriptor.String(), ";;;"+user.User.Sid.String()+")") != int(dacl.AceCount) {
		return ErrInvalid
	}
	control, _, err := descriptor.Control()
	if err != nil || (requireProtected && control&windows.SE_DACL_PROTECTED == 0) {
		return ErrInvalid
	}
	return nil
}

func validateWindowsAncestorDACL(sddl string) error {
	trusted := windowsTrustedTrustees()
	dacl := sddl
	if index := strings.Index(dacl, "D:"); index >= 0 {
		dacl = dacl[index+2:]
	} else {
		return ErrInvalid
	}
	for {
		start := strings.IndexByte(dacl, '(')
		if start < 0 {
			break
		}
		end := strings.IndexByte(dacl[start+1:], ')')
		if end < 0 {
			return ErrInvalid
		}
		fields := strings.Split(dacl[start+1:start+1+end], ";")
		dacl = dacl[start+end+2:]
		if len(fields) != 6 {
			return ErrInvalid
		}
		switch fields[0] {
		case "D", "OD", "XD", "ZD":
			continue
		case "A", "OA":
		default:
			return ErrInvalid
		}
		if strings.Contains(fields[1], "IO") || trusted[fields[5]] {
			continue
		}
		writable, err := windowsRightsAreWritable(fields[2])
		if err != nil || writable {
			return ErrInvalid
		}
	}
	return nil
}

func windowsTrustedTrustees() map[string]bool {
	trusted := map[string]bool{
		"SY": true, "BA": true, "S-1-5-18": true, "S-1-5-32-544": true,
		"S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464": true,
	}
	if user, err := windows.GetCurrentProcessToken().GetTokenUser(); err == nil && user != nil && user.User.Sid != nil {
		trusted[user.User.Sid.String()] = true
	} else {
		return nil
	}
	return trusted
}

func windowsRightsAreWritable(rights string) (bool, error) {
	if strings.HasPrefix(rights, "0x") {
		mask, err := strconv.ParseUint(rights[2:], 16, 64)
		return mask&windowsDirectoryWriteMask != 0, err
	}
	if len(rights)%2 != 0 {
		return false, errors.New("invalid Windows access rights")
	}
	for len(rights) != 0 {
		right := rights[:2]
		rights = rights[2:]
		switch right {
		case "FR", "FX", "GR", "GX", "RC":
		case "FA", "FW", "GA", "GW", "SD", "WD", "WO", "DC", "CC", "WP", "SW":
			return true, nil
		default:
			return false, errors.New("unknown Windows access rights")
		}
	}
	return false, nil
}
