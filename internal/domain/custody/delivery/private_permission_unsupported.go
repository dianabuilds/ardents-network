//go:build !linux && !windows

package delivery

import "os"

// Mode bits do not establish the owner-only ACL required for this output on
// this host. Refuse before the Vault or a staging file is opened.
func checkPrivatePermissionDestination(string, bool) error { return ErrPrivatePermissionUnavailable }
func checkPrivatePermissionAccess(*os.File, os.FileInfo) error {
	return ErrPrivatePermissionUnavailable
}
