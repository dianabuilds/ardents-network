package utctime

import (
	"testing"
	"time"
)

func TestParseSecondCanonicalGrammar(t *testing.T) {
	for _, value := range []string{
		"0000-01-01T00:00:00Z",
		"0001-01-01T00:00:00Z",
		"2024-02-29T23:59:59Z",
		"2026-12-09T15:04:05Z",
		"9999-12-31T23:59:59Z",
	} {
		t.Run(value, func(t *testing.T) {
			got, ok := ParseSecond(value)
			if !ok || got.Location() != time.UTC || got.Nanosecond() != 0 || got.Format(time.RFC3339) != value {
				t.Fatalf("canonical whole-second UTC refused or changed: %q, %v, %t", value, got, ok)
			}
		})
	}
	for _, value := range []string{
		"", "2026-12-09", "2026-12-09T15:04:05", "2026-12-09t15:04:05Z", "2026-12-09T15:04:05z",
		"2026-12-09T15:04:05+00:00", "2026-12-09T15:04:05-00:00", "2026-12-09T16:04:05+01:00",
		"2026-12-09T15:04:05.0Z", "2026-12-09T15:04:05.000000000Z", "2026-12-09T15:04:05.1Z",
		"2026-12-09T15:04:05,0Z", "2026-12-09T15:04:60Z", "2026-12-09T24:00:00Z",
		"2023-02-29T00:00:00Z", "2026-13-01T00:00:00Z", "2026-1-01T00:00:00Z",
		"2026-12-09 15:04:05Z", " 2026-12-09T15:04:05Z", "2026-12-09T15:04:05Z\n",
		"10000-01-01T00:00:00Z", "-0001-01-01T00:00:00Z",
	} {
		t.Run(value, func(t *testing.T) {
			got, ok := ParseSecond(value)
			if ok || !got.IsZero() {
				t.Fatalf("invalid input must return zero and false: %q, %v, %t", value, got, ok)
			}
		})
	}
}
