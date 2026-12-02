//go:build linux && (endpoint_platform_native || endpoint_launch_native || endpoint_pair_native)

package endpoint

import (
	"os/exec"
	"strconv"
	"testing"
)

// CreateNativeAccount provisions the dedicated account using independent unused
// user and private group IDs. The test stand owns its cleanup.
func CreateNativeAccount(t *testing.T) (uid, gid int) {
	t.Helper()
	for n := 13100; n >= 12000; n-- {
		candidate := strconv.Itoa(n)
		if uid == 0 && exec.Command("getent", "passwd", candidate).Run() != nil {
			uid = n
			continue
		}
		if gid == 0 && exec.Command("getent", "group", candidate).Run() != nil {
			gid = n
		}
		if uid != 0 && gid != 0 {
			break
		}
	}
	if uid == 0 || gid == 0 {
		t.Fatal("no free Endpoint UID and private GID")
	}
	for _, args := range [][]string{
		{"groupadd", "-g", strconv.Itoa(gid), "ardents-endpoint"},
		{"useradd", "-u", strconv.Itoa(uid), "-g", strconv.Itoa(gid), "-d", "/nonexistent", "-s", "/usr/sbin/nologin", "-M", "ardents-endpoint"},
	} {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", args[0], err, out)
		}
	}
	return uid, gid
}
