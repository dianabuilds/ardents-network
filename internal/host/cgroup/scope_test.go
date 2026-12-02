package cgroup

import "testing"

func TestInstallationWorkerScopeOriginalIdentity(t *testing.T) {
	for _, unit := range []string{
		"ardents-text-reader@0-123-996.service",
		"ardents-text-publisher@4294967295-123-996.service",
	} {
		pid, uid, valid := workerScope(unit)
		if !valid || pid != 123 || uid != 996 || !scopeUnit(unit) {
			t.Fatalf("canonical original worker refused: %s", unit)
		}

	}
	for _, unit := range []string{
		"ardents-endpoint.service",
		"ardents-text-reader@01-123-996.service",
		"ardents-text-reader@1-0123-996.service",
		"ardents-text-reader@1-123-0996.service",
		"ardents-text-reader@1-0-996.service",
		"ardents-text-reader@1-123-0.service",
		"ardents-text-reader@4294967296-123-996.service",
		"ardents-text-reader@1-123-996-1.service",
		"ardents-text-reader@1-123-996.scope",
		"ardents-text-writer@1-123-996.service",
		"ardents-qualification-reader@1-123-996.service",
		"../ardents-text-reader@1-123-996.service",
	} {
		if _, _, valid := workerScope(unit); valid {
			t.Fatalf("foreign scope admitted: %s", unit)
		}
		if unit != "ardents-endpoint.service" && scopeUnit(unit) {
			t.Fatalf("noncanonical scope admitted: %s", unit)
		}
	}
}
