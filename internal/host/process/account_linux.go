package process

import "os"

// RequireUnprivilegedPrincipal checks the invoking process's real and
// effective user and group IDs and supplementary groups.
func RequireUnprivilegedPrincipal() error {
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 || gid == 0 || os.Getuid() != uid || os.Getgid() != gid {
		return errInput
	}
	groups, err := os.Getgroups()
	if err != nil {
		return err
	}
	for _, group := range groups {
		if group != gid {
			return errInput
		}
	}
	return nil
}
