package process

import (
	"strings"
	"testing"
)

func TestDedicatedAccountIDs(t *testing.T) {
	const passwd = "root:x:0:0:root:/root:/bin/sh\nardents-node:x:12021:13022::/nonexistent:/usr/sbin/nologin\n"
	const group = "root:x:0:\nardents-node:x:13022:\n"
	if uid, gid, ok := DedicatedAccountIDs([]byte(passwd), []byte(group), "ardents-node"); !ok || uid != 12021 || gid != 13022 {
		t.Fatalf("fixed unprivileged principal: uid=%d gid=%d admitted=%v", uid, gid, ok)
	}
	if uid, gid, ok := DedicatedAccountIDs([]byte(strings.Replace(passwd, ":12021:13022:", ":13022:13022:", 1)), []byte(group), "ardents-node"); !ok || uid != gid {
		t.Fatal("existing account with equal IDs refused", uid, gid)
	}
	for _, bad := range []struct {
		name   string
		passwd string
		group  string
	}{
		{"root-id", strings.ReplaceAll(passwd, "12021", "0"), group},
		{"shared-uid", passwd + "alias:x:12021:12021::/nonexistent:/usr/sbin/nologin\n", group},
		{"numeric-uid-alias", passwd + "alias:x:012021:888::/nonexistent:/usr/sbin/nologin\n", group},
		{"non-user-id", strings.Replace(passwd, ":12021:", ":4294967295:", 1), group},
		{"shared-primary-group", passwd + "other:x:777:13022::/nonexistent:/usr/sbin/nologin\n", group},
		{"wrong-named-group", passwd, strings.Replace(group, "13022", "12021", 1)},
		{"root-group", strings.Replace(passwd, ":13022:", ":0:", 1), group},
		{"interactive-shell", strings.ReplaceAll(passwd, "/usr/sbin/nologin", "/bin/sh"), group},
		{"duplicate-name", passwd + "ardents-node:x:12021:13022::/nonexistent:/usr/sbin/nologin\n", group},
		{"shared-gid", passwd, group + "alias:x:13022:\n"},
		{"supplementary-group", passwd, group + "other:x:998:ardents-node\n"},
	} {
		t.Run(bad.name, func(t *testing.T) {
			if uid, gid, ok := DedicatedAccountIDs([]byte(bad.passwd), []byte(bad.group), "ardents-node"); ok || uid != 0 || gid != 0 {
				t.Fatalf("invalid account returned uid=%d gid=%d admitted=%v", uid, gid, ok)
			}
		})
	}
}
