package utctime

import "time"

// ParseSecond decodes the canonical RFC3339 UTC form with whole seconds.
func ParseSecond(value string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, value)
	if err != nil || t.Format(time.RFC3339) != value || t.Location() != time.UTC || t.Nanosecond() != 0 {
		return time.Time{}, false
	}
	return t, true
}
