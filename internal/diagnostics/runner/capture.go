//go:build linux

package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
)

const logLimit = 16 << 20
const recordLimit = 4 << 20
const lineLimit = 16 << 10

type captureWrite func(*os.File, []byte) (int, error)

type boundedFile struct {
	write                   captureWrite
	file                    *os.File
	limit, written, dropped int64
	failure                 error
}

func (f *boundedFile) Write(body []byte) (int, error) {
	total := len(body)
	remaining := max(0, f.limit-f.written)
	if int64(len(body)) > remaining {
		body = body[:remaining]
	}
	written := 0
	if len(body) > 0 && f.failure == nil {
		n, err := f.write(f.file, body)
		written = n
		f.written += int64(n)
		if err != nil {
			f.failure = err
		} else if n != len(body) {
			f.failure = io.ErrShortWrite
		}
	}
	// Every consumed byte that did not reach the sink is lost, including a
	// partial write and data drained after a retained failure. Count once.
	f.dropped += int64(total - written)
	return total, nil // Drain even after saturation or sink failure; report it in summary.
}
func (f *boundedFile) Close() error {
	if f.file == nil {
		return f.failure
	}
	f.failure = errors.Join(f.failure, f.file.Close())
	f.file = nil
	return f.failure
}
func openBounded(dir, name string, limit int64) (*boundedFile, error) {
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	return &boundedFile{write: (*os.File).Write, file: f, limit: limit}, nil
}

type event struct {
	Measurements      *runtimeevent.MeasurementSnapshot `json:"measurements,omitempty"`
	ObservedAt        time.Time                         `json:"observed_at"`
	At                string                            `json:"at,omitempty"`
	Schema            string                            `json:"schema"`
	Kind              string                            `json:"kind"`
	Owner             string                            `json:"owner,omitempty"`
	Phase             string                            `json:"phase,omitempty"`
	Delivery          string                            `json:"delivery,omitempty"`
	Outcome           string                            `json:"outcome,omitempty"`
	State             string                            `json:"state,omitempty"`
	Carrier           string                            `json:"carrier,omitempty"`
	Failure           string                            `json:"failure,omitempty"`
	UnknownCategories uint64                            `json:"unknown_categories,omitempty"`
	Resource          map[string]float64                `json:"resource,omitempty"`
	Hosting           map[string]float64                `json:"hosting,omitempty"`
}

type summary struct {
	Started            time.Time          `json:"started"`
	Finished           time.Time          `json:"finished,omitempty"`
	ExitCode           int                `json:"exit_code"`
	TimedOut           bool               `json:"timed_out"`
	Interrupted        bool               `json:"interrupted"`
	SourceChanged      bool               `json:"source_tree_changed"`
	CaptureIncomplete  bool               `json:"capture_incomplete"`
	StdoutBytes        int64              `json:"stdout_bytes"`
	StderrBytes        int64              `json:"stderr_bytes"`
	RawDroppedBytes    int64              `json:"raw_dropped_bytes"`
	EventDroppedBytes  int64              `json:"event_dropped_bytes"`
	SampleDroppedBytes int64              `json:"sample_dropped_bytes"`
	UnknownCategories  uint64             `json:"unknown_categories"`
	InvalidLines       uint64             `json:"invalid_lines"`
	UnrecognizedLines  uint64             `json:"unrecognized_lines"`
	OversizedLines     uint64             `json:"oversized_lines"`
	SampleFailures     uint64             `json:"sample_failures"`
	Samples            uint64             `json:"samples"`
	Counts             map[string]uint64  `json:"counts"`
	LastResource       *event             `json:"last_resource,omitempty"`
	LastEvents         []event            `json:"last_events"`
	Peak               map[string]float64 `json:"peak"`
}

type projection struct {
	mu      sync.Mutex
	summary summary
	events  *boundedFile
}

var resourceFields = runtimeevent.ResourceNames()
var hostingFields = runtimeevent.HostingNames()

func selected(value any, allowed string) string {
	text, _ := value.(string)
	for _, item := range strings.Fields(allowed) {
		if text == item {
			return text
		}
	}
	return ""
}

func project(body []byte) (event, string) {
	// A supervised command and go test also emit ordinary console text. Only
	// object-shaped input declares a possible event record; JSON field validation
	// belongs to the shared decoder.
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '{' {
		return event{}, "unknown"
	}
	record, present, err := runtimeevent.Decode(body)
	if err != nil {
		return event{}, "invalid"
	}
	if !present {
		return event{}, "unknown"
	}
	e := event{ObservedAt: time.Now().UTC(), Schema: record.Schema, Kind: record.Kind, Phase: record.Phase, Outcome: record.Outcome, Delivery: record.Delivery,
		Measurements: record.Measurements, Resource: record.Resource, Hosting: record.Hosting, UnknownCategories: record.UnknownCategories}
	if !record.At.IsZero() {
		e.At = record.At.UTC().Format(time.RFC3339Nano)
	}
	if runtimeevent.KnownState(record.State) {
		e.State = record.State
	}
	if runtimeevent.KnownCarrier(record.Carrier) {
		e.Carrier = record.Carrier
	}
	if command, ok := runtimeevent.ClassifyCommand(record.Kind, record.Phase, record.Outcome); ok && record.Schema == runtimeevent.CommandReportSchema {
		e.Owner, e.Failure = command.Owner, command.Failure
	}
	if record.Schema != runtimeevent.NodeSchema && record.Reason != "" {
		if runtimeevent.KnownFailure(record.Schema, record.Reason) {
			e.Failure = record.Reason
		} else {
			e.Failure = runtimeevent.Unclassified
		}
	}
	return e, ""
}
func (p *projection) line(body []byte) {
	e, reason := project(body)
	p.mu.Lock()
	defer p.mu.Unlock()
	if reason == "invalid" {
		p.summary.InvalidLines++
		p.summary.CaptureIncomplete = true
		return
	}
	if reason != "" {
		p.summary.UnrecognizedLines++
		return
	}
	p.summary.Counts[e.Kind]++
	p.summary.UnknownCategories += e.UnknownCategories
	p.summary.CaptureIncomplete = p.summary.CaptureIncomplete || e.UnknownCategories > 0
	if e.Kind == runtimeevent.ResourceSample {
		p.summary.LastResource = &e
	} else {
		p.summary.LastEvents = append(p.summary.LastEvents, e)
		if len(p.summary.LastEvents) > 256 {
			p.summary.LastEvents = p.summary.LastEvents[1:]
		}
	}
	raw, err := json.Marshal(e)
	if err == nil {
		p.events.Write(append(raw, '\n'))
		p.summary.EventDroppedBytes = p.events.dropped
		p.summary.CaptureIncomplete = p.summary.CaptureIncomplete || p.events.dropped > 0 || p.events.failure != nil
	}
	for key, value := range e.Resource {
		if value > p.summary.Peak[key] {
			p.summary.Peak[key] = value
		}
	}
}
func drain(reader io.Reader, raw *boundedFile, p *projection, stdout bool) error {
	lines := make(testLines)
	defer lines.finishAll(p)
	buffer := bufio.NewReaderSize(reader, lineLimit)
	line := make([]byte, 0, lineLimit)
	oversized := false
	for {
		fragment, err := buffer.ReadSlice('\n')
		if raw != nil {
			before := raw.dropped
			raw.Write(fragment)
			p.mu.Lock()
			p.summary.RawDroppedBytes += raw.dropped - before
			p.summary.CaptureIncomplete = p.summary.CaptureIncomplete || raw.failure != nil || raw.dropped > 0
			p.mu.Unlock()
		}
		p.mu.Lock()
		if stdout {
			p.summary.StdoutBytes += int64(len(fragment))
		} else {
			p.summary.StderrBytes += int64(len(fragment))
		}
		p.mu.Unlock()
		if len(line)+len(fragment) > lineLimit {
			oversized = true
			line = line[:0]
		}
		if !oversized {
			line = append(line, fragment...)
		}
		if err != bufio.ErrBufferFull {
			if oversized {
				lines.finishAll(p)
				p.oversized()
			} else if len(bytes.TrimSpace(line)) > 0 {
				lines.accept(p, bytes.TrimSpace(line))
			}
			line = line[:0]
			oversized = false
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil && err != bufio.ErrBufferFull {
			return err
		}
	}
}

func supervise(dir, source string, command []string, timeout time.Duration, raw bool, conditions reportConditions) error {
	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return capture(signalCtx, dir, source, command, timeout, raw, conditions, (*os.File).Write)
}

func capture(parent context.Context, dir, source string, command []string, timeout time.Duration, raw bool, conditions reportConditions, write captureWrite) (outcome error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	p := &projection{summary: summary{Started: time.Now().UTC(), ExitCode: -1, Counts: map[string]uint64{}, Peak: map[string]float64{}}}
	terminalWritten := false
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	defer func() {
		if !terminalWritten {
			p.summary.Finished = time.Now().UTC()
			p.summary.CaptureIncomplete = true
			p.summary.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
			p.summary.Interrupted = ctx.Err() != nil && !p.summary.TimedOut
			outcome = errors.Join(outcome, writeJSON(filepath.Join(dir, "summary.json"), p.summary))
		}
	}()
	info := map[string]any{"mode": conditions.Mode, "race": conditions.Race, "profiling": conditions.Profiling, "schema": "ardents-local-diagnostics-v1", "started": p.summary.Started, "timeout": timeout.String(), "raw": raw, "command": filepath.Base(command[0]), "arguments_retained": raw, "source_sha": sourceRevision(ctx, source), "source_tree_sha256": sourceDiffDigest(ctx, source), "go": query(ctx, source, "go", "version"), "image": os.Getenv("ARDENTS_DIAGNOSTIC_IMAGE"), "scope": "local development; process-group samples and network-namespace counters, not installed qualification"}
	if inventory, err := os.ReadFile("/opt/ardents-diagnostics/inventory.txt"); err == nil && len(inventory) <= 1<<20 {
		if err := os.WriteFile(filepath.Join(dir, "tools.txt"), inventory, 0600); err != nil {
			return err
		}
	}
	if err := writeJSON(filepath.Join(dir, "manifest.json"), info); err != nil {
		return err
	}
	if info["source_tree_sha256"] == "unavailable" {
		return errors.Join(ctx.Err(), errors.New("source inventory unavailable"))
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if raw {
		if err := writeJSON(filepath.Join(dir, "command.json"), command); err != nil {
			return err
		}
	}
	events, err := openBounded(dir, "events.ndjson", recordLimit)
	if err != nil {
		return err
	}
	defer func() { outcome = errors.Join(outcome, events.Close()) }()
	samples, err := openBounded(dir, "samples.ndjson", recordLimit)
	if err != nil {
		return err
	}
	defer func() { outcome = errors.Join(outcome, samples.Close()) }()
	events.write, samples.write = write, write
	p.events = events
	var stdoutRaw, stderrRaw *boundedFile
	if raw {
		stdoutRaw, err = openBounded(dir, "stdout.log", logLimit)
		if err != nil {
			return err
		}
		defer func() { outcome = errors.Join(outcome, stdoutRaw.Close()) }()
		stderrRaw, err = openBounded(dir, "stderr.log", logLimit)
		if err != nil {
			return err
		}
		defer func() { outcome = errors.Join(outcome, stderrRaw.Close()) }()
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = source
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return err
	}
	defer stdoutR.Close()
	defer stdoutW.Close()
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		return err
	}
	defer stderrR.Close()
	defer stderrW.Close()
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW
	startErr := ctx.Err()
	if startErr == nil {
		startErr = cmd.Start()
	}
	stdoutW.Close()
	stderrW.Close()
	if startErr != nil {
		p.summary.Finished = time.Now().UTC()
		p.summary.CaptureIncomplete = true
		terminalWritten = true
		return errors.Join(startErr, writeJSON(filepath.Join(dir, "summary.json"), p.summary))
	}
	drains := make(chan error, 2)
	go func() { drains <- drain(stdoutR, stdoutRaw, p, true) }()
	go func() { drains <- drain(stderrR, stderrRaw, p, false) }()
	// Keep the group leader waitable until all group signals and observations
	// are over. Neither the stop path nor its grace timer touches the projection.
	observe, stop := context.WithCancel(ctx)
	collected := make(chan error, 1)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		collected <- p.collectSamples(observe, dir, cmd.Process.Pid, samples, write, tick.C, os.ReadFile)
	}()
	stopErr := stopGroup(ctx, cmd.Process.Pid, stop)
	collectionErr := <-collected
	commandErr := cmd.Wait()
	var drainErr error
	for range 2 {
		select {
		case err := <-drains:
			drainErr = errors.Join(drainErr, err)
		case <-time.After(3 * time.Second):
			stdoutR.Close()
			stderrR.Close()
			drainErr = errors.Join(drainErr, errors.New("output drain timed out"))
			err := <-drains
			drainErr = errors.Join(drainErr, err)
		}
	}
	if ctx.Err() == nil {
		finalHash := sourceDiffDigest(ctx, source)
		p.summary.SourceChanged = finalHash == "unavailable" || finalHash != info["source_tree_sha256"]
		p.summary.CaptureIncomplete = p.summary.CaptureIncomplete || p.summary.SourceChanged
	}
	if ctx.Err() != nil {
		p.summary.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
		p.summary.Interrupted = !p.summary.TimedOut
	}
	p.summary.Finished = time.Now().UTC()
	if cmd.ProcessState != nil {
		p.summary.ExitCode = cmd.ProcessState.ExitCode()
	} else {
		p.summary.CaptureIncomplete = true
	}
	if stdoutRaw != nil {
		p.summary.RawDroppedBytes = stdoutRaw.dropped + stderrRaw.dropped
	}
	p.summary.EventDroppedBytes = events.dropped
	p.summary.SampleDroppedBytes = samples.dropped
	p.summary.CaptureIncomplete = p.summary.CaptureIncomplete || drainErr != nil || events.failure != nil || samples.failure != nil || p.summary.RawDroppedBytes > 0 || events.dropped > 0 || samples.dropped > 0 || p.summary.OversizedLines > 0 || p.summary.SampleFailures > 0
	if stdoutRaw != nil {
		p.summary.CaptureIncomplete = p.summary.CaptureIncomplete || stdoutRaw.failure != nil || stderrRaw.failure != nil
	}
	closeErr := errors.Join(events.Close(), samples.Close())
	if stdoutRaw != nil {
		closeErr = errors.Join(closeErr, stdoutRaw.Close(), stderrRaw.Close())
	}
	captureErr := errors.Join(stopErr, collectionErr, closeErr)
	p.summary.CaptureIncomplete = p.summary.CaptureIncomplete || captureErr != nil
	terminalWritten = true
	summaryErr := errors.Join(captureErr, writeJSON(filepath.Join(dir, "summary.json"), p.summary))
	fmt.Printf("evidence: %s; exit=%d timeout=%t incomplete=%t\n", dir, p.summary.ExitCode, p.summary.TimedOut, p.summary.CaptureIncomplete)
	if p.summary.TimedOut || p.summary.Interrupted || p.summary.CaptureIncomplete {
		return errors.Join(commandErr, drainErr, summaryErr, errors.New("diagnostic run failed, interrupted, or incomplete"))
	}
	return errors.Join(commandErr, drainErr, summaryErr)
}

// Observe exit without reaping. Linux accepts a null siginfo pointer for
// waitid. WNOWAIT keeps the leader PID (and thus the group ID) reserved
// until the sole cmd.Wait in capture, even if every descendant has exited.
func observeExit(pid int) error {
	const pPID = 1
	for {
		_, _, errno := syscall.Syscall6(syscall.SYS_WAITID, pPID, uintptr(pid), 0, syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		switch errno {
		case syscall.EINTR:
			continue
		case 0:
			return nil
		default:
			return errno
		}
	}
}

func stopGroup(ctx context.Context, pid int, stopSampling context.CancelFunc) error {
	exited := make(chan error, 1)
	go func() {
		err := observeExit(pid)
		// Close admission before publishing exit, independently of group cleanup.
		stopSampling()
		exited <- err
	}()
	var termErr, exitErr error
	select {
	case exitErr = <-exited:
	case <-ctx.Done():
		termErr = signalGroup(pid, syscall.SIGTERM)
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		select {
		case exitErr = <-exited:
		case <-timer.C:
			killErr := signalGroup(pid, syscall.SIGKILL)
			return errors.Join(termErr, killErr, <-exited)
		}
	}
	// With no waitable child the number is no longer ours. Otherwise remove
	// any descendants still holding output pipes, including on normal exit.
	if errors.Is(exitErr, syscall.ECHILD) {
		return errors.Join(termErr, exitErr)
	}
	return errors.Join(termErr, exitErr, signalGroup(pid, syscall.SIGKILL))
}

func signalGroup(pid int, sig syscall.Signal) error {
	err := syscall.Kill(-pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func (p *projection) collectSamples(ctx context.Context, dir string, group int, samples *boundedFile, write captureWrite, ticks <-chan time.Time, readFile func(string) ([]byte, error)) error {
	var liveErr, groupErr error
	for {
		select {
		case <-ctx.Done():
			return errors.Join(liveErr, groupErr)
		case at := <-ticks:
			if ctx.Err() != nil {
				return errors.Join(liveErr, groupErr)
			}
			if err := p.snapshot(dir, write); err != nil {
				if liveErr == nil {
					liveErr = err
				}
				p.mu.Lock()
				p.summary.CaptureIncomplete = true
				p.mu.Unlock()
			}
			if ctx.Err() != nil {
				return errors.Join(liveErr, groupErr)
			}
			// The preceding check admits this scan. Keep its result even if
			// cancellation arrives during a read or while waiting for the lock.
			sample, sampleErr := sampleGroup(group, at, readFile)
			if sampleErr == nil && sample.Processes == 0 {
				continue
			}
			p.mu.Lock()
			if sampleErr != nil {
				if groupErr == nil {
					groupErr = sampleErr
				}
				p.summary.SampleFailures++
			} else {
				p.summary.Samples++
			}
			p.mu.Unlock()
			if sampleErr == nil {
				body, _ := json.Marshal(sample)
				samples.Write(append(body, '\n'))
				p.mu.Lock()
				p.summary.SampleDroppedBytes = samples.dropped
				p.summary.CaptureIncomplete = p.summary.CaptureIncomplete || samples.dropped > 0 || samples.failure != nil
				p.mu.Unlock()
			}
		}
	}
}

func query(parent context.Context, dir, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	body, err := cmd.Output()
	if err != nil {
		return "unavailable"
	}
	return strings.TrimSpace(string(body))
}

type processSample struct {
	At          time.Time          `json:"at"`
	Processes   uint64             `json:"processes"`
	RSSBytes    uint64             `json:"rss_bytes"`
	Threads     uint64             `json:"threads"`
	FDs         uint64             `json:"fds"`
	CPUJiffies  uint64             `json:"cpu_jiffies"`
	Network     map[string]uint64  `json:"network_namespace"`
	Cgroup      map[string]uint64  `json:"container_cgroup,omitempty"`
	Pressure    map[string]float64 `json:"container_pressure_avg10,omitempty"`
	Unavailable []string           `json:"unavailable,omitempty"`
}

type sampleDirectory interface {
	Readdirnames(int) ([]string, error)
	Close() error
}

type openSampleDirectory func(string) (sampleDirectory, error)

func (open openSampleDirectory) walk(path string, visit func(string) error) error {
	dir, err := open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		names, err := dir.Readdirnames(128)
		for _, name := range names {
			if err := visit(name); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func sampleGroup(group int, at time.Time, readFile func(string) ([]byte, error)) (processSample, error) {
	return sampleGroupFrom(group, at, readFile, func(path string) (sampleDirectory, error) { return os.Open(path) })
}

func sampleGroupFrom(group int, at time.Time, readFile func(string) ([]byte, error), open openSampleDirectory) (processSample, error) {
	s := processSample{At: at.UTC(), Network: map[string]uint64{}}
	observed := 0
	exitedLeader := false
	err := open.walk("/proc", func(name string) error {
		pid, err := strconv.Atoi(name)
		if err != nil {
			return nil
		}
		root := filepath.Join("/proc", name)
		body, err := readFile(filepath.Join(root, "stat"))
		if err != nil {
			return nil
		}
		end := bytes.LastIndexByte(body, ')')
		if end < 0 {
			return nil
		}
		fields := strings.Fields(string(body[end+1:]))
		if len(fields) < 22 {
			return nil
		}
		pgid, _ := strconv.Atoi(fields[2])
		if pgid != group {
			return nil
		}
		if observed >= 1024 {
			return errors.New("process observation bound exceeded")
		}
		observed++
		if fields[0] == "Z" {
			exitedLeader = exitedLeader || pid == group
			return nil
		}
		s.Processes++
		user, _ := strconv.ParseUint(fields[11], 10, 64)
		system, _ := strconv.ParseUint(fields[12], 10, 64)
		s.CPUJiffies += user + system
		threads, _ := strconv.ParseUint(fields[17], 10, 64)
		s.Threads += threads
		pages, _ := strconv.ParseUint(fields[21], 10, 64)
		s.RSSBytes += pages * uint64(os.Getpagesize())
		// Commit only complete descriptor counts for each process.
		var fds uint64
		err = open.walk(filepath.Join(root, "fd"), func(string) error {
			fds++
			return nil
		})
		if err == nil {
			s.FDs += fds
		} else if len(s.Unavailable) == 0 {
			s.Unavailable = append(s.Unavailable, "some_process_fds")
		}
		return nil
	})
	if err != nil {
		return s, err
	}
	// WNOWAIT pins the leader. Only positive evidence of its exit and
	// no live observation can end a scan without a sample or a failure.
	if s.Processes == 0 && exitedLeader {
		return s, nil
	}
	if s.Processes == 0 {
		return s, errors.New("process group unavailable at sample")
	}
	snmp, err := readFile("/proc/net/snmp")
	if err != nil {
		return s, err
	}
	lines := strings.Split(strings.TrimSpace(string(snmp)), "\n")
	for i := 0; i+1 < len(lines); i += 2 {
		keys := strings.Fields(lines[i])
		values := strings.Fields(lines[i+1])
		if len(keys) != len(values) {
			continue
		}
		for j := 1; j < len(keys); j++ {
			key := keys[0] + keys[j]
			if selected(key, "Tcp:RetransSegs Tcp:InErrs Tcp:OutRsts Tcp:CurrEstab Udp:InErrors Udp:RcvbufErrors Udp:SndbufErrors") != "" {
				s.Network[key], _ = strconv.ParseUint(values[j], 10, 64)
			}
		}
	}
	s.Cgroup = map[string]uint64{}
	s.Pressure = map[string]float64{}
	for _, name := range []string{"memory.current", "memory.max", "pids.current", "pids.max"} {
		body, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", name))
		if err != nil {
			s.Unavailable = append(s.Unavailable, name)
			continue
		}
		value, err := strconv.ParseUint(strings.TrimSpace(string(body)), 10, 64)
		if err == nil {
			s.Cgroup[name] = value
		} else {
			s.Unavailable = append(s.Unavailable, name)
		}
	}
	for _, name := range []string{"cpu.stat", "memory.events"} {
		body, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", name))
		if err != nil {
			s.Unavailable = append(s.Unavailable, name)
			continue
		}
		for _, line := range strings.Split(string(body), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 2 {
				continue
			}
			if selected(fields[0], "usage_usec throttled_usec nr_throttled high max oom oom_kill") != "" {
				value, err := strconv.ParseUint(fields[1], 10, 64)
				if err == nil {
					s.Cgroup[name+":"+fields[0]] = value
				}
			}
		}
	}
	for _, name := range []string{"cpu", "memory", "io"} {
		body, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", name+".pressure"))
		if err != nil {
			s.Unavailable = append(s.Unavailable, name+".pressure")
			continue
		}
		fields := strings.Fields(strings.SplitN(string(body), "\n", 2)[0])
		for _, field := range fields {
			if strings.HasPrefix(field, "avg10=") {
				value, err := strconv.ParseFloat(strings.TrimPrefix(field, "avg10="), 64)
				if err == nil && value >= 0 && !math.IsInf(value, 0) && !math.IsNaN(value) {
					s.Pressure[name] = value
				}
			}
		}
	}
	return s, nil
}

func sourceRevision(ctx context.Context, source string) string {
	revision := os.Getenv("ARDENTS_DIAGNOSTIC_SOURCE_SHA")
	if len(revision) == 40 && strings.IndexFunc(revision, func(c rune) bool { return !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') }) < 0 {
		return revision
	}
	return query(ctx, source, "git", "rev-parse", "HEAD")
}
