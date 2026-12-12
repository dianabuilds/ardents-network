//go:build linux

package runner

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func BenchmarkReportSampleHistory(b *testing.B) {
	const row = `{"at":"2026-01-01T00:00:00Z","rss_bytes":123456,"container_cgroup":{"memory.current":123,"pids.current":4},"container_pressure_avg10":{"cpu":1.25}}`
	line := append(append([]byte(row), bytes.Repeat([]byte(" "), 255-len(row))...), '\n')
	body := bytes.Repeat(line, recordLimit/len(line))
	dir := b.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "samples.ndjson"), body, 0600); err != nil {
		b.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer root.Close()
	cpu := func() int64 {
		var usage syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
			b.Fatal(err)
		}
		return usage.Utime.Nano() + usage.Stime.Nano()
	}
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	start := cpu()
	for b.Loop() {
		r := runReport{Complete: true, Finished: true, ResourceFacts: map[string]uint64{}, PressurePeaks: map[string]float64{}}
		readReportSamples(root, &r, uint64(len(body)/len(line)))
		if !r.Complete || r.ResourceFacts["process-group-rss-peak"] != 123456 {
			b.Fatal(r.Gaps)
		}
	}
	b.ReportMetric(float64(cpu()-start)/float64(b.N), "cpu-ns/op")
}
