//go:build linux

package runner

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
)

// Reports are fixed-category projections of private evidence. Both CLI and HTTP
// call assessRun; neither adapter interprets errors or executes suggestions.
type runReport struct {
	UnobservedInstruments []string                           `json:"unobserved_instruments,omitempty"`
	DomainMeasurements    *runtimeevent.MeasurementSnapshot  `json:"domain_measurements,omitempty"`
	DomainSeries          []runtimeevent.MeasurementSnapshot `json:"domain_series,omitempty"`
	Status                string                             `json:"status"`
	Complete              bool                               `json:"complete"`
	Finished              bool                               `json:"finished"`
	ExitCode              int                                `json:"exit_code"`
	TimedOut              bool                               `json:"timed_out"`
	Interrupted           bool                               `json:"interrupted"`
	SourceChanged         bool                               `json:"source_changed"`
	DurationSeconds       *float64                           `json:"duration_seconds"`
	Conditions            reportConditions                   `json:"conditions"`
	FirstObserved         *reportFailure                     `json:"first_observed_failure,omitempty"`
	Failures              []reportFailure                    `json:"failures"`
	ResourceFacts         map[string]uint64                  `json:"resource_facts"`
	PressurePeaks         map[string]float64                 `json:"container_pressure_peaks"`
	Gaps                  []string                           `json:"gaps"`
	GapDescriptions       map[string]string                  `json:"gap_descriptions"`
	NextChecks            []reportCheck                      `json:"next_checks"`
}
type reportConditions struct {
	Source        string  `json:"source_revision,omitempty"`
	Tree          string  `json:"source_tree,omitempty"`
	Image         string  `json:"image,omitempty"`
	Go            string  `json:"go,omitempty"`
	BudgetSeconds float64 `json:"budget_seconds,omitempty"`
	// Old arbitrary commands omit declaration rather than guessing their workload.
	Mode      string            `json:"mode,omitempty"`
	Race      *bool             `json:"race,omitempty"`
	Profiling *bool             `json:"profiling,omitempty"`
	Tools     map[string]string `json:"tools,omitempty"`
}
type reportFailure struct {
	Owner      string    `json:"owner"`
	Kind       string    `json:"kind"`
	State      string    `json:"state,omitempty"`
	Phase      string    `json:"phase,omitempty"`
	Outcome    string    `json:"outcome,omitempty"`
	Category   string    `json:"category,omitempty"`
	ObservedAt time.Time `json:"observed_at"`
	// Ordinal is local collector order, never a cross-role causal order.
	Record  int        `json:"record"`
	OwnerAt *time.Time `json:"owner_at,omitempty"`
}
type reportCheck struct {
	ID            string `json:"id"`
	Reason        string `json:"reason"`
	Prerequisites string `json:"prerequisites"`
	Budget        string `json:"budget"`
	Sensitive     bool   `json:"sensitive"`
	Invocation    string `json:"invocation"`
	Expected      string `json:"expected"`
}
type assistantReport struct {
	Run        runReport         `json:"run"`
	Comparison *reportComparison `json:"comparison,omitempty"`
}
type reportComparison struct {
	Other           runReport                       `json:"other"`
	Conditions      string                          `json:"conditions"`
	Differences     []string                        `json:"differences"`
	ResourceChanges map[string]reportResourceChange `json:"resource_changes"`
	// Display observed wall durations; deliberately no acceleration verdict.
	DurationDifferenceSeconds *float64 `json:"duration_difference_seconds"`
}

type reportResourceChange struct {
	Before uint64 `json:"before"`
	After  uint64 `json:"after"`
}

var hexRevision = regexp.MustCompile(`^[0-9a-f]{40}$`)
var hexTree = regexp.MustCompile(`^[0-9a-f]{64}$`)
var imageDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var goVersion = regexp.MustCompile(`^go version go[0-9]{1,2}\.[0-9]{1,2}(\.[0-9]{1,2})? linux/amd64$`)

func (r *runReport) gap(code string) {
	for _, old := range r.Gaps {
		if old == code {
			return
		}
	}
	r.Gaps = append(r.Gaps, code)
	if r.GapDescriptions == nil {
		r.GapDescriptions = map[string]string{}
	}
	r.GapDescriptions[code] = gapExplanation(code)
}
func openEvidenceRoot(dir string) (*os.Root, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return nil, errors.New("select canonical absolute evidence directory")
	}
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil || canonical != dir {
		return nil, errors.New("evidence directory unavailable or contains symlinks")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errors.New("evidence directory unavailable")
	}
	return root, nil
}

// os.Root confines every named file. NONBLOCK prevents a malicious FIFO from
// blocking admission, NOFOLLOW refuses a replacement symlink, Stat admits only
// regular files, and byte bounds apply even if a file grows after Stat.
func readEvidence(root *os.Root, name string, limit int64) ([]byte, time.Time, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, time.Time{}, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, time.Time{}, errors.Join(errors.New("evidence requires regular file"), err, f.Close())
	}
	if info.Size() > limit {
		return nil, time.Time{}, errors.Join(errors.New("evidence byte limit exceeded"), f.Close())
	}
	body, readErr := io.ReadAll(io.LimitReader(f, limit+1))
	closeErr := f.Close()
	if int64(len(body)) > limit {
		return nil, time.Time{}, errors.New("evidence byte limit exceeded")
	}
	return body, info.ModTime(), errors.Join(readErr, closeErr)
}

// Admit only ASCII object keys and reject case aliases, including nested keys.
// The maintained projections use ASCII keys; Unicode folding in encoding/json
// must not allow a second spelling to silently override validated evidence.
func validJSONRecord(body []byte) bool {
	// This ceiling admits whole summary/live files. Readers enforce smaller
	// file limits and NDJSON scanners bound each line (including its LF).
	if len(body) > recordLimit {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(body))
	if !validJSONValue(d, 0) {
		return false
	}
	_, err := d.Token()
	return errors.Is(err, io.EOF)
}

// depth counts open containers. Scalars are still valid inside level 32.
func validJSONValue(d *json.Decoder, depth int) bool {
	token, err := d.Token()
	if err != nil {
		return false
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return true
	}
	if depth >= 32 || (delimiter != '{' && delimiter != '[') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		if delimiter == '{' {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || strings.IndexFunc(name, func(r rune) bool { return r > 127 }) >= 0 {
				return false
			}
			folded := strings.ToLower(name)
			if seen[folded] {
				return false
			}
			seen[folded] = true
		}
		if !validJSONValue(d, depth+1) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

func assessRun(dir string, now time.Time) runReport {
	return assessSelectedRun(dir, now, nil)
}

func assessSelectedRun(dir string, now time.Time, panel *panelRefresh) (result runReport) {
	root, err := openEvidenceRoot(dir)
	if err != nil {
		return assessRunRoot(nil, now)
	}
	result = assessEvidence(root, now, panel)
	if err := root.Close(); err != nil {
		result.gap("evidence-close-failed")
		result.Complete = false
		result.NextChecks = nextChecks(result)
	}
	return
}

// Assessment uses the supplied root, so a private package and the ordinary
// report share one interpretation without reopening a selected pathname.
func assessRunRoot(root *os.Root, now time.Time) runReport {
	return assessEvidence(root, now, nil)
}

func assessEvidence(root *os.Root, now time.Time, panel *panelRefresh) (result runReport) {
	result.Status = "unavailable"
	result.ExitCode = -1
	result.ResourceFacts = map[string]uint64{}
	result.PressurePeaks = map[string]float64{}
	result.Failures = []reportFailure{}
	result.Gaps = []string{}
	result.NextChecks = []reportCheck{}
	defer func() {
		result.NextChecks = nextChecks(result)
	}()
	if root == nil {
		result.gap("evidence-unavailable")
		return
	}
	// A refused summary stops assessment, but the plot remains independently readable.
	if panel != nil {
		defer func() {
			if result.Status == "unavailable" {
				panel.Plot = readSamplePlot(root, nil, 0)
			}
		}()
	}
	var manifest struct {
		Schema    string `json:"schema"`
		Source    string `json:"source_sha"`
		Tree      string `json:"source_tree_sha256"`
		Image     string `json:"image"`
		Go        string `json:"go"`
		Timeout   string `json:"timeout"`
		Mode      string `json:"mode"`
		Race      *bool  `json:"race"`
		Profiling *bool  `json:"profiling"`
	}
	body, _, err := readEvidence(root, "manifest.json", lineLimit)
	manifestOK := err == nil && validJSONRecord(body) && json.Unmarshal(body, &manifest) == nil && manifest.Schema == "ardents-local-diagnostics-v1"
	if !manifestOK {
		result.gap("manifest-unavailable-or-invalid")
	} else {
		c := &result.Conditions
		if hexRevision.MatchString(manifest.Source) {
			c.Source = manifest.Source
		} else {
			result.gap("source-revision-unavailable")
		}
		if hexTree.MatchString(manifest.Tree) {
			c.Tree = manifest.Tree
		} else {
			result.gap("source-content-unavailable")
		}
		if imageDigest.MatchString(manifest.Image) {
			c.Image = manifest.Image
		} else {
			result.gap("image-unavailable")
		}
		if goVersion.MatchString(manifest.Go) {
			c.Go = manifest.Go
		} else {
			result.gap("compiler-unavailable")
		}
		if d, err := time.ParseDuration(manifest.Timeout); err == nil && d > 0 && d <= 24*time.Hour {
			c.BudgetSeconds = d.Seconds()
		} else {
			result.gap("run-budget-unavailable")
		}
		c.Mode = selected(manifest.Mode, "run test static")
		if c.Mode == "test" {
			c.Race = manifest.Race
			c.Profiling = manifest.Profiling
		}
	}
	// No existing manifest declares full workload/environment identity.
	result.gap("workload-and-environment-not-fully-declared")
	readReportTools(root, &result)
	name := "summary.json"
	body, modified, err := readEvidence(root, name, recordLimit)
	if errors.Is(err, os.ErrNotExist) {
		name = "live.json"
		body, modified, err = readEvidence(root, name, recordLimit)
	}
	var s summary
	var keys map[string]json.RawMessage
	if err != nil || !validJSONRecord(body) || json.Unmarshal(body, &s) != nil {
		result.gap("summary-unavailable-or-invalid")
		return
	}
	if panel != nil {
		if clean, err := safeSummaryForPanel(s); err == nil {
			panel.Summary = &clean
		}
	}
	if json.Unmarshal(body, &keys) != nil {
		result.gap("summary-unavailable-or-invalid")
		return
	}
	for _, field := range strings.Fields("started exit_code timed_out interrupted source_tree_changed capture_incomplete samples counts peak") {
		if raw, ok := keys[field]; !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			result.gap("summary-required-fields-missing")
			return
		}
	}
	if s.Started.IsZero() || s.Started.After(now.Add(time.Minute)) || s.ExitCode < -1 || s.ExitCode > 255 || s.TimedOut && s.Interrupted || s.StdoutBytes < 0 || s.StderrBytes < 0 || s.RawDroppedBytes < 0 || s.EventDroppedBytes < 0 || s.SampleDroppedBytes < 0 {
		result.gap("summary-invalid-values")
		return
	}
	result.Finished = !s.Finished.IsZero()
	if name == "summary.json" && !result.Finished || result.Finished && (s.Finished.Before(s.Started) || s.Finished.Sub(s.Started) > 24*time.Hour+time.Minute || s.Finished.After(now.Add(time.Minute))) {
		result.gap("summary-invalid-lifetime")
		return
	}
	result.Complete = manifestOK && !s.CaptureIncomplete && !s.SourceChanged && s.SampleFailures == 0 && s.OversizedLines == 0 && s.UnknownCategories == 0 && s.RawDroppedBytes == 0 && s.EventDroppedBytes == 0 && s.SampleDroppedBytes == 0
	result.ExitCode = s.ExitCode
	result.TimedOut = s.TimedOut
	result.Interrupted = s.Interrupted
	result.SourceChanged = s.SourceChanged
	if result.Finished {
		result.DurationSeconds = new(s.Finished.Sub(s.Started).Seconds())
		result.Status = "command-completed"
		if s.ExitCode != 0 {
			result.Status = "command-failed"
		}
	} else {
		result.Status = "collecting"
		if now.Sub(modified) > 10*time.Second || modified.After(now.Add(time.Minute)) {
			result.Status = "observation-stale"
			result.Complete = false
			result.gap("live-observation-stale")
		}
	}
	if !result.Complete {
		result.gap("capture-incomplete")
	}
	if s.SourceChanged {
		result.gap("source-changed")
	}
	if s.TimedOut {
		result.Status = "timed-out"
	} else if s.Interrupted {
		result.Status = "interrupted"
	}
	result.gap("current-capability-readiness-not-established")

	readReportEvents(root, &result, s.Counts)
	if result.DomainMeasurements == nil {
		result.gap("stage-durations-queues-credit-token-stock-unavailable")
	} else {
		observed := map[string]bool{}
		for _, v := range result.DomainMeasurements.Values {
			if v.Available {
				observed[v.Name] = true
			}
		}
		for _, id := range runtimeevent.Instruments() {
			spec, _ := id.Spec()
			if !observed[spec.Name] {
				result.UnobservedInstruments = append(result.UnobservedInstruments, spec.Name)
			}
		}
		if len(result.UnobservedInstruments) > 0 {
			result.gap("domain-instruments-unobserved")
		}
	}
	if panel == nil {
		readReportSamples(root, &result, s.Samples)
	} else {
		panel.Plot = readSamplePlot(root, &result, s.Samples)
	}
	if result.FirstObserved == nil {
		result.gap("first-owner-failure-not-observed")
	}
	result.gap("observed-order-is-not-causality")
	if !result.Complete && result.Status == "command-completed" {
		result.Status = "command-completed-with-incomplete-evidence"
	}
	return
}

func readReportEvents(root *os.Root, r *runReport, expected map[string]uint64) {
	body, _, err := readEvidence(root, "events.ndjson", recordLimit)
	if err != nil {
		r.gap("event-history-unavailable")
		r.Complete = false
		return
	}
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 4096), lineLimit)
	record := 0
	seen := map[string]uint64{}
	var previous time.Time
	for scanner.Scan() {
		record++
		if record > 65536 {
			r.gap("event-history-invalid-or-truncated")
			r.Complete = false
			return
		}
		var e event
		row := scanner.Bytes()
		if !validJSONRecord(row) || json.Unmarshal(row, &e) != nil || !safeReportEvent(e) {
			r.gap("event-history-invalid-or-truncated")
			r.Complete = false
			continue
		}
		seen[e.Kind]++
		if e.ObservedAt.After(time.Now().Add(time.Minute)) {
			r.gap("collector-time-order-uncertain")
			r.Complete = false
		}
		if e.ObservedAt.Before(previous) {
			r.gap("collector-time-order-uncertain")
		}
		previous = e.ObservedAt
		if e.Measurements != nil {
			point := *e.Measurements
			if point.Discarded > 0 {
				r.gap("domain-measurement-history-overwritten")
			}
			if point.Delivery == runtimeevent.ExportUnavailable {
				r.gap("telemetry-export-unavailable")
			}
			if r.DomainMeasurements != nil && (point.Started != r.DomainMeasurements.Started || point.At.Before(r.DomainMeasurements.At)) {
				r.gap("domain-measurement-counter-reset-or-order")
			}
			r.DomainMeasurements = &point
			if len(r.DomainSeries) == runtimeevent.MeasurementHistoryLimit {
				r.DomainSeries = r.DomainSeries[1:]
				r.gap("domain-measurement-history-truncated")
			}
			r.DomainSeries = append(r.DomainSeries, point)
		}
		if e.Delivery == runtimeevent.ExportUnavailable {
			r.gap("telemetry-export-unavailable")
		}
		if e.UnknownCategories > 0 || e.Failure == runtimeevent.Unclassified {
			r.gap("owner-category-unclassified")
			r.Complete = false
		}
		if e.Failure != "" || e.State == "FAILED" || strings.HasSuffix(e.Kind, "-failed") || e.Kind == "headless-runtime-permission-required" {
			owner := "Node"
			if e.Schema == runtimeevent.SourceSchema {
				owner = "Source"
			}
			if e.Schema == runtimeevent.EndpointSchema {
				owner = "Endpoint"
			}
			if e.Schema == runtimeevent.CommandReportSchema {
				owner = e.Owner
			}
			f := reportFailure{Owner: owner, Kind: e.Kind, State: e.State, Phase: e.Phase, Outcome: e.Outcome, Category: e.Failure, ObservedAt: e.ObservedAt, Record: record}
			if at, err := time.Parse(time.RFC3339Nano, e.At); err == nil {
				f.OwnerAt = &at
			}
			if r.FirstObserved == nil {
				r.FirstObserved = &f
			}
			if len(r.Failures) < 8 {
				r.Failures = append(r.Failures, f)
			} else {
				r.gap("failure-list-truncated")
			}
		}
	}
	if scanner.Err() != nil || len(body) > 0 && body[len(body)-1] != '\n' {
		r.gap("event-history-invalid-or-truncated")
		r.Complete = false
	}
	if r.Finished {
		for key, value := range expected {
			if seen[key] != value {
				r.gap("event-history-count-mismatch")
				r.Complete = false
			}
		}
		for key, value := range seen {
			if expected[key] != value {
				r.gap("event-history-count-mismatch")
				r.Complete = false
			}
		}
	}

}

func safeReportEvent(e event) bool {
	if e.ObservedAt.IsZero() {
		return false
	}
	if !runtimeevent.KnownKind(e.Schema, e.Kind) {
		return false
	}
	if e.Schema == runtimeevent.MeasurementSchema {
		return safeMeasurementEvent(e)
	}
	if e.Measurements != nil {
		return false
	}
	if e.Schema == runtimeevent.CommandReportSchema {
		command, ok := runtimeevent.ClassifyCommand(e.Kind, e.Phase, e.Outcome)
		deliveryValid := e.Delivery == "" || runtimeevent.LookupOperation(e.Kind) != 0 && runtimeevent.KnownExportDelivery(e.Delivery)
		return ok && deliveryValid && e.Owner == command.Owner && e.Failure == command.Failure &&
			e.At == "" && e.State == "" && e.Carrier == "" && len(e.Resource) == 0 && len(e.Hosting) == 0 && e.UnknownCategories == 0
	}
	if e.Owner != "" || e.Phase != "" || e.Outcome != "" || e.Delivery != "" {
		return false
	}
	if e.State != "" && !runtimeevent.KnownState(e.State) {
		return false
	}
	if e.Carrier != "" && !runtimeevent.KnownCarrier(e.Carrier) {
		return false
	}
	return e.Failure == "" || runtimeevent.KnownFailure(e.Schema, e.Failure) || e.Failure == runtimeevent.Unclassified && e.Schema != runtimeevent.NodeSchema
}

func safeMeasurementEvent(e event) bool {
	if e.Measurements == nil || !runtimeevent.ValidMeasurementSnapshot(*e.Measurements) {
		return false
	}
	if e.At != e.Measurements.At.UTC().Format(time.RFC3339Nano) {
		return false
	}
	// Measurement rows contain numeric catalogue quantities only; fields from
	// command reports, lifecycle events and process samples cannot be mixed in.
	return e.Owner == "" && e.Phase == "" && e.Outcome == "" && e.Delivery == "" &&
		e.State == "" && e.Carrier == "" && e.Failure == "" &&
		len(e.Resource) == 0 && len(e.Hosting) == 0 && e.UnknownCategories == 0
}

func readReportSamples(root *os.Root, r *runReport, expected uint64) {
	_ = scanSamples(root, r, expected, nil)
}

// A malformed row invalidates the panel history. Assessment still retains
// independent facts from other rows, even those following a malformed row.
func scanSamples(root *os.Root, r *runReport, expected uint64, visit func(panelProcessSample)) error {
	body, _, err := readEvidence(root, "samples.ndjson", recordLimit)
	if err != nil {
		if r != nil {
			r.gap("resource-samples-unavailable")
			r.Complete = false
		}
		return err
	}
	invalid := func() {
		err = errors.New("sample history invalid or truncated")
		if r != nil {
			r.gap("resource-samples-invalid-or-truncated")
			r.Complete = false
		}
	}
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 4096), lineLimit)
	rows := 0
	for scanner.Scan() {
		rows++
		if rows > 65536 {
			invalid()
			return err
		}
		var raw struct {
			processSample
			RSS json.RawMessage `json:"rss_bytes"`
		}
		if !validJSONRecord(scanner.Bytes()) || json.Unmarshal(scanner.Bytes(), &raw) != nil || raw.At.IsZero() {
			invalid()
			if r == nil {
				return err
			}
			continue
		}
		s := panelProcessSample{processSample: raw.processSample}
		validRSS := len(raw.RSS) == 0 || json.Unmarshal(raw.RSS, &s.RSS) == nil
		if slices.Contains(s.Unavailable, "rss_bytes") {
			s.RSS = nil
		}
		if !validRSS {
			invalid()
			if r == nil {
				return err
			}
		}
		if r != nil {
			r.observeSample(s, validRSS)
		}
		if visit != nil && err == nil {
			visit(s)
		}
	}
	if scanner.Err() != nil || len(body) > 0 && body[len(body)-1] != '\n' {
		invalid()
	}
	if r != nil {
		if r.Finished && uint64(rows) != expected {
			r.gap("resource-sample-count-mismatch")
			r.Complete = false
		}
		if rows == 0 {
			r.gap("resource-samples-not-observed")
		}
		r.gap("container-counters-not-attributed-to-owner")
	}
	return err
}

func (r *runReport) observeSample(s panelProcessSample, validRSS bool) {
	for _, key := range strings.Fields("memory.current memory.max pids.current pids.max memory.events:max memory.events:high memory.events:oom memory.events:oom_kill cpu.stat:throttled_usec cpu.stat:nr_throttled") {
		if value, ok := s.Cgroup[key]; ok {
			if old, observed := r.ResourceFacts[key]; !observed || value > old {
				r.ResourceFacts[key] = value
			}
		}
	}
	if validRSS && s.RSS != nil {
		if old, observed := r.ResourceFacts["process-group-rss-peak"]; !observed || *s.RSS > old {
			r.ResourceFacts["process-group-rss-peak"] = *s.RSS
		}
	} else if validRSS {
		r.gap("some-resource-observations-unavailable")
	}
	if len(s.Unavailable) > 0 {
		r.gap("some-resource-observations-unavailable")
	}
	for _, n := range s.Pressure {
		if n < 0 || n > 100 || math.IsNaN(n) || math.IsInf(n, 0) {
			r.gap("resource-samples-invalid-or-truncated")
			r.Complete = false
		}
	}
	for _, key := range strings.Fields("cpu memory io") {
		if value, ok := s.Pressure[key]; ok && value >= 0 && value <= 100 && !math.IsNaN(value) && !math.IsInf(value, 0) {
			if old, observed := r.PressurePeaks[key]; !observed || value > old {
				r.PressurePeaks[key] = value
			}
		}
	}
}

func nextChecks(r runReport) []reportCheck {
	checks := []reportCheck{}
	add := func(id, reason, prerequisites, budget, expected string, sensitive bool) {
		checks = append(checks, reportCheck{ID: id, Reason: reason, Prerequisites: prerequisites, Budget: budget, Sensitive: sensitive, Expected: expected, Invocation: checkInvocation(id)})
	}
	if r.Status == "unavailable" || !r.Complete {
		add("doctor-and-complete-capture", "Данные отсутствуют или неполны; заключение требует нового полного прогона.", "Явно собранный диагностический образ; новая приватная директория.", "doctor: 10 секунд на инструмент; повторный прогон: явный лимит до 24 часов.", "Сохранённые manifest, terminal summary и счётчики потерь; исходный FAIL остаётся сохранённым.", false)
	}
	if r.ResourceFacts["memory.events:max"] > 0 || r.ResourceFacts["memory.events:oom"] > 0 || r.ResourceFacts["memory.events:oom_kill"] > 0 || r.ResourceFacts["cpu.stat:nr_throttled"] > 0 {
		add("resource-control", "Наблюдались ненулевые общие cgroup counters; причинная связь с отказом не установлена.", "Та же объявленная нагрузка; отдельный контроль с зафиксированными бюджетами.", "Конечный лимит времени и памяти; 1-секундные samples.", "Изменение счётчиков относительно начала и результат команды; принадлежность ресурса владельцу проверяется отдельно.", false)
	}

	if r.FirstObserved == nil && r.Finished && (r.ExitCode != 0 || r.TimedOut || r.Interrupted) {
		add("owner-observation-control", "Команда отказала, но безопасные события не называют владельца; причину нельзя восстановить из общего exit code.", "Выбрать собственный поддерживаемый процесс с существующим typed JSON event output; никаких новых grants или чужих roots.", "Новый конечный прогон; event line 16 KiB, history 4 MiB; исходный FAIL сохраняется.", "Либо явная Node/Source/Endpoint категория в events.ndjson, либо подтверждённый пробел наблюдаемости для отдельной instrumentation задачи.", false)
	}
	if r.FirstObserved != nil {
		add("bounded-owner-profile", "Наблюдался отказ; stacks/CPU profile могут уточнить гипотезу, но не доказывают её.", "Оператор выбирает свой живой debug socket; требуется explicit sensitive capture.", "Один профиль, CPU/trace 1–30 секунд, 64 MiB; отдельный контроль без profiling.", "Сохранённый приватный профиль и воспроизводимая owner-level проверка гипотезы.", true)
		add("owner-race-control", "Есть явно наблюдаемый отказ владельца; следующее доказательство ищется на его границе.", "Оператор выбирает реальный affected-owner test из текущего кода; отдельный race run.", "Один пакет, явный test pattern, timeout до 24 часов; исходные отказы сохраняются.", "Воспроизводимая положительная/отрицательная проверка причины; PASS повтора не стирает FAIL.", false)
	}
	if r.Status == "collecting" {
		add("bounded-runtime-snapshot", "Прогон ещё выполняется; runtime observations могут уточнить локальное состояние процесса.", "Явно включённый принадлежащий оператору private Unix debug socket.", "Runtime request: 40 секунд клиента, не более 64 MiB.", "Go-runtime counters; текущая product readiness остаётся отдельным фактом.", false)
	}
	if r.Status == "observation-stale" {
		add("verify-owned-collector", "Live snapshot старше 10 секунд; отсутствие свежих данных не доказывает остановку продукта.", "Проверить известный handle только собственного диагностического процесса.", "Конечная локальная проверка; не запускать второй collector поверх прежнего.", "Установлен статус collector и отдельный статус supervised command.", false)
	}
	if r.Finished {
		add("test-timings", "Время supervisor включает подготовку и сбор; оно не равно времени выполнения теста.", "Сохранённый полный приватный go test -json output; отсутствие skips отдельно проверено.", "Вход timings: 64 MiB, 500000 строк; 20 верхних результатов.", "Отдельные package/top-level test durations без суммирования parent/subtest.", true)
	}
	if r.Conditions.Profiling != nil && *r.Conditions.Profiling {
		add("unprofiled-control", "Профилирование меняет scheduling и затраты; performance вывод требует отдельного контроля.", "Та же объявленная нагрузка и окружение, profiling выключен.", "Отдельный конечный прогон в новом каталоге.", "Контрольные результаты без overhead profiling.", false)
	}
	return checks
}

func buildAssistantReport(dir, compare string, now time.Time) assistantReport {
	return compareRun(assessRun(dir, now), compare, now)
}

func compareRun(run runReport, compare string, now time.Time) assistantReport {
	report := assistantReport{Run: run}
	if compare == "" {
		return report
	}
	other := assessRun(compare, now)
	c := &reportComparison{Other: other, Conditions: "unknown", Differences: []string{}, ResourceChanges: map[string]reportResourceChange{}}
	a, b := report.Run.Conditions, other.Conditions
	for _, pair := range []struct{ name, a, b string }{
		{"source-content", a.Tree, b.Tree}, {"image", a.Image, b.Image}, {"compiler", a.Go, b.Go}, {"mode", a.Mode, b.Mode},
	} {
		if pair.a != "" && pair.b != "" && pair.a != pair.b {
			c.Differences = append(c.Differences, pair.name)
		}
	}
	if a.BudgetSeconds > 0 && b.BudgetSeconds > 0 && a.BudgetSeconds != b.BudgetSeconds {
		c.Differences = append(c.Differences, "time-budget")
	}
	for _, pair := range []struct {
		name string
		a, b *bool
	}{{"race", a.Race, b.Race}, {"profiling", a.Profiling, b.Profiling}} {
		if pair.a != nil && pair.b != nil && *pair.a != *pair.b {
			c.Differences = append(c.Differences, pair.name)
		}
	}
	for _, key := range strings.Fields("staticcheck govulncheck delve errcheck powershell") {
		if a.Tools[key] != "" && b.Tools[key] != "" && a.Tools[key] != b.Tools[key] {
			c.Differences = append(c.Differences, "tool-"+key)
		}
	}

	for _, key := range strings.Fields("memory.current memory.max pids.current pids.max memory.events:max memory.events:high memory.events:oom memory.events:oom_kill cpu.stat:throttled_usec cpu.stat:nr_throttled process-group-rss-peak") {
		before, bok := other.ResourceFacts[key]
		after, aok := report.Run.ResourceFacts[key]
		if bok && aok && before != after {
			c.ResourceChanges[key] = reportResourceChange{Before: before, After: after}
			if key == "memory.max" {
				c.Differences = append(c.Differences, "memory-budget")
			}
			if key == "pids.max" {
				c.Differences = append(c.Differences, "task-budget")
			}
		}
	}
	if len(c.Differences) > 0 {
		c.Conditions = "different"
	}
	if report.Run.DurationSeconds != nil && other.DurationSeconds != nil {
		c.DurationDifferenceSeconds = new(*report.Run.DurationSeconds - *other.DurationSeconds)
	}
	report.Comparison = c
	return report
}
func reportCommand(args []string) error {
	flags := flag.NewFlagSet("report", flag.ContinueOnError)
	dir := flags.String("dir", "", "absolute private evidence directory")
	compare := flags.String("compare", "", "optional second absolute evidence directory")
	asJSON := flags.Bool("json", false, "safe structured explanation")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if len(flags.Args()) != 0 || !filepath.IsAbs(*dir) || *compare != "" && !filepath.IsAbs(*compare) {
		return errors.New("select absolute -dir and optional -compare")
	}
	report := buildAssistantReport(*dir, *compare, time.Now().UTC())
	if *asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
			return err
		}
	} else if err := writeAssistantText(os.Stdout, report); err != nil {
		return err
	}
	if report.Run.Status == "unavailable" || !report.Run.Complete || report.Comparison != nil && (!report.Comparison.Other.Complete || report.Comparison.Other.Status == "unavailable") {
		return errors.New("diagnostic explanation has incomplete evidence")
	}
	return nil // A successfully explained command FAIL remains FAIL in the report.
}
func formatReportDuration(seconds *float64) string {
	if seconds == nil {
		return "—"
	}
	return fmt.Sprintf("%.3f с", *seconds)
}

func writeAssistantText(w io.Writer, r assistantReport) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Ardents · помощник диагностики\nИтог: %s; exit=%d; полнота=%t; timeout=%t; interruption=%t\n", r.Run.Status, r.Run.ExitCode, r.Run.Complete, r.Run.TimedOut, r.Run.Interrupted)
	if point := r.Run.DomainMeasurements; point != nil {
		fmt.Fprintf(&b, "Domain metrics: capture=%s; sample=%s; overwritten=%d; export=%s\n", point.Started.Format(time.RFC3339Nano), point.At.Format(time.RFC3339Nano), point.Discarded, point.Delivery)
		for _, value := range point.Values {
			spec, _ := runtimeevent.LookupInstrument(value.Name).Spec()
			if !value.Available {
				fmt.Fprintf(&b, "  %s / %s [%s]: unavailable\n", spec.Owner, spec.Name, spec.Unit)
				continue
			}
			fmt.Fprintf(&b, "  %s / %s [%s]: current=%d peak=%d", spec.Owner, spec.Name, spec.Unit, value.Current, value.Peak)
			if spec.Kind == runtimeevent.StageInstrument {
				fmt.Fprintf(&b, " calls=%d seconds=%g maximum_seconds=%g", value.Count, value.Seconds, value.MaximumSeconds)
			}
			b.WriteByte('\n')
		}
	}
	if r.Run.FirstObserved != nil {
		f := r.Run.FirstObserved
		fmt.Fprintf(&b, "Первый доступный отказ: %s / %s / %s, запись events.ndjson #%d. Это наблюдение, не доказанная первопричина.\n", f.Owner, f.Kind, f.Category, f.Record)
	}
	conditions, _ := json.Marshal(r.Run.Conditions)
	fmt.Fprintf(&b, "Условия: %s\n", conditions)
	resources, _ := json.Marshal(r.Run.ResourceFacts)
	fmt.Fprintf(&b, "Ресурсные факты: %s\n", resources)
	pressure, _ := json.Marshal(r.Run.PressurePeaks)
	fmt.Fprintf(&b, "Container PSI avg10 peaks (%%): %s\n", pressure)
	for _, f := range r.Run.Failures {
		fmt.Fprintf(&b, "Наблюдение events.ndjson #%d: %s / %s / %s / %s\n", f.Record, f.Owner, f.Kind, f.State, f.Category)
	}
	fmt.Fprintf(&b, "Время supervisor: %s (включает подготовку и сбор).\n", formatReportDuration(r.Run.DurationSeconds))
	for _, gap := range r.Run.Gaps {
		fmt.Fprintf(&b, "Пробел: %s [%s]\n", gapExplanation(gap), gap)
	}
	if r.Comparison != nil {
		other := r.Comparison.Other
		changes, _ := json.Marshal(r.Comparison.ResourceChanges)
		fmt.Fprintf(&b, "Различия ресурсов (before=другой, after=выбранный): %s\n", changes)
		fmt.Fprintf(&b, "Другой прогон: полнота=%t; timeout=%t; interruption=%t; source_changed=%t\n", other.Complete, other.TimedOut, other.Interrupted, other.SourceChanged)
		for _, gap := range other.Gaps {
			fmt.Fprintf(&b, "Пробел другого прогона: %s [%s]\n", gapExplanation(gap), gap)
		}
		if f := other.FirstObserved; f != nil {
			fmt.Fprintf(&b, "Первый доступный отказ другого прогона: %s / %s / %s, events.ndjson #%d\n", f.Owner, f.Kind, f.Category, f.Record)
		}
		fmt.Fprintf(&b, "Сравнение: условия=%s; различия=%s; разность supervisor duration=%s; прежний итог=%s (exit=%d). Вывод об ускорении не установлен.\n", r.Comparison.Conditions, strings.Join(r.Comparison.Differences, ","), formatReportDuration(r.Comparison.DurationDifferenceSeconds), r.Comparison.Other.Status, r.Comparison.Other.ExitCode)
	}
	for _, check := range r.Run.NextChecks {
		fmt.Fprintf(&b, "\nСледующая проверка [%s]: %s\nУсловия: %s\nЛимит: %s\nЧувствительные данные: %t\nОжидаемый результат: %s\n", check.ID, check.Reason, check.Prerequisites, check.Budget, check.Sensitive, check.Expected)
		fmt.Fprintf(&b, "Шаблон команды (параметры выбирает оператор): %s\n", check.Invocation)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func safeSummaryForPanel(s summary) (summary, error) {
	if len(s.LastEvents) > 256 {
		return summary{}, errors.New("event tail exceeds bound")
	}
	clean := s
	clean.Counts = map[string]uint64{}
	for _, category := range runtimeevent.Categories() {
		k := category.Kind
		if n, ok := s.Counts[k]; ok {
			clean.Counts[k] = n
		}
	}
	clean.Peak = map[string]float64{}
	for _, k := range resourceFields {
		if n, ok := s.Peak[k]; ok && n >= 0 && !math.IsInf(n, 0) && !math.IsNaN(n) {
			clean.Peak[k] = n
		}
	}
	clean.LastEvents = nil
	cleanEvent := func(e event) (event, error) {
		if !safeReportEvent(e) {
			return event{}, errors.New("event category unavailable")
		}
		e.Resource = filterReportNumbers(e.Resource, resourceFields)
		e.Hosting = filterReportNumbers(e.Hosting, hostingFields)
		if t, err := time.Parse(time.RFC3339Nano, e.At); err == nil {
			e.At = t.UTC().Format(time.RFC3339Nano)
		} else {
			e.At = ""
		}
		return e, nil
	}
	for _, e := range s.LastEvents {
		c, err := cleanEvent(e)
		if err != nil {
			return summary{}, err
		}
		clean.LastEvents = append(clean.LastEvents, c)
	}
	if s.LastResource != nil {
		e, err := cleanEvent(*s.LastResource)
		if err != nil {
			return summary{}, err
		}
		clean.LastResource = &e
	}
	return clean, nil
}
func filterReportNumbers(input map[string]float64, keys []string) map[string]float64 {
	output := map[string]float64{}
	for _, k := range keys {
		if v, ok := input[k]; ok && v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
			output[k] = v
		}
	}
	return output
}

type panelProcessSample struct {
	processSample
	RSS *uint64 `json:"rss_bytes"`
}

func safeSamplesForPanel(dir string) ([]panelProcessSample, error) {
	root, err := openEvidenceRoot(dir)
	if err != nil {
		return nil, err
	}
	rows := []panelProcessSample{}
	err = scanSamples(root, nil, 0, func(s panelProcessSample) { rows = append(rows, filterPanelSample(s)) })
	if err = errors.Join(err, root.Close()); err != nil {
		return nil, err
	}
	return rows, nil
}

func filterPanelSample(s panelProcessSample) panelProcessSample {
	cg := map[string]uint64{}
	for _, k := range strings.Fields("memory.current memory.max pids.current pids.max memory.events:max memory.events:high memory.events:oom memory.events:oom_kill cpu.stat:usage_usec cpu.stat:throttled_usec cpu.stat:nr_throttled") {
		if v, ok := s.Cgroup[k]; ok {
			cg[k] = v
		}
	}
	network := map[string]uint64{}
	for _, k := range strings.Fields("Tcp:RetransSegs Tcp:InErrs Tcp:OutRsts Tcp:CurrEstab Udp:InErrors Udp:RcvbufErrors Udp:SndbufErrors") {
		if v, ok := s.Network[k]; ok {
			network[k] = v
		}
	}
	s.Cgroup = cg
	s.Network = network
	s.Pressure = filterReportNumbers(s.Pressure, strings.Fields("cpu memory io"))

	unavailable := []string{}
	for _, v := range s.Unavailable {
		if selected(v, "rss_bytes some_process_fds memory.current memory.max pids.current pids.max cpu.stat memory.events cpu.pressure memory.pressure io.pressure") != "" {
			unavailable = append(unavailable, v)
		}
	}
	s.Unavailable = unavailable
	return s
}

func readReportTools(root *os.Root, r *runReport) {
	r.Conditions.Tools = map[string]string{}
	body, _, err := readEvidence(root, "tools.txt", 1<<20)
	if err != nil {
		r.gap("tool-versions-unavailable")
		return
	}
	patterns := []struct {
		key     string
		pattern *regexp.Regexp
	}{
		{"staticcheck", regexp.MustCompile(`^staticcheck ([0-9]{4}\.[0-9]{1,2}\.[0-9]{1,2}) \([0-9.]+\)$`)},
		{"govulncheck", regexp.MustCompile(`^Scanner: govulncheck@(v[0-9]{1,2}\.[0-9]{1,2}\.[0-9]{1,2})$`)},
		{"delve", regexp.MustCompile(`^\s*mod\s+github.com/go-delve/delve\s+(v[0-9]{1,2}\.[0-9]{1,2}\.[0-9]{1,2})(?:\s+h1:[A-Za-z0-9+/=]+)?$`)},
		{"errcheck", regexp.MustCompile(`^\s*mod\s+github.com/kisielk/errcheck\s+(v[0-9]{1,2}\.[0-9]{1,2}\.[0-9]{1,2})(?:\s+h1:[A-Za-z0-9+/=]+)?$`)},
		{"powershell", regexp.MustCompile(`^PowerShell ([0-9]{1,2}\.[0-9]{1,2}\.[0-9]{1,2})$`)},
	}
	ambiguous := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 4096), lineLimit)
	for scanner.Scan() {
		for _, p := range patterns {
			if parts := p.pattern.FindStringSubmatch(scanner.Text()); parts != nil {
				old := r.Conditions.Tools[p.key]
				if old != "" && old != parts[1] {
					ambiguous[p.key] = true
					r.gap("tool-versions-ambiguous")
				}
				if !ambiguous[p.key] {
					r.Conditions.Tools[p.key] = parts[1]
				} else {
					delete(r.Conditions.Tools, p.key)
				}
			}
		}
	}
	if scanner.Err() != nil {
		r.gap("tool-inventory-truncated")
	}
	if len(r.Conditions.Tools) < len(patterns) {
		r.gap("some-tool-versions-unavailable")
	}
}
func checkInvocation(id string) string {
	switch id {
	case "doctor-and-complete-capture":
		return "ardents-diagnostics doctor"
	case "owner-observation-control":
		return "ardents-diagnostics run -out <NEW_PRIVATE_DIR> -timeout <FINITE_BUDGET> -- <OWNED_COMMAND_WITH_SUPPORTED_TYPED_EVENTS>"
	case "resource-control":
		return "ardents-diagnostics run -out <NEW_PRIVATE_DIR> -timeout <FINITE_BUDGET> -- <SAME_DECLARED_COMMAND>"
	case "owner-race-control":
		return "ardents-diagnostics test -package <AFFECTED_PACKAGE> -run <OWNER_TEST_PATTERN> -race -out <NEW_PRIVATE_DIR> -timeout <FINITE_BUDGET>"
	case "bounded-runtime-snapshot":
		return "ardents-diagnostics snapshot -socket <OWNED_SOCKET> -kind runtime -out <NEW_PRIVATE_FILE>"
	case "bounded-owner-profile":
		return "ardents-diagnostics snapshot -socket <OWNED_LIVE_SOCKET> -kind goroutine -sensitive -out <NEW_PRIVATE_PROFILE>"
	case "test-timings":
		return "ardents-diagnostics timings -input <PRIVATE_COMPLETE_GO_JSON>"
	case "unprofiled-control":
		return "ardents-diagnostics test -package <SAME_PACKAGE> -run <SAME_PATTERN> -out <NEW_PRIVATE_DIR> -timeout <SAME_BUDGET>"
	case "verify-owned-collector":
		return "Inspect the previously recorded owned process/container handle."
	}
	return ""
}
func gapExplanation(code string) string {
	switch code {
	case "telemetry-export-unavailable":
		return "Команда сообщила недоступность необязательного OTLP-экспорта; её собственный результат и локально сохранённые наблюдения остаются отдельными фактами."
	case "evidence-unavailable":
		return "Каталог наблюдений недоступен или не прошёл проверку."
	case "evidence-close-failed":
		return "Закрытие каталога наблюдений завершилось ошибкой."
	case "manifest-unavailable-or-invalid":
		return "Manifest отсутствует, повреждён или имеет неизвестную схему."
	case "source-revision-unavailable":
		return "Ревизия исходников не подтверждена."
	case "source-content-unavailable":
		return "Точный состав исходников не подтверждён."
	case "image-unavailable":
		return "Digest фактического Docker-образа не сохранён."
	case "compiler-unavailable":
		return "Поддерживаемый compiler/platform inventory отсутствует."
	case "run-budget-unavailable":
		return "Лимит времени прогона не установлен из manifest."
	case "workload-and-environment-not-fully-declared":
		return "Полная нагрузка и окружение не описаны; сопоставимость производительности не установлена."
	case "tool-versions-unavailable":
		return "Файл inventory инструментов недоступен."
	case "tool-versions-ambiguous":
		return "Inventory содержит противоречивые версии инструмента."
	case "tool-inventory-truncated":
		return "Inventory инструментов превышает предел строки."
	case "some-tool-versions-unavailable":
		return "Не все версии диагностических инструментов удалось безопасно распознать."
	case "summary-unavailable-or-invalid":
		return "Summary отсутствует, повреждён или противоречив."
	case "summary-required-fields-missing":
		return "В summary отсутствуют обязательные значения."
	case "summary-invalid-values":
		return "В summary недопустимые или противоречивые значения."
	case "summary-invalid-lifetime":
		return "Начало, завершение или длительность summary недопустимы."
	case "live-observation-stale":
		return "Live snapshot старше 10 секунд; статус продукта из этого не следует."
	case "capture-incomplete":
		return "Сбор наблюдений неполон; это сохраняется отдельно от результата команды."
	case "source-changed":
		return "Исходники изменились во время прогона или итоговая проверка состава не удалась."
	case "current-capability-readiness-not-established":
		return "Текущая готовность функций не доказана; исторический READY и живой процесс недостаточны."
	case "domain-measurement-history-overwritten":
		return "Локальная история измерений достигла лимита; старые снимки перезаписаны. Итоговые counters и peaks сохраняют свой capture scope."
	case "domain-measurement-history-truncated":
		return "Отчёт оставляет только последние 32 снимка метрик."
	case "domain-measurement-counter-reset-or-order":
		return "Изменился capture start или нарушен порядок снимков; непрерывность counters не установлена."
	case "domain-instruments-unobserved":
		return "Не все catalogue instruments наблюдались в выбранном процессе; отсутствующие значения перечислены отдельно и не считаются нулём."
	case "stage-durations-queues-credit-token-stock-unavailable":
		return "В сохранённом прогоне нет наблюдений длительности этапов, очередей, credit и token stock."
	case "event-history-count-mismatch":
		return "Количество сохранённых событий противоречит terminal summary."
	case "resource-sample-count-mismatch":
		return "Количество сохранённых samples противоречит terminal summary."
	case "event-history-unavailable":
		return "Сохранённый журнал событий недоступен; хвост не подменяет полную историю."
	case "event-history-invalid-or-truncated":
		return "История событий содержит недопустимые или неполные записи."
	case "collector-time-order-uncertain":
		return "Времена collector идут назад; порядок наблюдений не является причинным."
	case "owner-category-unclassified":
		return "Категория отказа владельца не распознана."
	case "failure-list-truncated":
		return "Показаны первые восемь доступных отказов; остальные остаются в приватном журнале."
	case "resource-samples-unavailable":
		return "Сохранённые resource samples недоступны."
	case "resource-samples-invalid-or-truncated":
		return "Resource samples содержат недопустимые или неполные записи."
	case "some-resource-observations-unavailable":
		return "Часть resource observations недоступна."
	case "resource-samples-not-observed":
		return "Resource samples не получены; короткий прогон мог завершиться между опросами."
	case "container-counters-not-attributed-to-owner":
		return "Cgroup counters относятся к контейнеру; они не определяют виновный процесс."
	case "first-owner-failure-not-observed":
		return "Явный первый отказ владельца в доступной истории не найден."
	case "observed-order-is-not-causality":
		return "Порядок сообщений collector не доказывает причинность между ролями."
	}
	return "Наблюдение недоступно."
}

// connectionObservation is independent of the stored command receipt. A selected
// owner socket proves no association with that run or Network readiness.
type connectionObservation struct {
	Schema      string                        `json:"schema"`
	State       string                        `json:"state"`
	Outcome     string                        `json:"outcome,omitempty"`
	Lost        uint64                        `json:"lost_records"`
	Limit       int                           `json:"record_limit"`
	Records     []connectionObservationRecord `json:"records"`
	Missing     []string                      `json:"missing_stages"`
	Association string                        `json:"association"`
}
type connectionObservationRecord struct {
	Stage       string `json:"stage"`
	State       string `json:"state"`
	Elapsed     int64  `json:"elapsed_ns"`
	Duration    *int64 `json:"duration_ns,omitempty"`
	Budget      *int64 `json:"remaining_budget_ns,omitempty"`
	ContextStop string `json:"context_stop,omitempty"`
}

var observedConnectionStages = strings.Fields("admission activation worker-launch worker-operation introduction service-join service-authentication local-request document-exchange service-close worker-close current-owner application-response caller-join session-release worker-activation")

func decodeConnectionObservation(body []byte) (connectionObservation, error) {
	var observation connectionObservation
	if len(body) > 32<<10 || !validJSONRecord(body) {
		return observation, errors.New("connection snapshot invalid")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return observation, errors.New("connection snapshot object invalid")
	}
	for _, key := range []string{"schema", "state", "lost_records", "record_limit", "records"} {
		value, ok := fields[key]
		if !ok || bytes.Equal(value, []byte("null")) {
			return observation, errors.New("connection snapshot required fact missing")
		}
	}
	for key := range fields {
		switch key {
		case "schema", "state", "outcome", "lost_records", "record_limit", "records":
		default:
			return observation, errors.New("connection snapshot field invalid")
		}
	}
	var rawRecords []map[string]json.RawMessage
	if err := json.Unmarshal(fields["records"], &rawRecords); err != nil {
		return observation, errors.New("connection records invalid")
	}
	for _, record := range rawRecords {
		for _, key := range []string{"stage", "state", "elapsed_ns"} {
			value, ok := record[key]
			if !ok || bytes.Equal(value, []byte("null")) {
				return observation, errors.New("connection record required fact missing")
			}
		}
		for key, value := range record {
			switch key {
			case "stage", "state", "elapsed_ns", "duration_ns", "remaining_budget_ns", "context_stop":
			default:
				return observation, errors.New("connection record field invalid")
			}
			if bytes.Equal(value, []byte("null")) {
				return observation, errors.New("connection record null fact invalid")
			}
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&observation); err != nil {
		return connectionObservation{}, errors.New("connection snapshot invalid")
	}
	if observation.Schema != "ardents-reader-trace-v1" || observation.Limit != 64 || len(observation.Records) > 64 || observation.Association != "" || observation.Missing != nil {
		return connectionObservation{}, errors.New("connection snapshot contract invalid")
	}
	switch observation.State {
	case "waiting", "active", "joined", "expired", "incomplete":
	default:
		return connectionObservation{}, errors.New("connection snapshot state invalid")
	}
	if observation.State == "joined" && observation.Outcome == "" || observation.State == "waiting" && (len(observation.Records) != 0 || observation.Outcome != "" || observation.Lost != 0) || observation.State == "active" && observation.Outcome != "" || observation.Lost != 0 && observation.State != "incomplete" {
		return connectionObservation{}, errors.New("connection snapshot terminal facts invalid")
	}
	switch observation.Outcome {
	case "", "completed", "failed", "canceled", "deadline":
	default:
		return connectionObservation{}, errors.New("connection snapshot outcome invalid")
	}
	validStages := map[string]bool{}
	for _, stage := range observedConnectionStages {
		validStages[stage] = true
	}
	started := map[string]int64{}
	ended := map[string]bool{}
	stageStates := map[string]string{}
	var last int64
	for _, record := range observation.Records {
		if !validStages[record.Stage] || record.Elapsed < last || record.Elapsed < 0 || record.Elapsed > int64(10*time.Minute) || record.Budget != nil && *record.Budget < 0 {
			return connectionObservation{}, errors.New("connection snapshot record invalid")
		}
		if record.ContextStop != "" && record.ContextStop != "canceled" && record.ContextStop != "deadline" {
			return connectionObservation{}, errors.New("connection context stop invalid")
		}
		last = record.Elapsed
		if record.State == "started" {
			if _, ok := started[record.Stage]; ok || record.Duration != nil || record.ContextStop != "" {
				return connectionObservation{}, errors.New("connection snapshot start invalid")
			}
			started[record.Stage] = record.Elapsed
			continue
		}
		switch record.State {
		case "completed", "failed", "canceled", "deadline":
		default:
			return connectionObservation{}, errors.New("connection snapshot record state invalid")
		}
		start, ok := started[record.Stage]
		if !ok || ended[record.Stage] || record.Duration == nil || *record.Duration != record.Elapsed-start || record.Budget != nil {
			return connectionObservation{}, errors.New("connection snapshot completion invalid")
		}
		ended[record.Stage] = true
		stageStates[record.Stage] = record.State
		if observation.Outcome == "completed" && record.State != "completed" {
			return connectionObservation{}, errors.New("connection terminal outcome contradicts stage failure")
		}
	}
	observation.Missing = []string{}
	for _, stage := range observedConnectionStages {
		if !ended[stage] {
			observation.Missing = append(observation.Missing, stage)
		}
	}
	if observation.State == "joined" {
		for stage := range started {
			if !ended[stage] {
				return connectionObservation{}, errors.New("connection snapshot joined with active stage")
			}
		}
		// A pre-session refusal has no release obligation. A completed activation
		// proves session acquisition and therefore requires its observed release.
		if stageStates["caller-join"] != "completed" || stageStates["activation"] == "completed" && stageStates["session-release"] != "completed" {
			return connectionObservation{}, errors.New("connection snapshot joined without owned cleanup")
		}
	}
	observation.Schema = "ardents-reader-observation-v1"
	observation.Association = "selected-owner-socket; command-run-association-unproven"
	return observation, nil
}
