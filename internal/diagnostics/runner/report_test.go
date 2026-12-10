//go:build linux

package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func reportFixture(t *testing.T, exit int) string {
	t.Helper()
	dir := t.TempDir()
	now := time.Now().UTC()
	manifest := map[string]any{"schema": "ardents-local-diagnostics-v1", "source_sha": strings.Repeat("a", 40), "source_tree_sha256": strings.Repeat("b", 64), "image": "sha256:" + strings.Repeat("c", 64), "go": "go version go1.26.8 linux/amd64", "timeout": "2m"}
	s := summary{Started: now.Add(-time.Minute), Finished: now.Add(-50 * time.Second), ExitCode: exit, Counts: map[string]uint64{}, Peak: map[string]float64{}}
	for name, value := range map[string]any{"manifest.json": manifest, "summary.json": s} {
		if err := writeJSON(filepath.Join(dir, name), value); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"events.ndjson", "samples.ndjson"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
func reportRow(t *testing.T, dir, name string, value any) {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, werr := f.Write(append(body, '\n'))
	cerr := f.Close()
	if werr != nil || cerr != nil {
		t.Fatal(werr, cerr)
	}
	body, err = os.ReadFile(filepath.Join(dir, "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sum summary
	if err := json.Unmarshal(body, &sum); err != nil {
		t.Fatal(err)
	}
	if name == "samples.ndjson" {
		sum.Samples++
	} else {
		row, _ := json.Marshal(value)
		var ev event
		if err := json.Unmarshal(row, &ev); err != nil {
			t.Fatal(err)
		}
		sum.Counts[ev.Kind]++
	}
	body, err = json.Marshal(sum)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "summary.json"), body, 0600); err != nil {
		t.Fatal(err)
	}
}
func TestAssistantFailureIsObservationAndCleanupRemainsSeparate(t *testing.T) {
	dir := reportFixture(t, 2)
	now := time.Now().UTC()
	reportRow(t, dir, "events.ndjson", event{ObservedAt: now, Schema: "ardents-headless-runtime-event-v1", Kind: "headless-runtime-connection-operation-failed", Failure: "caller-context"})
	reportRow(t, dir, "events.ndjson", event{ObservedAt: now, Schema: "ardents-source-event-v1", Kind: "source-failed", Failure: "cleanup"})
	reportRow(t, dir, "events.ndjson", event{ObservedAt: now, Schema: "ardents-headless-runtime-event-v1", Kind: "headless-runtime-ready"})
	r := assessRun(dir, now)
	if r.Status != "command-failed" || r.FirstObserved == nil || r.FirstObserved.Record != 1 || len(r.Failures) != 2 || r.Failures[1].Category != "cleanup" {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(strings.Join(r.Gaps, " "), "current-capability-readiness-not-established") {
		t.Fatal("historical READY became current readiness")
	}
	var text bytes.Buffer
	if err := writeAssistantText(&text, assistantReport{Run: r}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "cleanup") || !strings.Contains(text.String(), "не доказанная первопричина") {
		t.Fatal(text.String())
	}
}
func TestAssistantReadsFirstEventOutsideOldTail(t *testing.T) {
	dir := reportFixture(t, 1)
	reportRow(t, dir, "events.ndjson", event{ObservedAt: time.Now(), Schema: "ardents-source-event-v1", Kind: "source-failed", Failure: "background-work"})
	for range 300 {
		reportRow(t, dir, "events.ndjson", event{ObservedAt: time.Now(), Schema: "ardents-node-event-v1", Kind: "lifecycle", State: "READY"})
	}
	r := assessRun(dir, time.Now())
	if r.FirstObserved == nil || r.FirstObserved.Record != 1 {
		t.Fatalf("earliest retained event lost: %+v", r)
	}
}
func TestAssistantRejectsInvalidAndTruncatedEvidenceWithoutLeaking(t *testing.T) {
	for _, body := range []string{
		`{"started":"SECRET"}`,
		`{"exit_code":0,"exit_code":2}`,
		`{"started":"2026-09-30T00:00:00Z","exit_code":0`,
	} {
		dir := reportFixture(t, 0)
		if err := os.WriteFile(filepath.Join(dir, "summary.json"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		r := assessRun(dir, time.Now())
		encoded, _ := json.Marshal(r)
		if r.Status != "unavailable" || r.Complete || bytes.Contains(encoded, []byte("SECRET")) {
			t.Fatalf("%s", encoded)
		}
	}
	dir := reportFixture(t, 0)
	if err := os.WriteFile(filepath.Join(dir, "events.ndjson"), []byte(`{"kind":"SECRET"}`), 0600); err != nil {
		t.Fatal(err)
	}
	r := assessRun(dir, time.Now())
	if r.Complete || r.Status != "command-completed-with-incomplete-evidence" {
		t.Fatalf("%+v", r)
	}
}
func TestAssistantUnknownFieldsAndCategoriesCannotEscapeProjection(t *testing.T) {
	dir := reportFixture(t, 2)
	reportRow(t, dir, "events.ndjson", map[string]any{"observed_at": time.Now(), "schema": "ardents-headless-runtime-event-v1", "kind": "headless-runtime-failed", "failure": "SECRET", "target": "SECRET"})
	reportRow(t, dir, "samples.ndjson", map[string]any{"at": time.Now(), "rss_bytes": 42, "container_cgroup": map[string]uint64{"SECRET": 99, "memory.events:max": 3}, "unavailable": []string{"SECRET"}, "extra": "SECRET"})
	r := assessRun(dir, time.Now())
	body, _ := json.Marshal(r)
	if bytes.Contains(body, []byte("SECRET")) || r.Complete || r.ResourceFacts["memory.events:max"] != 3 {
		t.Fatalf("%s", body)
	}
	samples, err := safeSamplesForPanel(dir)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = json.Marshal(samples)
	if bytes.Contains(body, []byte("SECRET")) {
		t.Fatalf("%s", body)
	}
	s := summary{Counts: map[string]uint64{"SECRET": 9}, Peak: map[string]float64{"SECRET": 9}}
	clean, err := safeSummaryForPanel(s)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = json.Marshal(clean)
	if bytes.Contains(body, []byte("SECRET")) {
		t.Fatal("summary leak")
	}
}
func TestAssistantMemoryMaxWithoutOOMIsOnlyContainerFact(t *testing.T) {
	dir := reportFixture(t, 0)
	reportRow(t, dir, "samples.ndjson", processSample{At: time.Now(), Cgroup: map[string]uint64{"memory.events:max": 7, "memory.events:oom": 0, "memory.events:oom_kill": 0, "memory.max": 4096}, RSSBytes: 100})
	r := assessRun(dir, time.Now())
	if r.ResourceFacts["memory.events:max"] != 7 || r.ResourceFacts["memory.events:oom_kill"] != 0 {
		t.Fatalf("%+v", r)
	}
	found := false
	for _, c := range r.NextChecks {
		if c.ID == "resource-control" {
			found = true
		}
	}
	if !found {
		t.Fatal("hard-limit evidence not explained")
	}
	if r.FirstObserved != nil {
		t.Fatal("resource counter invented owner failure")
	}
}
func TestAssistantComparisonKeepsFailAndRefusesSpeedup(t *testing.T) {
	failed := reportFixture(t, 2)
	passed := reportFixture(t, 0)
	a := buildAssistantReport(passed, failed, time.Now())
	found := false
	for _, c := range a.Comparison.Other.NextChecks {
		if c.ID == "owner-observation-control" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing owner evidence offers no next observation")
	}
	if a.Comparison == nil || a.Comparison.Other.ExitCode != 2 || a.Comparison.Conditions != "unknown" {
		t.Fatalf("%+v", a)
	}
	var text bytes.Buffer
	if err := writeAssistantText(&text, a); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "exit=2") || !strings.Contains(text.String(), "Ускорение") && !strings.Contains(text.String(), "ускорении") {
		t.Fatal(text.String())
	}
	body, err := os.ReadFile(filepath.Join(failed, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	m["go"] = "go version go1.26.7 linux/amd64"
	body, err = json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(failed, "manifest.json"), body, 0600); err != nil {
		t.Fatal(err)
	}
	a = buildAssistantReport(passed, failed, time.Now())
	if a.Comparison.Conditions != "different" || len(a.Comparison.Differences) != 1 || a.Comparison.Differences[0] != "compiler" {
		t.Fatalf("%+v", a)
	}
}
func TestAssistantLiveFreshnessAndSourceChangeAreSeparate(t *testing.T) {
	dir := reportFixture(t, 0)
	body, err := os.ReadFile(filepath.Join(dir, "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s summary
	if err := json.Unmarshal(body, &s); err != nil {
		t.Fatal(err)
	}
	s.Finished = time.Time{}
	s.ExitCode = -1
	if err := os.Remove(filepath.Join(dir, "summary.json")); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(dir, "live.json"), s); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(filepath.Join(dir, "live.json"), old, old); err != nil {
		t.Fatal(err)
	}
	r := assessRun(dir, time.Now())
	if r.Status != "observation-stale" || r.Finished || r.Complete {
		t.Fatalf("%+v", r)
	}
	s.Finished = time.Now()
	s.SourceChanged = true
	s.ExitCode = 0
	if err := writeJSON(filepath.Join(dir, "summary.json"), s); err != nil {
		t.Fatal(err)
	}
	r = assessRun(dir, time.Now())
	if !r.SourceChanged || r.Complete || r.Status != "command-completed-with-incomplete-evidence" {
		t.Fatalf("%+v", r)
	}
}
func TestAssistantSpecialFilesAndSymlinksRefuseWithoutBlocking(t *testing.T) {
	for _, name := range []string{"summary.json", "events.ndjson", "samples.ndjson"} {
		dir := reportFixture(t, 0)
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(filepath.Join(dir, name), 0600); err != nil {
			t.Fatal(err)
		}
		done := make(chan runReport, 1)
		go func() { done <- assessRun(dir, time.Now()) }()
		select {
		case r := <-done:
			if r.Complete {
				t.Fatal("FIFO accepted")
			}
		case <-time.After(time.Second):
			t.Fatal("FIFO blocked")
		}
	}
	dir := reportFixture(t, 0)
	if err := os.Remove(filepath.Join(dir, "summary.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(reportFixture(t, 0), "summary.json"), filepath.Join(dir, "summary.json")); err != nil {
		t.Fatal(err)
	}
	if r := assessRun(dir, time.Now()); r.Status != "unavailable" || r.Complete {
		t.Fatalf("%+v", r)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	if r := assessRun(alias, time.Now()); r.Status != "unavailable" {
		t.Fatal("directory symlink accepted")
	}
}
func TestAssistantCLIAndPanelUseSameExplanation(t *testing.T) {
	dir := reportFixture(t, 7)
	expected := buildAssistantReport(dir, "", time.Now())
	w := httptest.NewRecorder()
	captureViewHandler(dir, "", "").ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:8090/report?dir=/etc", nil))
	var actual assistantReport
	if err := json.Unmarshal(w.Body.Bytes(), &actual); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || actual.Run.Status != expected.Run.Status || actual.Run.ExitCode != 7 {
		t.Fatal(w.Body.String())
	}
	for _, path := range []string{"/manifest.json", "/command.json", "/events.ndjson", "/report/../../etc/passwd"} {
		w = httptest.NewRecorder()
		captureViewHandler(dir, "", "").ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:8090"+path, nil))
		if w.Code == 200 {
			t.Fatalf("raw/control route admitted: %s", path)
		}
	}
	w = httptest.NewRecorder()
	captureViewHandler(dir, "", "").ServeHTTP(w, httptest.NewRequest("POST", "http://127.0.0.1:8090/report", nil))
	if w.Code != 405 {
		t.Fatal("read-only boundary lost")
	}
}
func TestAssistantJSONDepthDuplicateAndBounds(t *testing.T) {
	if validJSONRecord([]byte(`{"exit_code":2,"EXIT_CODE":0}`)) || validJSONRecord([]byte(`{"nested":{"x":1,"x":2}}`)) || validJSONRecord([]byte(strings.Repeat("[", 33)+"0"+strings.Repeat("]", 33))) {
		t.Fatal("ambiguous or too-deep input admitted")
	}
	dir := reportFixture(t, 0)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), bytes.Repeat([]byte(" "), lineLimit+1), 0600); err != nil {
		t.Fatal(err)
	}
	r := assessRun(dir, time.Now())
	if r.Complete {
		t.Fatal("oversize manifest admitted")
	}
}

func TestAssistantUnicodeAliasesCannotOverrideEvidence(t *testing.T) {
	for _, key := range []string{"\u017fource_tree_changed", "\u017famples"} {
		t.Run(key, func(t *testing.T) {
			dir := reportFixture(t, 0)
			path := filepath.Join(dir, "summary.json")
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var original summary
			if err := json.Unmarshal(body, &original); err != nil {
				t.Fatal(err)
			}
			original.SourceChanged = true
			original.Samples = 1
			body, err = json.Marshal(original)
			if err != nil {
				t.Fatal(err)
			}
			value := "false"
			if strings.HasSuffix(key, "amples") {
				value = "0"
			}
			alias := append(bytes.TrimSpace(body)[:len(bytes.TrimSpace(body))-1], []byte(`,"`+key+`":`+value+`}`)...)
			if validJSONRecord(alias) {
				t.Fatal("Unicode alias admitted")
			}
			if err := os.WriteFile(path, alias, 0600); err != nil {
				t.Fatal(err)
			}
			if r := assessRun(dir, time.Now()); r.Complete {
				t.Fatal("ambiguous summary became complete")
			}
		})
	}
}

func TestAssistantMissingRowsCannotBecomeComplete(t *testing.T) {
	dir := reportFixture(t, 0)
	reportRow(t, dir, "events.ndjson", event{ObservedAt: time.Now(), Schema: "ardents-source-event-v1", Kind: "source-failed", Failure: "cleanup"})
	reportRow(t, dir, "samples.ndjson", processSample{At: time.Now(), RSSBytes: 10})
	if err := os.WriteFile(filepath.Join(dir, "events.ndjson"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "samples.ndjson"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	r := assessRun(dir, time.Now())
	if r.Complete || r.FirstObserved != nil {
		t.Fatalf("%+v", r)
	}
	gaps := strings.Join(r.Gaps, " ")
	if !strings.Contains(gaps, "event-history-count-mismatch") || !strings.Contains(gaps, "resource-sample-count-mismatch") {
		t.Fatal(gaps)
	}
}
func TestAssistantToolInventoryProjectsOnlyKnownVersions(t *testing.T) {
	dir := reportFixture(t, 0)
	inventory := "staticcheck 2025.1.1 (0.6.1)\nScanner: govulncheck@v1.1.4\nPowerShell 7.6.6\nSECRET address SECRET\nmod github.com/kisielk/errcheck v1.20.0\nmod github.com/go-delve/delve v1.27.2\n"
	if err := os.WriteFile(filepath.Join(dir, "tools.txt"), []byte(inventory), 0600); err != nil {
		t.Fatal(err)
	}
	r := assessRun(dir, time.Now())
	body, _ := json.Marshal(r)
	if len(r.Conditions.Tools) != 5 || r.Conditions.Tools["errcheck"] != "v1.20.0" || bytes.Contains(body, []byte("SECRET")) {
		t.Fatalf("%s", body)
	}
	if err := os.WriteFile(filepath.Join(dir, "tools.txt"), []byte(inventory+"Scanner: govulncheck@v1.1.3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r = assessRun(dir, time.Now())
	if r.Conditions.Tools["govulncheck"] != "" || !strings.Contains(strings.Join(r.Gaps, " "), "tool-versions-ambiguous") {
		t.Fatal("contradictory tool version retained")
	}
}
func TestAssistantDeclaredModeAndProfilingAreCaptured(t *testing.T) {
	source := t.TempDir()
	dir := filepath.Join(t.TempDir(), "run")
	on := true
	if err := supervise(dir, source, []string{"sh", "-c", "exit 7"}, 5*time.Second, false, reportConditions{Mode: "test", Race: &on, Profiling: &on}); err == nil {
		t.Fatal("command failure hidden")
	}
	r := assessRun(dir, time.Now())
	if r.Status != "command-failed" || r.ExitCode != 7 || r.Conditions.Mode != "test" || r.Conditions.Race == nil || !*r.Conditions.Race || r.Conditions.Profiling == nil || !*r.Conditions.Profiling {
		t.Fatalf("%+v", r)
	}
	found := false
	for _, c := range r.NextChecks {
		if c.ID == "unprofiled-control" {
			found = true
		}
	}
	if !found {
		t.Fatal("profiling overhead ignored")
	}
}
func TestAssistantNormalExitDoesNotInventOwnerFailure(t *testing.T) {
	dir := reportFixture(t, 0)
	reportRow(t, dir, "events.ndjson", event{ObservedAt: time.Now(), Schema: "ardents-node-event-v1", Kind: "lifecycle", State: "EXIT"})
	r := assessRun(dir, time.Now())
	if !r.Complete || r.FirstObserved != nil {
		t.Fatalf("%+v", r)
	}
}

func TestAssistantObservedZeroAndPSIPressureAreVisible(t *testing.T) {
	dir := reportFixture(t, 0)
	reportRow(t, dir, "samples.ndjson", processSample{At: time.Now(), Cgroup: map[string]uint64{"memory.events:max": 5, "memory.events:oom": 0, "memory.events:oom_kill": 0}, Pressure: map[string]float64{"cpu": 0, "memory": 12.5, "io": 3.5}})
	r := assessRun(dir, time.Now())
	for _, key := range []string{"memory.events:oom", "memory.events:oom_kill"} {
		value, ok := r.ResourceFacts[key]
		if !ok || value != 0 {
			t.Fatalf("observed zero missing: %s %+v", key, r)
		}
	}
	if cpu, ok := r.PressurePeaks["cpu"]; !ok || cpu != 0 || r.PressurePeaks["memory"] != 12.5 {
		t.Fatalf("PSI evidence missing: %+v", r)
	}
}
func TestAssistantComparisonIncludesMemoryAndTaskBudgets(t *testing.T) {
	before := reportFixture(t, 0)
	after := reportFixture(t, 0)
	reportRow(t, before, "samples.ndjson", processSample{At: time.Now(), Cgroup: map[string]uint64{"memory.max": 4 << 30, "pids.max": 256, "memory.events:oom_kill": 0}})
	reportRow(t, after, "samples.ndjson", processSample{At: time.Now(), Cgroup: map[string]uint64{"memory.max": 8 << 30, "pids.max": 512, "memory.events:oom_kill": 1}})
	r := buildAssistantReport(after, before, time.Now())
	diff := strings.Join(r.Comparison.Differences, " ")
	if r.Comparison.Conditions != "different" || !strings.Contains(diff, "memory-budget") || !strings.Contains(diff, "task-budget") {
		t.Fatalf("%+v", r.Comparison)
	}
	if r.Comparison.ResourceChanges["memory.events:oom_kill"].Before != 0 || r.Comparison.ResourceChanges["memory.events:oom_kill"].After != 1 {
		t.Fatal("counter differences missing")
	}
	var out bytes.Buffer
	if err := writeAssistantText(&out, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "memory.max") || !strings.Contains(out.String(), "pids.max") {
		t.Fatal(out.String())
	}
}

func connectionSnapshotFixture() []byte {
	return []byte(`{"schema":"ardents-reader-trace-v1","state":"joined","outcome":"failed","lost_records":0,"record_limit":64,"records":[{"stage":"admission","state":"started","elapsed_ns":0},{"stage":"admission","state":"failed","elapsed_ns":2,"duration_ns":2},{"stage":"caller-join","state":"started","elapsed_ns":3},{"stage":"caller-join","state":"completed","elapsed_ns":4,"duration_ns":1}]}`)
}

func TestConnectionSnapshotValidationAndGaps(t *testing.T) {
	observation, err := decodeConnectionObservation(connectionSnapshotFixture())
	if err != nil {
		t.Fatal(err)
	}
	if observation.State != "joined" || observation.Association == "" || len(observation.Missing) != 14 {
		t.Fatalf("projection: %+v", observation)
	}
	invalid := []string{
		strings.Replace(string(connectionSnapshotFixture()), "\"outcome\":\"failed\"", "\"outcome\":\"completed\"", 1),
		strings.Replace(string(connectionSnapshotFixture()), `"lost_records":0,`, "", 1),
		strings.Replace(string(connectionSnapshotFixture()), `"lost_records":0`, `"Lost_records":0`, 1),
		strings.Replace(string(connectionSnapshotFixture()), `"duration_ns":2`, `"duration_ns":1`, 1),
		strings.Replace(string(connectionSnapshotFixture()), `"elapsed_ns":0`, `"elapsed_ns":null`, 1),
		strings.Replace(string(connectionSnapshotFixture()), `"caller-join"`, `"peer-target"`, 1),
		strings.Replace(string(connectionSnapshotFixture()), `"schema":`, `"Target":"private","schema":`, 1),
		strings.Replace(string(connectionSnapshotFixture()), `"record_limit":64`, `"record_limit":65`, 1),
		strings.Replace(string(connectionSnapshotFixture()), `"lost_records":0`, `"lost_records":1`, 1),
		strings.Replace(string(connectionSnapshotFixture()), `"schema":`, `"schema":"foreign","schema":`, 1),
	}
	for _, body := range invalid {
		if _, err := decodeConnectionObservation([]byte(body)); err == nil {
			t.Fatal("invalid Connection facts admitted")
		}
	}
	if _, err := decodeConnectionObservation(bytes.Repeat([]byte(" "), 32<<10+1)); err == nil {
		t.Fatal("oversize input admitted")
	}
}

func TestConnectionPanelDefaultDoesNotSelectOwnerOrAttachRun(t *testing.T) {
	response := httptest.NewRecorder()
	captureViewHandler(reportFixture(t, 0), "", "").ServeHTTP(response, httptest.NewRequest("GET", "http://127.0.0.1:8090/connection", nil))
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"state":"unselected"`) || strings.Contains(response.Body.String(), "joined") {
		t.Fatal("default panel claimed live capture")
	}
}

func TestConnectionJoinedRequiresReleaseAfterSuccessfulActivation(t *testing.T) {
	body := string(connectionSnapshotFixture())
	body = strings.ReplaceAll(body, "admission", "activation")
	body = strings.Replace(body, "\"state\":\"failed\"", "\"state\":\"completed\"", 1)
	if _, err := decodeConnectionObservation([]byte(body)); err == nil {
		t.Fatal("acquired session joined without release")
	}
	// Refused activation never acquired a session; paired caller join is enough.
	refusal := strings.ReplaceAll(string(connectionSnapshotFixture()), "admission", "activation")
	if _, err := decodeConnectionObservation([]byte(refusal)); err != nil {
		t.Fatal(err)
	}
}

// The collector can read a selected Reader socket from earlier builds.
// Independent snapshots exercise its CLI, private output, and panel.
func TestReaderSocketFixtureUsesSameProjectionInCLIFileAndPanel(t *testing.T) {
	for _, ending := range []string{"completed", "canceled"} {
		t.Run(ending, func(t *testing.T) {
			private := t.TempDir()
			if err := os.Chmod(private, 0700); err != nil {
				t.Fatal(err)
			}
			socket := filepath.Join(private, "process.sock")
			var snapshot atomic.Value
			snapshot.Store([]byte(`{"schema":"ardents-reader-trace-v1","state":"waiting","lost_records":0,"record_limit":64,"records":[]}`))
			closeSocket := serveReaderFixture(t, socket, func() []byte { return snapshot.Load().([]byte) })
			waiting, err := readConnectionObservation(t.Context(), socket)
			if err != nil || waiting.State != "waiting" || waiting.Outcome != "" {
				t.Fatalf("waiting snapshot: %+v %v", waiting, err)
			}
			snapshot.Store([]byte(`{"schema":"ardents-reader-trace-v1","state":"active","lost_records":0,"record_limit":64,"records":[{"stage":"worker-activation","state":"started","elapsed_ns":0,"remaining_budget_ns":2000000000}]}`))
			active, err := readConnectionObservation(t.Context(), socket)
			if err != nil || active.State != "active" || active.Outcome != "" {
				t.Fatalf("active snapshot: %+v %v", active, err)
			}
			contextStop, expectedStop := "", ""
			if ending == "canceled" {
				contextStop = `,"context_stop":"canceled"`
				expectedStop = ending
			}
			snapshot.Store([]byte(`{"schema":"ardents-reader-trace-v1","state":"joined","outcome":"` + ending + `","lost_records":0,"record_limit":64,"records":[{"stage":"worker-activation","state":"started","elapsed_ns":0,"remaining_budget_ns":2000000000},{"stage":"worker-activation","state":"` + ending + `","elapsed_ns":2,"duration_ns":2` + contextStop + `},{"stage":"caller-join","state":"started","elapsed_ns":3},{"stage":"caller-join","state":"completed","elapsed_ns":4,"duration_ns":1}]}`))
			observation, err := readConnectionObservation(t.Context(), socket)
			if err != nil || observation.State != "joined" || observation.Outcome != ending || observation.Association != "selected-owner-socket; command-run-association-unproven" || len(observation.Missing) == 0 {
				t.Fatalf("terminal snapshot: %+v %v", observation, err)
			}
			if len(observation.Records) != 4 || observation.Records[0].Budget == nil || *observation.Records[0].Budget != int64(2*time.Second) || observation.Records[1].ContextStop != expectedStop {
				t.Fatal("budget or context stop lost")
			}
			if err := connectionCommand([]string{"-socket", socket, "-json"}); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(private, "reader.json")
			if err := snapshotCommand([]string{"-socket", socket, "-kind", "connection", "-out", out}); err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			var saved connectionObservation
			if err := json.Unmarshal(body, &saved); err != nil || !reflect.DeepEqual(saved, observation) {
				t.Fatal("CLI snapshot differs from live projection")
			}
			info, err := os.Stat(out)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("snapshot is not owner private")
			}
			if err := snapshotCommand([]string{"-socket", socket, "-kind", "connection", "-out", out}); err == nil {
				t.Fatal("snapshot overwrote existing evidence")
			}
			response := httptest.NewRecorder()
			captureViewHandler(reportFixture(t, 2), "", socket).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8090/connection", nil))
			var panel connectionObservation
			if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(response.Body.Bytes(), &panel) != nil || !reflect.DeepEqual(panel, observation) {
				t.Fatal("panel differs from CLI projection")
			}
			stopped, stop := context.WithCancel(t.Context())
			stop()
			if _, err := readConnectionObservation(stopped, socket); err == nil {
				t.Fatal("consumer ignored canceled request")
			}
			closeSocket()
			unavailable := httptest.NewRecorder()
			captureViewHandler(reportFixture(t, 2), "", socket).ServeHTTP(unavailable, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8090/connection", nil))
			if unavailable.Code != http.StatusServiceUnavailable || strings.Contains(unavailable.Body.String(), socket) {
				t.Fatal("closed fixture presented as live or disclosed socket path")
			}
		})
	}
}

func serveReaderFixture(t *testing.T, socket string, snapshot func() []byte) func() {
	t.Helper()
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(socket, 0600); err != nil {
		listener.Close()
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /connection", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write(snapshot()); err != nil {
			t.Error(err)
		}
	})
	server := &http.Server{Handler: mux}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	closeSocket := sync.OnceFunc(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
		if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	})
	t.Cleanup(closeSocket)
	return closeSocket
}

func TestSavedCommandProjectionCannotInventReadinessOrHideFailure(t *testing.T) {
	base := event{ObservedAt: time.Now(), Schema: "ardents-command-report-v1", Kind: "node.join", Owner: "node", Phase: "retiring", Outcome: "completion-unavailable", Failure: "completion-unavailable"}
	if !safeReportEvent(base) {
		t.Fatal("safe unavailable completion refused")
	}
	for _, mutate := range []func(*event){
		func(e *event) { e.Phase = "listening" },
		func(e *event) { e.Outcome = "PRIVATE" },
		func(e *event) { e.Failure = "" },
		func(e *event) { e.Owner = "source" },
		func(e *event) { e.At = "2030-01-01T00:00:00Z" },
		func(e *event) { e.Resource = map[string]float64{"fds": 99} },
	} {
		e := base
		mutate(&e)
		if safeReportEvent(e) {
			t.Fatalf("invalid saved report admitted: %+v", e)
		}
	}
	dir := reportFixture(t, 1)
	reportRow(t, dir, "events.ndjson", base)
	root, err := openEvidenceRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	report := runReport{Finished: true, Complete: true}
	readReportEvents(root, &report, map[string]uint64{"node.join": 1})
	if report.FirstObserved == nil || report.FirstObserved.Owner != "node" || report.FirstObserved.Phase != "retiring" || report.FirstObserved.Category != "completion-unavailable" {
		t.Fatalf("current refusal not reported: %+v", report)
	}
}

func TestAssistantDurationComparisonPresence(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name     string
		finish   time.Time
		want     string
		status   string
		complete bool
	}{
		{"failed", now, "0", "command-failed", true},
		{"instant", now.Add(-10 * time.Second), "-10", "command-failed", true},
		{"live", time.Time{}, "null", "collecting", true},
		{"reversed", now.Add(-11 * time.Second), "null", "unavailable", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := reportFixture(t, 7)
			path := filepath.Join(dir, "summary.json")
			if tc.name == "live" {
				if err := os.Rename(path, filepath.Join(dir, "live.json")); err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(dir, "live.json")
			}
			data, err := json.Marshal(summary{Started: now.Add(-10 * time.Second), Finished: tc.finish, ExitCode: 7, Counts: map[string]uint64{}, Peak: map[string]float64{}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			r := buildAssistantReport(dir, reportFixture(t, 0), now)
			b, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(b, []byte(`"duration_difference_seconds":`+tc.want+`}`)) || r.Run.Status != tc.status || r.Run.Complete != tc.complete {
				t.Fatalf("%s", b)
			}
			var out bytes.Buffer
			if err := writeAssistantText(&out, r); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), "duration=—") != (tc.want == "null") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestAssistantRSSComparisonPresence(t *testing.T) {
	current := reportFixture(t, 0)
	reportRow(t, current, "samples.ndjson", processSample{At: time.Now(), RSSBytes: 2048})
	for _, tc := range []struct {
		name               string
		fields             map[string]any
		observed, complete bool
	}{
		{"absent", nil, false, true}, {"null", map[string]any{"rss_bytes": nil}, false, true},
		{"invalid", map[string]any{"rss_bytes": -1}, false, false},
		{"unavailable", map[string]any{"rss_bytes": 128, "unavailable": []string{"rss_bytes"}}, false, true},
		{"zero", map[string]any{"rss_bytes": 0, "unavailable": []string{"some_process_fds"}}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := reportFixture(t, 0)
			row := map[string]any{"at": time.Now(), "container_cgroup": map[string]int{"memory.current": 7}}
			for k, v := range tc.fields {
				row[k] = v
			}
			reportRow(t, dir, "samples.ndjson", row)
			c := buildAssistantReport(current, dir, time.Now()).Comparison
			_, peak := c.Other.ResourceFacts["process-group-rss-peak"]
			change, compared := c.ResourceChanges["process-group-rss-peak"]
			if peak != tc.observed || compared != tc.observed || compared && (change.Before != 0 || change.After != 2048) || c.Other.ResourceFacts["memory.current"] != 7 || c.Other.Complete != tc.complete {
				t.Fatalf("%+v", c)
			}
		})
	}
}
