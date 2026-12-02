package systemd

import "testing"

// This independent D-Bus frame has the exact LoadUnit object observed on the
// private initial-stopped stand. A Source-only reply grammar rejected it before
// the fixed Forwarding owner could compare any loaded Unit/Service policy.
func TestForwardingLoadUnitReplyIndependentVector(t *testing.T) {
	frame := managerObjectReplyVector(":1.4", "/org/freedesktop/systemd1/unit/ardents_2dforwarding_2eservice")
	if err := verifyManagerFrame(frame, ":1.4", true, forwardingUnitReply); err != nil {
		t.Fatal("actual fixed Forwarding LoadUnit reply refused", err)
	}
	if verifyManagerFrame(frame, ":1.4", true, sourceUnitReply) == nil || verifyManagerFrame(frame, ":1.4", false, forwardingUnitReply) == nil {
		t.Fatal("reply crossed a closed connection vocabulary")
	}
	for _, path := range []string{
		"/org/freedesktop/systemd1/unit/ardents_2dsource_2eservice",
		"/org/freedesktop/systemd1/unit/ardents_2dissuer_2eservice",
		"/org/freedesktop/systemd1/unit/ardents_2dendpoint_2eservice",
		"/org/freedesktop/systemd1/unit/ardents_2dforwarding_2eserviceX",
		"/org/freedesktop/systemd1/job/42",
	} {
		if verifyManagerFrame(managerObjectReplyVector(":1.4", path), ":1.4", true, forwardingUnitReply) == nil {
			t.Fatal("foreign unit or job reached Forwarding", path)
		}
	}
	for length := 0; length < len(frame); length++ {
		if verifyManagerFrame(frame[:length], ":1.4", true, forwardingUnitReply) == nil {
			t.Fatal("truncated Forwarding object accepted", length)
		}
	}
	if verifyManagerFrame(managerObjectReplyVector(":1.5", forwardingUnitReply.object()), ":1.4", true, forwardingUnitReply) == nil ||
		verifyManagerFrame(frame, ":1.4", true, managerUnitReply(255)) == nil {
		t.Fatal("foreign manager or unknown reply vocabulary accepted")
	}
}
