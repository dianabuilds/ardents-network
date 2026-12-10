//go:build linux && (document_worker_installed || endpoint_launch_native)

package endpoint

import (
	"regexp"
	"strconv"
	"strings"
)

var workerPeer = regexp.MustCompile(`^(0|[1-9][0-9]*)-(?:(0|[1-9][0-9]*)-)?([1-9][0-9]*)(?:_([1-9][0-9]*))?-([1-9][0-9]*)$`)

// installedWorkerPeer independently identifies the Endpoint side of a socket activation.
func installedWorkerPeer(name, role string) (pid, uid string, ok bool) {
	instance, ok := strings.CutPrefix(name, "ardents-text-"+role+"@")
	if !ok || (role != "reader" && role != "publisher") {
		return "", "", false
	}
	instance, ok = strings.CutSuffix(instance, ".service")
	if !ok || len(instance) > 30 {
		return "", "", false
	}
	m := workerPeer.FindStringSubmatch(instance)
	if m == nil || (m[4] != "" && m[2] == "") {
		return "", "", false
	}
	for index, bits := range []int{32, 64, 32, 64, 32} {
		if field := m[index+1]; field != "" {
			if _, err := strconv.ParseUint(field, 10, bits); err != nil {
				return "", "", false
			}
		}
	}
	return m[3], m[5], true
}
