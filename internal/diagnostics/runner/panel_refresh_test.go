//go:build linux

package runner

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func requestRefresh(t *testing.T, h http.Handler) panelRefresh {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:8090/refresh", nil))
	var p panelRefresh
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || bytes.Contains(w.Body.Bytes(), []byte("SECRET")) || json.Unmarshal(w.Body.Bytes(), &p) != nil {
		t.Fatalf("unsafe or invalid refresh, HTTP %d", w.Code)
	}
	return p
}

func TestPanelRefreshReadsEachHistoryOnce(t *testing.T) {
	current, other := reportFixture(t, 0), reportFixture(t, 7)
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	watches := map[int]int{}
	for i, d := range []string{current, other} {
		reportRow(t, d, "samples.ndjson", processSample{At: time.Now(), RSSBytes: uint64(10 + i)})
		// Observe closes as well, so successive opens cannot coalesce.
		wd, err := syscall.InotifyAddWatch(fd, filepath.Join(d, "samples.ndjson"), syscall.IN_OPEN|syscall.IN_CLOSE_NOWRITE)
		if err != nil {
			t.Fatal(err)
		}
		watches[wd] = 0
	}
	h := captureViewHandler(current, other, "")
	p := requestRefresh(t, h)
	if p.Plot == nil || len(p.Plot.Points) != 1 || p.Plot.Points[0].RSS != 10 || p.Report.Comparison == nil || p.Report.Comparison.Other.ExitCode != 7 || p.Report.Comparison.ResourceChanges["process-group-rss-peak"] != (reportResourceChange{Before: 11, After: 10}) {
		t.Fatal("comparison mixed histories")
	}
	var buf [4096]byte
	for {
		n, err := syscall.Read(fd, buf[:])
		if err == syscall.EAGAIN {
			break
		}
		if err != nil || n == 0 {
			t.Fatal("read watches", err)
		}
		for i := 0; i < n; i += syscall.SizeofInotifyEvent {
			if binary.NativeEndian.Uint32(buf[i+4:])&syscall.IN_OPEN != 0 {
				watches[int(binary.NativeEndian.Uint32(buf[i:]))]++
			}
		}
	}
	for wd, n := range watches {
		if n != 1 {
			t.Fatalf("watch %d: %d opens", wd, n)
		}
	}
	if strings.Count(dashboard, "fetch('/refresh'") != 1 || strings.Contains(dashboard, "fetch('/samples'") || strings.Contains(dashboard, "fetch('/report'") || strings.Contains(dashboard, "fetch('/summary'") {
		t.Fatal("dashboard duplicates refresh requests")
	}
}

func TestPanelRefreshTracksLiveAndTerminalHistory(t *testing.T) {
	d := reportFixture(t, 0)
	h := captureViewHandler(d, "", "")
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(d, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := readSummary(d)
	if err != nil {
		t.Fatal(err)
	}
	terminal := filepath.Join(d, "summary.json")
	if err := os.Remove(terminal); err != nil {
		t.Fatal(err)
	}
	live := s
	live.Finished = time.Time{}
	if err := writeJSON(filepath.Join(d, "live.json"), live); err != nil {
		t.Fatal(err)
	}
	const file = "samples.ndjson"
	const zero = `{"at":"2026-01-01T00:00:00Z","rss_bytes":0,"network_namespace":{"SECRET":5},"unavailable":["SECRET"]}` + "\n"
	write(file, zero)
	check := func(peak uint64, count int) panelRefresh {
		t.Helper()
		p := requestRefresh(t, h)
		v, ok := p.Report.Run.ResourceFacts["process-group-rss-peak"]
		if !ok || v != peak || p.Plot == nil || len(p.Plot.Points) != count || p.Plot.Points[count-1].RSS != peak {
			t.Fatalf("peak %d observed %v, plot %+v", v, ok, p.Plot)
		}
		return p
	}
	if p := check(0, 1); p.Report.Run.Status != "collecting" || !p.Report.Run.Complete || p.Summary == nil {
		t.Fatal("live counts need not match")
	}
	replacement := strings.Replace(zero, "bytes\":0", "bytes\":8", 1)
	write("replacement", replacement)
	if err := os.Rename(filepath.Join(d, "replacement"), filepath.Join(d, file)); err != nil {
		t.Fatal(err)
	}
	check(8, 1)
	write(file, zero+replacement)
	check(8, 2)
	s.Samples = 2
	if err := writeJSON(terminal, s); err != nil {
		t.Fatal(err)
	}
	if p := check(8, 2); !p.Report.Run.Finished || !p.Report.Run.Complete || p.Summary.Samples != 2 {
		t.Fatal("terminal summary did not replace live")
	}
	write(file, zero)
	if p := check(0, 1); p.Report.Run.Complete || !slices.Contains(p.Report.Run.Gaps, "resource-sample-count-mismatch") {
		t.Fatal("truncation missed")
	}
	write(file, zero+`{"at":`)
	if p := requestRefresh(t, h); p.Plot != nil || p.Summary == nil || p.Report.Run.Complete || !slices.Contains(p.Report.Run.Gaps, "resource-samples-invalid-or-truncated") {
		t.Fatal("partial record")
	}
	write(file, strings.Repeat(" ", recordLimit+1))
	if p := requestRefresh(t, h); p.Plot != nil || p.Summary == nil || !slices.Contains(p.Report.Run.Gaps, "resource-samples-unavailable") {
		t.Fatal("oversize history")
	}
	write(file, replacement)
	write("summary.json", "{")
	if p := requestRefresh(t, h); p.Summary != nil || p.Report.Run.Status != "unavailable" || p.Plot == nil || p.Plot.Points[0].RSS != 8 {
		t.Fatal("invalid summary hid history or fell back to live")
	}
	write("summary.json", "{}")
	if p := requestRefresh(t, h); p.Summary == nil || p.Report.Run.Status != "unavailable" || p.Plot == nil {
		t.Fatal("report requirements leaked into summary")
	}
}

func TestPanelRefreshBucketsObservedRSSOnly(t *testing.T) {
	d := reportFixture(t, 0)
	var body strings.Builder
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 1002; i++ {
		fmt.Fprintf(&body, "{\"at\":%q,\"rss_bytes\":%d}\n", start.Add(time.Duration(i)*time.Second).Format(time.RFC3339), i%2)
	}
	for _, extra := range []string{"", `,"rss_bytes":null`, `,"rss_bytes":99,"unavailable":["rss_bytes","SECRET"]`} {
		fmt.Fprintf(&body, `{"at":"2026-01-02T00:00:00Z","container_cgroup":{"pids.current":8,"SECRET":1}%s}`+"\n", extra)
	}
	if err := os.WriteFile(filepath.Join(d, "samples.ndjson"), []byte(body.String()), 0600); err != nil {
		t.Fatal(err)
	}
	p := requestRefresh(t, captureViewHandler(d, "", ""))
	plot := p.Plot
	if plot == nil || plot.Last.RSS != nil || plot.Last.Cgroup["pids.current"] != 8 || len(plot.Points) != 501 || plot.Start != start || plot.End != start.Add(1001*time.Second) || plot.Points[0].At != start.Add(time.Second) || p.Report.Run.ResourceFacts["process-group-rss-peak"] != 1 {
		t.Fatal("bad RSS bounds, peaks or last observation")
	}
}

func TestPanelRefreshIsolatesInvalidTimeEncoding(t *testing.T) {
	dir := reportFixture(t, 0)
	reportRow(t, dir, "samples.ndjson", map[string]any{"at": "2026-01-01T00:00:00+24:00", "rss_bytes": 7})
	p := requestRefresh(t, captureViewHandler(dir, "", ""))
	if p.Plot != nil || p.Summary == nil || p.Report.Run.ResourceFacts["process-group-rss-peak"] != 7 {
		t.Fatal("invalid plot time hid independent facts")
	}
}
