package lineguard

import (
	"os"
	"strconv"
	"testing"
)

func TestEndpointNeedsBothNamedDescriptors(t *testing.T) {
	pid := strconv.Itoa(os.Getpid())
	const names = "ardents-line-123:ardents-origin"
	if work, err := endpointWork(pid, "2", names); err != nil || work != 123 {
		t.Fatal(work, err)
	}
	for _, v := range [][3]string{{"0", "2", names}, {pid, "1", names}, {pid, "2", "ardents-line-123"}, {pid, "2", "ardents-line-0:ardents-origin"}, {pid, "2", "ardents-line-0123:ardents-origin"}, {pid, "2", names + ":other"}} {
		if w, err := endpointWork(v[0], v[1], v[2]); w != 0 || err == nil {
			t.Fatal(v)
		}
	}
	t.Setenv("LISTEN_PID", pid)
	t.Setenv("LISTEN_FDS", "2")
	t.Setenv("LISTEN_FDNAMES", "")
	if c, n, err := EndpointPort(); err == nil || c != nil || n != 0 {
		t.Fatal("partial activation became ordinary")
	}
}
