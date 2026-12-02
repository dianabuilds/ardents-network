package process

import (
	"os"
	"strconv"
	"strings"
)

// DedicatedAccountIDs resolves the service UID and its exclusive primary GID
// from the retained local passwd and group records.
func DedicatedAccountIDs(passwd, group []byte, name string) (uid, gid uint32, ok bool) {
	records := strings.Split(string(passwd), "\n")
	var userID, groupID string
	for _, line := range records {
		fields := strings.Split(line, ":")
		if len(fields) != 7 || fields[0] != name {
			continue
		}
		if userID != "" || fields[1] != "x" || fields[5] != "/nonexistent" || fields[6] != "/usr/sbin/nologin" {
			return 0, 0, false
		}
		userID, groupID = fields[2], fields[3]
		var uidOK, gidOK bool
		uid, uidOK = serviceAccountID(userID)
		gid, gidOK = serviceAccountID(groupID)
		if !uidOK || !gidOK {
			return 0, 0, false
		}
	}
	if userID == "" {
		return 0, 0, false
	}
	for _, line := range records {
		fields := strings.Split(line, ":")
		if len(fields) == 7 && fields[0] != name && (accountIDMatches(fields[2], uid) || accountIDMatches(fields[3], gid)) {
			return 0, 0, false
		}
	}
	found := false
	for _, line := range strings.Split(string(group), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) != 4 {
			continue
		}
		if fields[0] == name {
			if found || fields[1] != "x" || fields[2] != groupID || fields[3] != "" {
				return 0, 0, false
			}
			found = true
		} else if accountIDMatches(fields[2], gid) {
			return 0, 0, false
		}
		for _, member := range strings.Split(fields[3], ",") {
			if member == name {
				return 0, 0, false
			}
		}
	}
	if !found {
		return 0, 0, false
	}
	return uid, gid, true
}

func serviceAccountID(raw string) (uint32, bool) {
	n, err := strconv.ParseUint(raw, 10, 32)
	return uint32(n), err == nil && n != 0 && n != 1<<32-1 && strconv.FormatUint(n, 10) == raw
}

func accountIDMatches(raw string, wanted uint32) bool {
	n, err := strconv.ParseUint(raw, 10, 32)
	return err == nil && uint32(n) == wanted
}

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
