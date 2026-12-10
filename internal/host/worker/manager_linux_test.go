//go:build linux

package worker

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestTextManagerPropertiesKeepAbsenceAndTypeDistinctFromZero(t *testing.T) {
	for _, test := range []struct{ name, signature, body string }{
		{"missing", "", ""}, {"null", "b", "null"}, {"wrong type", "s", "false"}, {"string instead of bool", "b", `"false"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			properties := properties{}
			if test.signature != "" {
				properties["Guard"] = value{Type: test.signature, Data: json.RawMessage(test.body)}
			}
			if properties.exact("Guard", "b", false) {
				t.Fatal("unknown hardening became an accepting false observation")
			}
		})
	}
	properties := properties{"Guard": {Type: "b", Data: json.RawMessage(" false ")}}
	if !properties.exact("Guard", "b", false) {
		t.Fatal("valid typed observation refused")
	}
}

func TestTextManagerResponseLimitCannotBeBypassedByReaderFrom(t *testing.T) {
	output := &managerOutput{}
	_, err := io.Copy(output, io.LimitReader(strings.NewReader(strings.Repeat("x", 600<<10)), 600<<10))
	if err == nil || len(output.Bytes()) > 512<<10 {
		t.Fatal("system manager output bypassed the finite buffer")
	}
}

func TestDocumentWorkerUnitRejectsForeignAndAmbiguousInstances(t *testing.T) {
	for _, name := range []string{"ssh.service", "ardents-text-publisher@.service", "ardents-text-publisher@1-0-997.service",
		"ardents-stream-qualification-publisher@0-12-997.service",
		"ardents-text-publisher@1-12-0.service", "ardents-text-publisher@01-12-997.service", "ardents-text-publisher@1-12-997.service/extra",
		"ardents-text-reader@1-12-997.service", "ardents-text-publisher@1-12-997.service\n"} {
		if validUnit(applicationInventory, name, "publisher") {
			t.Fatalf("admitted foreign unit %q", name)
		}
	}
	if !validUnit(applicationInventory, "ardents-text-publisher@0-12-997.service", "publisher") {
		t.Fatal("first exact socket instance refused")
	}
	if !validUnit(streamInventory, "ardents-stream-qualification-publisher@0-12-997.service", "publisher") {
		t.Fatal("first exact qualification socket instance refused")
	}
	if validUnit(streamInventory, "ardents-text-publisher@0-12-997.service", "publisher") {
		t.Fatal("stream inventory admitted an ordinary text unit")
	}
}

func TestDocumentWorkerExecutableObservationRejectsNullAndExtraCommands(t *testing.T) {
	valid := `[["/ardents-text",["/ardents-text","worker-publisher"],[],1,1,0,0,42,0,0]]`
	for _, raw := range []string{
		strings.Replace(valid, "[],1,1", "null,1,1", 1), strings.Replace(valid, "[],1,1", `["privileged"],1,1`, 1),
		strings.Replace(valid, "worker-publisher", "worker-reader", 1), strings.Replace(valid, ",42,", ",43,", 1),
		strings.Replace(valid, ",1,1,", ",1,0,", 1), strings.Replace(valid, `["/ardents-text","worker-publisher"]`, `["/ardents-text","worker-publisher","extra"]`, 1),
		"[" + valid[1:len(valid)-1] + "," + valid[1:len(valid)-1] + "]",
	} {
		properties := properties{"ExecStartEx": {Type: "a(sasasttttuii)", Data: json.RawMessage(raw)}}
		if verifyExec(applicationInventory, properties, "publisher", 42) == nil {
			t.Fatal("unverified executable observation admitted")
		}
	}
	properties := properties{"ExecStartEx": {Type: "a(sasasttttuii)", Data: json.RawMessage(valid)}}
	if err := verifyExec(applicationInventory, properties, "publisher", 42); err != nil {
		t.Fatal(err)
	}
}

func TestStreamWorkerExecutableObservationBindsQualificationProgram(t *testing.T) {
	valid := `[["/ardents-stream-qualification",["/ardents-stream-qualification","worker-publisher"],[],1,1,0,0,42,0,0]]`
	observed := properties{"ExecStartEx": {Type: "a(sasasttttuii)", Data: json.RawMessage(valid)}}
	if err := verifyExec(streamInventory, observed, "publisher", 42); err != nil {
		t.Fatal(err)
	}
	if verifyExec(applicationInventory, observed, "publisher", 42) == nil {
		t.Fatal("text inventory admitted the qualification executable")
	}
	text := properties{"ExecStartEx": {Type: "a(sasasttttuii)", Data: json.RawMessage(`[["/ardents-text",["/ardents-text","worker-publisher"],[],1,1,0,0,42,0,0]]`)}}
	if verifyExec(streamInventory, text, "publisher", 42) == nil {
		t.Fatal("stream inventory admitted the ordinary text executable")
	}
}

func TestDocumentWorkerSocketInstancePeer(t *testing.T) {
	for _, tc := range []struct{ instance, pid, uid string }{
		{"0-12-997", "12", "997"},
		{"0-0-12-997", "12", "997"},
		{"0-1-1485_4869-13100", "1485", "13100"},
		{"0-2-1355786_1355630-13100", "1355786", "13100"},
		{"0-18446744073709551615-123-997", "123", "997"}, // 30 bytes
		{"0-1-1_18446744073709551615-1", "1", "1"},
		{"4294967295-4294967295-1", "4294967295", "1"},
	} {
		for _, role := range []string{"reader", "publisher"} {
			name := "ardents-text-" + role + "@" + tc.instance + ".service"
			pid, uid, ok := unitPeer(applicationInventory, name, role)
			if !ok || pid != tc.pid || uid != tc.uid || applicationInventory.user(role) != role[:1] {
				t.Errorf("%s: peer=(%q, %q, %t), user prefix=%q", name, pid, uid, ok, applicationInventory.user(role))
			}
		}
	}
	for _, instance := range []string{
		"0-18446744073709551615-1234-997", // 31 bytes
		"0-18446744073709551616-12-997", "0-1-1_18446744073709551616-1", "4294967296-1-1",
		"0-1-4294967296-997", "0-1-12-4294967296", "0-12_1-997", "0-1-12_0-997",
		"0-01-12-997", "0-1-012-997", "0-1-12_01-997", "0-1-12-0997", "0-1-12_-997",
		"0-1-12_1_2-997", "0-1-unknown-997", "0-1-0-997", "0-1-12-0", "0-1-12-997-1",
	} {
		if validUnit(applicationInventory, "ardents-text-reader@"+instance+".service", "reader") {
			t.Errorf("accepted invalid instance %q", instance)
		}
	}
	if validUnit(streamInventory, "ardents-stream-qualification-reader@0-1-12_34-997.service", "reader") {
		t.Error("changed independent qualification inventory")
	}
}

func TestLiveUnitPathPreservesSocketInstanceIdentity(t *testing.T) {
	const prefix = "/org/freedesktop/systemd1/unit/"
	for name, label := range map[string]string{
		"ardents-endpoint.service":                                 "ardents_2dendpoint_2eservice",
		"ardents-text-reader.socket":                               "ardents_2dtext_2dreader_2esocket",
		"ardents-reader-lifetime@0-12-997.service":                 "ardents_2dreader_2dlifetime_400_2d12_2d997_2eservice",
		"ardents-text-publisher@0-2-1355786_1355630-13100.service": "ardents_2dtext_2dpublisher_400_2d2_2d1355786_5f1355630_2d13100_2eservice",
	} {
		if got := liveUnitPath(name); got != prefix+label {
			t.Errorf("live path for %s = %s, want %s", name, got, prefix+label)
		}
	}
}

func TestLiveManagerSnapshotRefusesAmbiguousProperties(t *testing.T) {
	const property = `"Id":{"type":"s","data":"ardents-endpoint.service"}`
	valid := value{Type: "a{sv}", Data: json.RawMessage(`[{` + property + `,"MainPID":{"type":"u","data":412}}]`)}
	snapshot, err := liveProperties(valid)
	if err != nil || !snapshot.exact("Id", "s", "ardents-endpoint.service") || !snapshot.exact("MainPID", "u", uint32(412)) {
		t.Fatal("typed live service snapshot refused", err)
	}
	for _, malformed := range []string{
		`[{` + property + `,` + property + `}]`, `[{` + property + `},{` + property + `}]`,
		`[{"Id":null}]`, `[{"Id":{"data":"name"}}]`, `[{"Id":{"type":"s"}}]`,
		`[{` + property + `}] null`, `[]`, `{}`,
	} {
		if _, err := liveProperties(value{Type: "a{sv}", Data: json.RawMessage(malformed)}); err == nil {
			t.Fatalf("accepted malformed or ambiguous manager snapshot %s", malformed)
		}
	}
}
