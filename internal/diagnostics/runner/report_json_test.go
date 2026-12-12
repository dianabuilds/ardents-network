//go:build linux

package runner

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReportJSONStructure(t *testing.T) {
	for _, pair := range [][2]string{{"[", "]"}, {`{"x":`, "}"}} {
		for _, depth := range []int{32, 33} {
			body := strings.Repeat(pair[0], depth) + "0" + strings.Repeat(pair[1], depth)
			if validJSONRecord([]byte(body)) != (depth == 32) {
				t.Errorf("unexpected result at depth %d for %s", depth, pair[0])
			}
		}
	}
	for _, body := range []string{
		`[{"x":1},{"X":2}]`, `{"\u0041":"é"}`, `18446744073709551615`, `1.7976931348623157e308`, "null \n",
	} {
		if !validJSONRecord([]byte(body)) {
			t.Errorf("rejected %q", body)
		}
	}
	for _, body := range []string{
		`{"a":[{"x":1,"x":2}]}`, `[{"id":1,"ID":2}]`, `{"id":1,"\u0049d":2}`,
		`{"é":0}`, `{"\u212a":0}`, `[1e309]`, `1e`, `{} []`, `{}x`, `[{"x":1}`, `{"x":1,}`, "",
	} {
		if validJSONRecord([]byte(body)) {
			t.Errorf("accepted %q", body)
		}
	}
}

func TestReportJSONFileBounds(t *testing.T) {
	dir := reportFixture(t, 0)
	for _, tc := range []struct {
		name  string
		limit int
		gap   string
	}{
		{"manifest.json", lineLimit, "manifest-unavailable-or-invalid"},
		{"summary.json", recordLimit, "summary-unavailable-or-invalid"},
	} {
		path := filepath.Join(dir, tc.name)
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		body := append(original, bytes.Repeat([]byte(" "), tc.limit-len(original))...)
		for _, extra := range []int{0, 1} {
			if err := os.WriteFile(path, append(body, bytes.Repeat([]byte(" "), extra)...), 0600); err != nil {
				t.Fatal(err)
			}
			r := assessRun(dir, time.Now())
			if r.Complete != (extra == 0) || slices.Contains(r.Gaps, tc.gap) != (extra == 1) {
				t.Fatalf("%s +%d: %v", tc.name, extra, r.Gaps)
			}
		}
		if err := os.WriteFile(path, original, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if validJSONRecord(append([]byte("0"), bytes.Repeat([]byte(" "), recordLimit)...)) {
		t.Fatal("oversized record")
	}
}

func TestReportJSONSampleBounds(t *testing.T) {
	dir := reportFixture(t, 0)
	reportRow(t, dir, "samples.ndjson", processSample{At: time.Now()})
	const sample = `{"at":"2026-01-01T00:00:00Z","rss_bytes":18446744073709551615}`
	line := sample + strings.Repeat(" ", lineLimit-len(sample)-1)
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"exact", line + "\n", true},
		{"over", line + " \n", false},
		{"missing LF", sample, false},
		{"overflow", strings.Replace(sample, "615", "616", 1) + "\n", false},
		{"nested alias", strings.TrimSuffix(sample, "}") + `,"extra":[{"x":1,"X":2}]}` + "\n", false},
	} {
		if err := os.WriteFile(filepath.Join(dir, "samples.ndjson"), []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		r := assessRun(dir, time.Now())
		_, err := safeSamplesForPanel(dir)
		if r.Complete != tc.valid || (err == nil) != tc.valid || slices.Contains(r.Gaps, "resource-samples-invalid-or-truncated") == tc.valid {
			t.Errorf("%s: %v, panel %v", tc.name, r.Gaps, err)
		}
		if tc.valid && r.ResourceFacts["process-group-rss-peak"] != ^uint64(0) {
			t.Error("lost peak")
		}
	}
}
