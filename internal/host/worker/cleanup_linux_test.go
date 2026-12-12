//go:build linux

package worker

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestDocumentWorkerCgroupPathRejectsTraversalAndForeignUnits(t *testing.T) {
	name := "ardents-text-reader@0-12-997.service"
	for _, group := range []string{"", "/" + name, "/system.slice/../" + name, "/system.slice//" + name,
		"/system.slice/" + name + "/child", "/system.slice/other.service", "/system.slice/\n" + name} {
		if cgroupPath(applicationInventory, group, name, "reader") {
			t.Fatalf("foreign cgroup path accepted: %q", group)
		}
	}
	if !cgroupPath(applicationInventory, "/system.slice/"+name, name, "reader") {
		t.Fatal("installed worker cgroup path refused")
	}
	if cgroupPath(applicationInventory, "/system.slice/foreign.scope/"+name, name, "reader") {
		t.Fatal("nested foreign document worker cgroup accepted")
	}
	streamName := "ardents-stream-qualification-reader@0-12-997.service"
	const qualificationRoot = "/ardents.slice/ardents-qualification.slice/ardents-qualification-owner.slice/"
	// The ordinary text inventory must never admit a qualification unit, even
	// under the qualification root: inventory selection is not caller-visible.
	for _, group := range []string{"/system.slice/" + streamName, qualificationRoot + streamName,
		"/foreign" + qualificationRoot + streamName, qualificationRoot + "nested/" + streamName} {
		if cgroupPath(applicationInventory, group, streamName, "reader") {
			t.Fatalf("foreign qualification cgroup path accepted: %q", group)
		}
	}
	if !cgroupPath(streamInventory, qualificationRoot+streamName, streamName, "reader") {
		t.Fatal("installed qualification worker cgroup path refused")
	}
	for _, group := range []string{"/system.slice/" + streamName, "/foreign" + qualificationRoot + streamName,
		qualificationRoot + "nested/" + streamName, qualificationRoot + name, "/system.slice/" + name} {
		if cgroupPath(streamInventory, group, streamName, "reader") {
			t.Fatalf("foreign stream cgroup path accepted: %q", group)
		}
	}
}

func TestDocumentWorkerCleanupRejectsChangedOrUnknownInvocation(t *testing.T) {
	instance, unit, service := cleanupObservation(t)
	if !sameCleanupInstance(instance, unit, service) {
		t.Fatal("exact live cleanup invocation refused")
	}
	for _, test := range []struct {
		unit                bool
		key, signature, raw string
	}{
		{true, "InvocationID", "ay", `[2,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]`},
		{true, "LoadState", "s", `"not-found"`},
		{true, "Id", "s", `"ardents-text-reader@1-12-997.service"`},
		{false, "MainPID", "u", `99`}, {false, "MainPID", "u", ` null `},
		{false, "ControlGroup", "s", ` null `}, {false, "ControlGroup", "s", `"/system.slice/foreign.service"`},
		{false, "Delegate", "b", `true`}, {false, "Delegate", "b", `null`},
		{false, "KillMode", "s", `"process"`}, {false, "TimeoutStopUSec", "t", `0`},
		{false, "Restart", "s", `"always"`}, {false, "ExecStop", "a(sasbttttuii)", `null`},
	} {
		instance, unit, service := cleanupObservation(t)
		properties := service
		if test.unit {
			properties = unit
		}
		properties[test.key] = value{Type: test.signature, Data: json.RawMessage(test.raw)}
		if sameCleanupInstance(instance, unit, service) {
			t.Fatalf("cleanup accepted altered %s", test.key)
		}
	}
	service["MainPID"] = value{Type: "u", Data: json.RawMessage(`0`)}
	service["ControlGroup"] = value{Type: "s", Data: json.RawMessage(`""`)}
	if !sameCleanupInstance(instance, unit, service) {
		t.Fatal("same invocation after initial PID exit was lost")
	}
}

func cleanupObservation(t *testing.T) (Instance, properties, properties) {
	t.Helper()
	instance := Instance{inv: applicationInventory, Name: "ardents-text-reader@0-12-997.service", Role: "reader", PID: 42, UID: 61234, Invocation: [16]byte{1}}
	instance.cleanupScope = "/system.slice/" + instance.Name
	value := func(signature string, data any) value {
		body, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		return value{Type: signature, Data: body}
	}
	unit := properties{"Id": value("s", instance.Name), "LoadState": value("s", "loaded"),
		"InvocationID": value("ay", []int{1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})}
	service := properties{"MainPID": value("u", instance.PID), "ControlGroup": value("s", instance.cleanupScope),
		"Restart": value("s", "no"), "KillMode": value("s", "control-group"), "Delegate": value("b", false),
		"TimeoutStopUSec": value("t", uint64(2_000_000)), "ExecStop": value("a(sasbttttuii)", []any{}), "ExecStopPost": value("a(sasbttttuii)", []any{})}
	return instance, unit, service
}

func TestStreamWorkerCleanupBindsOnlyQualificationInvocation(t *testing.T) {
	instance, unit, service := cleanupObservation(t)
	instance.inv = streamInventory
	instance.Name = "ardents-stream-qualification-reader@0-12-997.service"
	instance.cleanupScope = "/ardents.slice/ardents-qualification.slice/ardents-qualification-owner.slice/" + instance.Name
	unit["Id"] = value{Type: "s", Data: json.RawMessage(`"` + instance.Name + `"`)}
	service["ControlGroup"] = value{Type: "s", Data: json.RawMessage(`"` + instance.cleanupScope + `"`)}
	if !sameCleanupInstance(instance, unit, service) {
		t.Fatal("exact live qualification cleanup invocation refused")
	}
	// Cleanup ownership never crosses inventories: a qualification instance
	// cannot join the ordinary text invocation, and a text unit identity is
	// not admitted under the stream inventory.
	textInstance, textUnit, textService := cleanupObservation(t)
	if sameCleanupInstance(instance, textUnit, textService) {
		t.Fatal("qualification cleanup accepted the ordinary text invocation")
	}
	textInstance.inv = streamInventory
	if sameCleanupInstance(textInstance, unit, service) {
		t.Fatal("stream inventory accepted a text unit identity")
	}
}

func TestDocumentWorkerCleanupFailureCannotBecomeSuccessOnRepeat(t *testing.T) {
	owner := &Cleanup{}
	first := owner.Close()
	if first == nil || owner.Close() != first {
		t.Fatal("missing cleanup identity became reusable after failure")
	}
}

func TestDocumentWorkerCleanupJoinsOriginalCgroupAfterInvocationChange(t *testing.T) {
	instance, unit, service := cleanupObservation(t)
	unit["InvocationID"] = value{Type: "ay", Data: json.RawMessage(`[2,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]`)}
	owner := &Cleanup{instance: instance}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	reads, stops := 0, 0
	err := owner.joinObserved(ctx,
		func(*os.File) (bool, bool, error) {
			reads++
			return false, reads == 1, nil
		},
		func(context.Context, string, string) (properties, properties, error) {
			return unit, service, nil
		},
		func(context.Context, string, string) error {
			stops++
			return nil
		})
	if err == nil || err.Error() != "document worker cleanup invocation changed" {
		t.Fatalf("changed invocation result: %v", err)
	}
	if reads < 2 || stops != 0 {
		t.Fatalf("original cgroup observations=%d, replacement stops=%d", reads, stops)
	}
}

func TestDocumentWorkerCleanupWaitsForRemovalWithoutManager(t *testing.T) {
	const timeout = 8 * time.Second
	readErr := errors.New("pinned events read failed")
	for _, tc := range []struct {
		name         string
		removedAt    time.Duration
		readErrorAt  time.Duration
		wantReturn   time.Duration
		initialError bool
		wantTimeout  bool
	}{
		{name: "empty then removed", removedAt: 110 * time.Millisecond, wantReturn: 120 * time.Millisecond},
		{name: "stays empty", wantReturn: timeout, wantTimeout: true},
		{name: "empty then read fails", readErrorAt: 70 * time.Millisecond, wantReturn: 80 * time.Millisecond},
		{name: "read returns removal after deadline", removedAt: timeout + time.Millisecond, wantReturn: timeout + time.Millisecond, wantTimeout: true},
		{name: "initial read fails before removal", initialError: true, removedAt: 110 * time.Millisecond, wantReturn: 120 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctx, cancel := context.WithTimeout(t.Context(), timeout)
				defer cancel()
				pin := new(os.File)
				var first error
				var reports int
				owner := &Cleanup{events: pin, firstFailure: func(err error) {
					first = err
					reports++
				}}
				emptySeen := false
				err := owner.joinObserved(ctx, func(file *os.File) (bool, bool, error) {
					if file != pin {
						t.Fatal("cleanup changed the pinned events descriptor")
					}
					elapsed := time.Since(start)
					if tc.initialError && elapsed == 0 && first == nil {
						return false, false, readErr
					}
					// A read begun before expiry can return after the deadline.
					if tc.removedAt > timeout && elapsed == timeout-20*time.Millisecond {
						time.Sleep(tc.removedAt - elapsed)
						elapsed = time.Since(start)
					}
					switch {
					case tc.readErrorAt > 0 && elapsed >= tc.readErrorAt:
						return false, false, readErr
					case tc.removedAt > 0 && elapsed >= tc.removedAt:
						return true, false, nil
					case elapsed < 20*time.Millisecond:
						return false, true, nil
					default:
						emptySeen = true
						return false, false, nil
					}
				}, func(context.Context, string, string) (properties, properties, error) {
					return nil, nil, errors.New("manager unavailable")
				}, func(context.Context, string, string) error {
					t.Fatal("requested Stop without the original invocation")
					return nil
				})
				if elapsed := time.Since(start); elapsed != tc.wantReturn || !emptySeen {
					t.Fatalf("join returned at %v, want %v after observing empty: %v", elapsed, tc.wantReturn, err)
				}
				switch {
				case tc.initialError:
					if first != readErr || !errors.Is(err, readErr) || reports != 1 {
						t.Fatalf("initial error lost: reports=%d first=%v result=%v", reports, first, err)
					}
				case tc.readErrorAt > 0:
					if !errors.Is(first, readErr) || !errors.Is(err, readErr) || reports != 1 {
						t.Fatalf("read error lost: reports=%d first=%v result=%v", reports, first, err)
					}
				case tc.wantTimeout:
					if err == nil || first != err || reports != 1 || !strings.Contains(err.Error(), "cgroup cleanup did not complete") {
						t.Fatalf("deadline failure: reports=%d first=%v result=%v", reports, first, err)
					}
				default:
					if err != nil || reports != 0 {
						t.Fatalf("verified removal: reports=%d result=%v", reports, err)
					}
				}
			})
		})
	}
}

func TestDocumentWorkerCleanupAcceptsOriginalCgroupRemovalWithoutManager(t *testing.T) {
	instance, _, _ := cleanupObservation(t)
	owner := &Cleanup{instance: instance}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	reads := 0
	err := owner.joinObserved(ctx,
		func(*os.File) (bool, bool, error) {
			reads++
			return reads == 2, reads == 1, nil
		},
		func(context.Context, string, string) (properties, properties, error) {
			return nil, nil, errors.New("manager unavailable")
		},
		func(context.Context, string, string) error {
			t.Fatal("replacement stop requested")
			return nil
		})
	if err != nil || reads != 2 {
		t.Fatalf("removed original cgroup: observations=%d, result=%v", reads, err)
	}
}

func TestDocumentWorkerCleanupUnknownOriginalObservationFails(t *testing.T) {
	instance, unit, service := cleanupObservation(t)
	unit["InvocationID"] = value{Type: "ay", Data: json.RawMessage(`[2,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]`)}
	owner := &Cleanup{instance: instance}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	unknown := errors.New("unknown pinned cgroup observation")
	reads := 0
	err := owner.joinObserved(ctx,
		func(*os.File) (bool, bool, error) {
			reads++
			if reads > 1 {
				return false, false, unknown
			}
			return false, true, nil
		},
		func(context.Context, string, string) (properties, properties, error) {
			return unit, service, nil
		},
		func(context.Context, string, string) error {
			t.Fatal("replacement stop requested")
			return nil
		})
	if !errors.Is(err, unknown) || reads != 2 {
		t.Fatalf("unknown original cgroup: observations=%d, result=%v", reads, err)
	}
}

func TestDocumentWorkerCleanupLiveOriginalCgroupHasFiniteJoin(t *testing.T) {
	instance, unit, service := cleanupObservation(t)
	unit["InvocationID"] = value{Type: "ay", Data: json.RawMessage(`[2,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]`)}
	owner := &Cleanup{instance: instance}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Millisecond)
	defer cancel()
	reads := 0
	err := owner.joinObserved(ctx,
		func(*os.File) (bool, bool, error) {
			reads++
			return false, true, nil
		},
		func(context.Context, string, string) (properties, properties, error) {
			return unit, service, nil
		},
		func(context.Context, string, string) error {
			t.Fatal("replacement stop requested")
			return nil
		})
	if err == nil || !strings.Contains(err.Error(), "document worker cgroup cleanup did not complete") || reads < 2 {
		t.Fatalf("live original cgroup: observations=%d, result=%v", reads, err)
	}
}

func TestLifetimeRefusalRetainsOriginalCleanupBeforeReady(t *testing.T) {
	events, err := os.CreateTemp(t.TempDir(), "cgroup.events")
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	if _, err := events.WriteString("populated 1\n"); err != nil {
		t.Fatal(err)
	}
	instance, _, _ := cleanupObservation(t)
	refusal := errors.New("original lifetime service refused attachment")
	synctest.Test(t, func(t *testing.T) {
		var reported error
		owner, err := bindCleanup(instance, events, func(err error) { reported = err },
			func(_ context.Context, got Instance) (*net.UnixConn, error) {
				if got != instance {
					t.Fatal("lifetime acquisition targeted a different worker")
				}
				return nil, refusal
			})
		if owner == nil || !errors.Is(err, refusal) || reported != refusal {
			t.Fatalf("refusal discarded original scope or cause: owner=%p err=%v reported=%v", owner, err, reported)
		}
		start := time.Now()
		joined := owner.Close()
		if elapsed := time.Since(start); elapsed != 8*time.Second || reported != refusal ||
			!strings.Contains(joined.Error(), "cgroup cleanup did not complete") || owner.Close() != joined {
			t.Fatalf("populated cgroup did not retain the bounded join failure: elapsed=%v error=%v", elapsed, joined)
		}
		if _, err := events.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("pinned events descriptor remained open after joined cleanup: %v", err)
		}
	})
}
