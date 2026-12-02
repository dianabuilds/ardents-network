package events

import (
	"errors"
	"strings"
)

var errObservation = errors.New("invalid cgroup population observation")

// populated reads the single population flag from the bounded contents of
// cgroup.events. Callers establish the identity of the kernel file.
func parsePopulation(body []byte) (bool, error) {
	if len(body) > 1024 {
		return false, errObservation
	}
	var found, populated bool
	for line := range strings.Lines(string(body)) {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return false, errObservation
		}
		if fields[0] != "populated" {
			continue
		}
		if found || (fields[1] != "0" && fields[1] != "1") {
			return false, errObservation
		}
		found, populated = true, fields[1] == "1"
	}
	if !found {
		return false, errObservation
	}
	return populated, nil
}
