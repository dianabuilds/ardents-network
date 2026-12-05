//go:build windows

package route

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func validateClosedSpendRootAccess(path string, _ os.FileInfo) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return errors.New("closed spend root owner is unavailable")
	}
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return errors.New("closed spend root owner is unavailable")
	}
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
		return errors.New("closed spend root owner differs")
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{AccessPermissions: windows.GENERIC_ALL,
		AccessMode: windows.GRANT_ACCESS, Inheritance: windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(user.User.Sid)}}}, nil)
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		return errors.New("closed spend root owner-only DACL could not be enforced")
	}
	return verifyClosedSpendSecurityDescriptor(path, user.User.Sid)
}

func validateClosedSpendFileAccess(file *os.File, _ os.FileInfo) error {
	var status syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(file.Fd()), &status); err != nil || status.NumberOfLinks != 1 {
		return errors.New("closed spend file is not single-link")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return errors.New("closed spend file owner is unavailable")
	}
	descriptor, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return errors.New("closed spend file security is unavailable")
	}
	return verifyClosedSpendDescriptor(descriptor, user.User.Sid, false)
}

func verifyClosedSpendSecurityDescriptor(path string, sid *windows.SID) error {
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	return verifyClosedSpendDescriptor(descriptor, sid, true)
}

func verifyClosedSpendDescriptor(descriptor *windows.SECURITY_DESCRIPTOR, sid *windows.SID, protected bool) error {
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil || !owner.Equals(sid) {
		return errors.New("closed spend owner differs")
	}
	dacl, defaulted, err := descriptor.DACL()
	if err != nil || dacl == nil || defaulted || dacl.AceCount == 0 {
		return fmt.Errorf("closed spend owner-only DACL is unavailable: %v", err)
	}
	if strings.Count(descriptor.String(), ";;;"+sid.String()+")") != int(dacl.AceCount) {
		return errors.New("closed spend DACL contains another trustee")
	}
	control, _, err := descriptor.Control()
	if err != nil || protected && control&windows.SE_DACL_PROTECTED == 0 {
		return errors.New("closed spend DACL is not protected")
	}
	return nil
}
