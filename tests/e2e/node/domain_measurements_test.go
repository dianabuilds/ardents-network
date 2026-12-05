package node_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestDomainMeasurementsReachTimelineWithoutPrivateArguments(t *testing.T) {
	binary := buildNodeCommand(t)
	run := func(enabled bool) ([]byte, []byte) {
		t.Helper()
		command := exec.CommandContext(t.Context(), binary, "enrollment", "verify", "PRIVATE-missing-bundle", strings.Repeat("0", 64))
		command.Env = append(os.Environ(), "ARDENTS_LOCAL_METRICS=", "ARDENTS_METRICS_OTLP_ENDPOINT=")
		if enabled {
			command.Env = append(command.Env, "ARDENTS_LOCAL_METRICS=1")
		}
		var out, diagnostic bytes.Buffer
		command.Stdout, command.Stderr = &out, &diagnostic
		var exit *exec.ExitError
		if err := command.Run(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("missing bundle behavior changed: %v, %q", err, &out)
		}
		return out.Bytes(), diagnostic.Bytes()
	}
	original, quiet := run(false)
	receipt, captured := run(true)
	if !bytes.Equal(original, receipt) || bytes.Contains(quiet, []byte("ardents-domain-measurements-v1")) {
		t.Fatal("default instrumentation or stdout changed")
	}
	found := false
	for _, line := range bytes.Split(captured, []byte("\n")) {
		var point struct {
			Schema string
			Values []struct {
				Name           string
				Available      bool
				Current, Count uint64
				Seconds        *float64
			} `json:"measurements"`
		}
		if json.Unmarshal(line, &point) != nil || point.Schema != "ardents-domain-measurements-v1" {
			continue
		}
		for _, value := range point.Values {
			if value.Name == "enrollment.verify" && value.Available && value.Current == 0 && value.Count == 1 && value.Seconds != nil && *value.Seconds >= 0 {
				found = true
			}
		}
		projected := projectCommandTimeline(t, binary, line)
		if !bytes.Contains(projected, []byte("enrollment.verify")) || !bytes.Contains(projected, []byte("seconds")) {
			t.Fatalf("internal measurement filtered: %q", projected)
		}
	}
	if !found || bytes.Contains(captured, []byte("PRIVATE")) {
		t.Fatalf("real internal result missing or argument exposed: %q", captured)
	}
}

func TestInvalidOptionalCollectorPreservesCommandAndLocalCapture(t *testing.T) {
	binary := buildNodeCommand(t)
	run := func(enabled bool, endpoint string, args ...string) ([]byte, []byte, int) {
		t.Helper()
		command := exec.CommandContext(t.Context(), binary, args...)
		command.Env = append(os.Environ(), "ARDENTS_LOCAL_METRICS=", "ARDENTS_METRICS_OTLP_ENDPOINT="+endpoint)
		if enabled {
			command.Env = append(command.Env, "ARDENTS_LOCAL_METRICS=1")
		}
		var out, diagnostic bytes.Buffer
		command.Stdout, command.Stderr = &out, &diagnostic
		err := command.Run()
		code := 0
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatal(err)
			}
			code = exit.ExitCode()
		}
		return out.Bytes(), diagnostic.Bytes(), code
	}
	for _, tc := range []struct {
		args        []string
		code        int
		measurement string
	}{
		{[]string{"--help"}, 0, ""},
		{[]string{"help", "unknown"}, 2, ""},
		{[]string{"enrollment", "verify", "PRIVATE-missing-bundle", strings.Repeat("0", 64)}, 1, "enrollment.verify"},
	} {
		baseline, originalDiagnostic, baselineCode := run(false, "", tc.args...)
		if baselineCode != tc.code {
			t.Fatalf("%v baseline exit=%d, want %d", tc.args, baselineCode, tc.code)
		}
		out, diagnostic, code := run(true, "invalid", tc.args...)
		if code != baselineCode || !bytes.Equal(out, baseline) || !bytes.HasPrefix(diagnostic, originalDiagnostic) {
			t.Fatalf("%v changed command result: exit=%d want=%d stdout=%q", tc.args, code, baselineCode, out)
		}
		found := false
		for _, line := range bytes.Split(diagnostic, []byte("\n")) {
			var point struct {
				Schema    string `json:"schema"`
				Telemetry string `json:"telemetry"`
				Values    *[]struct {
					Name      string `json:"name"`
					Available bool   `json:"available"`
					Count     uint64 `json:"count"`
				} `json:"measurements"`
			}
			if json.Unmarshal(line, &point) == nil && point.Schema == "ardents-domain-measurements-v1" && point.Telemetry == "unavailable" && point.Values != nil {
				found = tc.measurement == ""
				for _, value := range *point.Values {
					if value.Name == tc.measurement && value.Available && value.Count == 1 {
						found = true
					}
				}
			}
		}
		if !found || bytes.Contains(diagnostic, []byte("measurement exporter configuration unavailable")) || bytes.Contains(diagnostic, []byte("PRIVATE-missing-bundle")) {
			t.Fatalf("%v did not retain unavailable local capture: %q", tc.args, diagnostic)
		}
	}
	_, diagnostic, code := run(true, "", "--help")
	if code != 0 || !bytes.Contains(diagnostic, []byte(`"telemetry":"local-only"`)) {
		t.Fatalf("disabled delivery changed: exit=%d diagnostic=%q", code, diagnostic)
	}
}
