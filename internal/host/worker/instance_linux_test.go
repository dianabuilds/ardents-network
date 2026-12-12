//go:build linux

package worker

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDocumentWorkerInventoryRetainsFailedAndActivatingInstances(t *testing.T) {
	body := `[[["ardents-text-reader@0-12-997.service","","loaded","failed","failed","","/unit/a",0,"","/"],["ardents-text-reader@1-12-997.service","","loaded","activating","start","","/unit/b",0,"","/"]]]`
	answer := value{Type: "a(ssssssouso)", Data: json.RawMessage(body)}
	found, err := decodeInstances(applicationInventory, answer, "reader", "12", "997")
	if err != nil || len(found) != 2 || found["ardents-text-reader@0-12-997.service"].Active != "failed" || found["ardents-text-reader@1-12-997.service"].Active != "activating" {
		t.Fatalf("incomplete activation baseline: %v, %v", found, err)
	}
	for _, invalid := range []string{"null", "[null]", strings.Replace(body, "@1-12-997", "@1-13-997", 1), strings.Replace(body, "@1-12-997", "@0-12-997", 1), strings.Replace(body, `"activating"`, `null`, 1)} {
		answer.Data = json.RawMessage(invalid)
		if _, err := decodeInstances(applicationInventory, answer, "reader", "12", "997"); err == nil {
			t.Fatal("ambiguous or incomplete system inventory admitted")
		}
	}
	answer.Data = json.RawMessage(`[[]]`)
	if found, err := decodeInstances(applicationInventory, answer, "reader", "12", "997"); err != nil || found == nil || len(found) != 0 {
		t.Fatal("valid empty baseline refused")
	}
}

func TestDocumentWorkerInventoryNeverChoosesAmongConcurrentActivations(t *testing.T) {
	old := "ardents-text-reader@0-12-997.service"
	fresh := "ardents-text-reader@1-12-997.service"
	before := listing{old: {Active: "activating"}}
	// A previous activation becoming active is not a new job.
	if got, active, err := selectNewInstance(before, listing{old: {Active: "active"}}, ""); err != nil || got != "" || active {
		t.Fatal("late old activation was selected")
	}
	if got, active, err := selectNewInstance(before, listing{old: {Active: "active"}, fresh: {Active: "activating"}}, ""); err != nil || got != fresh || active {
		t.Fatal("single fresh activation was lost")
	}
	for _, after := range []listing{nil, {fresh: {Active: "failed"}}, {fresh: {Active: "inactive"}}, {fresh: {Active: "deactivating"}}, {fresh: {Active: "active"}, "ardents-text-reader@2-12-997.service": {Active: "activating"}}} {
		if _, _, err := selectNewInstance(before, after, ""); err == nil {
			t.Fatal("ambiguous or failed activation admitted")
		}
	}
}

func TestDocumentWorkerInvocationRejectsUnknownBytesAndBase64(t *testing.T) {
	valid := `[1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]`
	for _, raw := range []string{`"AQAAAAAAAAAAAAAAAAAAAA=="`, `[1,null,0,0,0,0,0,0,0,0,0,0,0,0,0,0]`, strings.Replace(valid, "[1,", "[256,", 1), strings.Replace(valid, "[1,", "[1.0,", 1), strings.Replace(valid, "[1,", "[-1,", 1), strings.Replace(valid, "[1,", "[0,", 1), `null`} {
		var id [16]byte
		if decodeInvocation(value{Type: "ay", Data: json.RawMessage(raw)}, &id) {
			t.Fatal("unknown or malformed invocation admitted")
		}
	}
	var id [16]byte
	if !decodeInvocation(value{Type: "ay", Data: json.RawMessage(valid)}, &id) || id != [16]byte{1} {
		t.Fatal("exact invocation refused")
	}
}

func TestDocumentWorkerInventoryWaitsForExactQueuedStart(t *testing.T) {
	const name = "ardents-text-reader@1-12-997.service"
	const pending = `[[["ardents-text-reader@1-12-997.service","","loaded","inactive","dead","","/unit/a",42,"start","/org/freedesktop/systemd1/job/42"]]]`
	for _, test := range []struct {
		name string
		body string
		want bool
	}{
		{"queued", pending, true},
		{"no-job", strings.Replace(pending, `42,"start","/org/freedesktop/systemd1/job/42"`, `0,"","/"`, 1), false},
		{"stop", strings.Replace(pending, `"start"`, `"stop"`, 1), false},
		{"foreign-job", strings.Replace(pending, `job/42`, `job/43`, 1), false},
		{"null-job", strings.Replace(pending, `,42,`, `,null,`, 1), false},
		{"unloaded", strings.Replace(pending, `"loaded"`, `"not-found"`, 1), false},
		{"unknown-substate", strings.Replace(pending, `"dead"`, `"unknown"`, 1), false},
		{"failed", strings.Replace(pending, `"inactive"`, `"failed"`, 1), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			observed, err := decodeInstances(applicationInventory, value{Type: "a(ssssssouso)", Data: json.RawMessage(test.body)}, "reader", "12", "997")
			var got string
			if err == nil {
				got, _, err = selectNewInstance(listing{}, observed, "")
			}
			if test.want && (err != nil || got != name) {
				t.Fatalf("valid queued activation refused: %s, %v", got, err)
			}
			if !test.want && err == nil {
				t.Fatal("unverified queued activation selected")
			}
		})
	}
}

func TestStreamWorkerInventoryIsSeparateFromText(t *testing.T) {
	const streamName = "ardents-stream-qualification-reader@0-12-997.service"
	body := `[[["` + streamName + `","","loaded","activating","start","","/unit/a",0,"","/"]]]`
	answer := value{Type: "a(ssssssouso)", Data: json.RawMessage(body)}
	found, err := decodeInstances(streamInventory, answer, "reader", "12", "997")
	if err != nil || len(found) != 1 || found[streamName].Active != "activating" {
		t.Fatalf("qualification activation baseline refused: %v, %v", found, err)
	}
	if _, err := decodeInstances(applicationInventory, answer, "reader", "12", "997"); err == nil {
		t.Fatal("text inventory admitted a qualification unit")
	}
	textBody := `[[["ardents-text-reader@0-12-997.service","","loaded","active","running","","/unit/a",0,"","/"]]]`
	if _, err := decodeInstances(streamInventory, value{Type: "a(ssssssouso)", Data: json.RawMessage(textBody)}, "reader", "12", "997"); err == nil {
		t.Fatal("stream inventory admitted an ordinary text unit")
	}
}

func TestDocumentWorkerInventoryRetainsQueuedCandidate(t *testing.T) {
	const old = "ardents-text-reader@0-12-997.service"
	const fresh = "ardents-text-reader@1-12-997.service"
	const other = "ardents-text-reader@2-12-997.service"
	before := listing{old: {Active: "activating"}}
	candidate := ""
	for _, state := range []unitState{{Active: "inactive", pendingStart: true}, {Active: "activating"}, {Active: "active"}} {
		got, active, err := selectNewInstance(before, listing{old: {Active: "active"}, fresh: state}, candidate)
		if err != nil || got != fresh || active != (state.Active == "active") {
			t.Fatalf("queued candidate transition refused: %v", err)
		}
		candidate = got
	}
	for _, after := range []listing{
		{}, {other: {Active: "active"}},
		{fresh: {Active: "inactive", pendingStart: true}, other: {Active: "activating"}},
		{old: {Active: "active"}}, {fresh: {Active: "inactive"}},
	} {
		if _, _, err := selectNewInstance(before, after, candidate); err == nil {
			t.Fatal("candidate disappearance, substitution or ambiguity admitted")
		}
	}
}

func TestDocumentWorkerListingBindsSystemd259Peer(t *testing.T) {
	for _, tc := range []struct {
		instance string
		valid    bool
	}{
		{"0-8-12-997", true}, {"0-8-12_345-997", true},
		{"0-12-9_12-997", false}, {"0-8-112_345-997", false}, {"0-8-12_345-1997", false},
	} {
		name := "ardents-text-reader@" + tc.instance + ".service"
		row := []any{name, "", "loaded", "active", "running", "", "/unit/a", 0, "", "/"}
		body, err := json.Marshal([][][]any{{row}})
		if err != nil {
			t.Fatal(err)
		}
		units, err := decodeInstances(applicationInventory, value{Type: "a(ssssssouso)", Data: body}, "reader", "12", "997")
		if tc.valid != (err == nil) || (tc.valid && units[name].Active != "active") {
			t.Errorf("%s: listing=%v err=%v", name, units, err)
		}
	}
}
