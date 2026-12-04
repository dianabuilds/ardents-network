//go:build linux

package worker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
)

// listing is a system-manager observation, not a launch receipt.
// Keep failed and activating units too: filtering to active units would let a
// delayed previous activation masquerade as the next job's new worker.
// Instance is one detached original invocation observation. It grants no
// local permission, cleanup completion or right to signal a replacement.
type Instance struct {
	inv        inventory
	Name       string
	Role       string
	Cgroup     string
	PID        uint32
	UID        uint32
	Invocation [16]byte
}

type listing map[string]unitState

type unitState struct {
	Active string
	// pendingStart is proven by the same manager tuple as inactive/dead.
	// It permits waiting for this unit, never readiness or a Grant.
	pendingStart bool
}

func listInstances(ctx context.Context, inv inventory, role string) (listing, error) {
	if role != "reader" && role != "publisher" || os.Getpid() <= 0 || os.Geteuid() <= 0 {
		return nil, errors.New("document worker activation owner is unavailable")
	}
	suffix := "-" + strconv.Itoa(os.Getpid()) + "-" + strconv.Itoa(os.Geteuid()) + ".service"
	answer, err := managerCall(ctx, "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager",
		"ListUnitsByPatterns", "asas", "0", "1", inv.prefix+"-"+role+"@*"+suffix)
	if err != nil {
		return nil, err
	}
	return decodeInstances(inv, answer, role, suffix)
}

func decodeInstances(inv inventory, answer value, role, suffix string) (listing, error) {
	var payload [][][]json.RawMessage
	if answer.Type != "a(ssssssouso)" || json.Unmarshal(answer.Data, &payload) != nil || len(payload) != 1 || payload[0] == nil || len(payload[0]) > 128 {
		return nil, errors.New("document worker activation inventory is unavailable")
	}
	found := make(listing, len(payload[0]))
	for _, entry := range payload[0] {
		var name, state, loaded, substate, jobType, jobPath string
		var jobID uint32
		if len(entry) != 10 || json.Unmarshal(entry[0], &name) != nil || json.Unmarshal(entry[3], &state) != nil ||
			!validUnit(inv, name, role) || !strings.HasSuffix(name, suffix) || state == "" {
			return nil, errors.New("document worker activation inventory is invalid")
		}
		if json.Unmarshal(entry[2], &loaded) != nil || loaded == "" ||
			json.Unmarshal(entry[4], &substate) != nil || substate == "" ||
			json.Unmarshal(entry[7], &jobID) != nil || strings.TrimSpace(string(entry[7])) == "null" ||
			json.Unmarshal(entry[8], &jobType) != nil || strings.TrimSpace(string(entry[8])) == "null" ||
			json.Unmarshal(entry[9], &jobPath) != nil ||
			(jobID == 0 && (jobType != "" || jobPath != "/")) ||
			(jobID != 0 && (jobType == "" || jobPath != "/org/freedesktop/systemd1/job/"+strconv.FormatUint(uint64(jobID), 10))) {
			return nil, errors.New("document worker activation job is unavailable")
		}
		if _, duplicate := found[name]; duplicate {
			return nil, errors.New("document worker activation inventory is ambiguous")
		}
		found[name] = unitState{Active: state, pendingStart: loaded == "loaded" &&
			state == "inactive" && substate == "dead" && jobID != 0 && jobType == "start"}
	}
	return found, nil
}

// selectNewInstance only selects a newly observed unit. Its caller owns a
// serial activation gate from the baseline through joined cleanup on failure;
// a timed-out activation must never release that gate for a replacement job.
func selectNewInstance(before, after listing, candidate string) (name string, active bool, err error) {
	if before == nil || after == nil {
		return "", false, errors.New("document worker activation inventory is absent")
	}
	var selected string
	for name, state := range after {
		if _, old := before[name]; old {
			continue
		}
		if selected != "" {
			return "", false, errors.New("document worker activation inventory contains multiple new units")
		}
		if state.Active != "active" && state.Active != "activating" && !state.pendingStart {
			return "", false, errors.New("document worker activation has no active or pending start")
		}
		selected = name
	}
	if candidate != "" && selected != candidate {
		return "", false, errors.New("document worker activation candidate disappeared or changed")
	}
	return selected, selected != "" && after[selected].Active == "active", nil
}

// ObserveInstance binds manager-owned identity to one live Application worker activation.
// It still grants nothing: exact socket credentials, readiness, current job,
// artifact and a cleanup owner must all be verified before a Principal exists.
func ObserveInstance(ctx context.Context, name, role string) (Instance, error) {
	return observeInstance(ctx, applicationInventory, name, role)
}

// ObserveInstanceStream is the trusted qualification re-observation entry for the
// Stream inventory. Ordinary Application jobs use ObserveInstance; the architecture gate
// restricts Stream callers to the qualification runner (no caller-visible selector).
func ObserveInstanceStream(ctx context.Context, name, role string) (Instance, error) {
	return observeInstance(ctx, streamInventory, name, role)
}

func observeInstance(ctx context.Context, inv inventory, name, role string) (Instance, error) {
	// The fresh version below selects the policy for this complete instance observation.
	if err := verifyActivationSocket(ctx, inv, role); err != nil {
		return Instance{}, err
	}
	unit, service, err := readProperties(ctx, inv, name, role)
	if err != nil {
		return Instance{}, err
	}
	observed := Instance{inv: inv, Name: name, Role: role}
	pid, pidOK := service["MainPID"]
	group, groupOK := service["ControlGroup"]
	id, idOK := unit["InvocationID"]
	if !pidOK || pid.Type != "u" || json.Unmarshal(pid.Data, &observed.PID) != nil ||
		!groupOK || group.Type != "s" || json.Unmarshal(group.Data, &observed.Cgroup) != nil ||
		!idOK || !decodeInvocation(id, &observed.Invocation) {
		return Instance{}, errors.New("document worker invocation is unavailable")
	}
	if observed.Invocation == [16]byte{} || !unit.exact("TriggeredBy", "as", []string{inv.prefix + "-" + role + ".socket"}) {
		return Instance{}, errors.New("document worker socket activation is unavailable")
	}
	version, err := managerVersion(ctx)
	if err != nil {
		return Instance{}, err
	}
	if err := verifyPropertiesVersion(inv, unit, service, name, role, observed.Cgroup, observed.PID, version); err != nil {
		return Instance{}, err
	}
	user := inv.user(role) + strings.TrimSuffix(strings.TrimPrefix(name, inv.prefix+"-"+role+"@"), ".service")
	answer, err := managerCall(ctx, "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager", "LookupDynamicUserByName", "s", user)
	var users []uint32
	if err != nil || answer.Type != "u" || json.Unmarshal(answer.Data, &users) != nil || len(users) != 1 || users[0] < 61184 || users[0] > 65519 || users[0] == uint32(os.Geteuid()) {
		return Instance{}, errors.New("document worker DynamicUser is unavailable")
	}
	observed.UID = users[0]
	return observed, nil
}

// Unlike []byte decoding, this accepts only a complete numeric D-Bus ay
// observation. Base64 strings and null elements are not known identity bytes.
func decodeInvocation(value value, destination *[16]byte) bool {
	if value.Type != "ay" || destination == nil {
		return false
	}
	var parts []json.RawMessage
	if json.Unmarshal(value.Data, &parts) != nil || len(parts) != len(destination) {
		return false
	}
	var decoded [16]byte
	for index, part := range parts {
		parsed, err := strconv.ParseUint(strings.TrimSpace(string(part)), 10, 8)
		if err != nil {
			return false
		}
		decoded[index] = byte(parsed)
	}
	if decoded == [16]byte{} {
		return false
	}
	*destination = decoded
	return true
}
