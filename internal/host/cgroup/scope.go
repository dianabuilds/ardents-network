package cgroup

import (
	"strconv"
	"strings"
)

// A name restricts an inventory; it never proves a process or invocation.
func workerScope(unit string) (pid, uid uint32, valid bool) {
	for _, role := range []string{"reader", "publisher"} {
		prefix := "ardents-text-" + role + "@"
		if !strings.HasPrefix(unit, prefix) || !strings.HasSuffix(unit, ".service") {
			continue
		}
		parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(unit, prefix), ".service"), "-")
		if len(parts) != 3 {
			return 0, 0, false
		}
		var values [3]uint32
		for index, part := range parts {
			value, err := strconv.ParseUint(part, 10, 32)
			if err != nil || strconv.FormatUint(value, 10) != part {
				return 0, 0, false
			}
			values[index] = uint32(value)
		}
		return values[1], values[2], values[1] != 0 && values[2] != 0
	}
	return 0, 0, false
}

func scopeUnit(unit string) bool {
	if unit == "ardents-endpoint.service" {
		return true
	}
	_, _, valid := workerScope(unit)
	return valid
}
