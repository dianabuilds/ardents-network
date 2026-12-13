//go:build linux

package worker

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/dianabuilds/ardents-network/internal/host/systemd/observation"
)

// value retains the D-Bus signature: an absent, null or differently
// typed hardening property never becomes a zero-value accepting observation.
type value = observation.Value

type properties observation.Properties

func validUnit(inv inventory, unit, role string) bool {
	_, _, ok := unitPeer(inv, unit, role)
	return ok
}

// unitPeer decodes the AF_UNIX peer recorded by systemd for Accept=yes.
func unitPeer(inv inventory, unit, role string) (pid, uid string, ok bool) {
	if role != "reader" && role != "publisher" {
		return "", "", false
	}
	instance, ok := strings.CutPrefix(unit, inv.prefix+"-"+role+"@")
	if !ok {
		return "", "", false
	}
	instance, ok = strings.CutSuffix(instance, ".service")
	if !ok || (inv == applicationInventory && len(instance) > 30) {
		return "", "", false
	}
	parts := strings.Split(instance, "-")
	switch len(parts) {
	case 3:
		pid, uid = parts[1], parts[2]
	case 4:
		if inv != applicationInventory || !canonicalDecimal(parts[1], 64) {
			return "", "", false
		}
		peer, pidfd, hasPidfd := strings.Cut(parts[2], "_")
		if hasPidfd && (pidfd == "0" || !canonicalDecimal(pidfd, 64)) {
			return "", "", false
		}
		pid, uid = peer, parts[3]
	default:
		return "", "", false
	}
	if !canonicalDecimal(parts[0], 32) || !canonicalDecimal(pid, 32) || pid == "0" ||
		!canonicalDecimal(uid, 32) || uid == "0" {
		return "", "", false
	}
	return pid, uid, true
}

func canonicalDecimal(part string, bits int) bool {
	n, err := strconv.ParseUint(part, 10, bits)
	return err == nil && strconv.FormatUint(n, 10) == part
}

func readProperties(ctx context.Context, inv inventory, unit, role string) (properties, properties, error) {
	if ctx == nil || !validUnit(inv, unit, role) {
		return nil, nil, errors.New("document worker unit identity is invalid")
	}
	return readFixedUnitProperties(ctx, unit, "Service", managerCall)
}

type managerQuery func(context.Context, string, string, string, string, ...string) (value, error)

func readCleanupProperties(ctx context.Context, instance Instance, query managerQuery) (properties, properties, error) {
	if ctx == nil || query == nil || !validUnit(instance.inv, instance.Name, instance.Role) || instance.Invocation == [16]byte{} {
		return nil, nil, errors.New("document worker cleanup identity is invalid")
	}
	// A name path may load a collected unit again without its invocation.
	// The original invocation path only resolves that retained invocation;
	// its disappearance remains unavailable, never a replacement Stop right.
	path := "/org/freedesktop/systemd1/unit/" + hex.EncodeToString(instance.Invocation[:])
	return readPropertiesAtPath(ctx, path, "Service", query)
}

func readFixedUnitProperties(ctx context.Context, unit, kind string, query managerQuery) (properties, properties, error) {
	if (kind != "Service" || !strings.HasSuffix(unit, ".service")) && (kind != "Socket" || !strings.HasSuffix(unit, ".socket")) {
		return nil, nil, errors.New("document worker manager object kind is invalid")
	}
	// PID 1 implements GetAll("") for all interfaces of ONE object. The
	// signed service/socket name fixes the object kind. Reject a repeated
	// property name across interfaces before consulting any policy. The
	// caller still checks every required typed Unit and Service/Socket fact.
	answer, err := query(ctx, liveUnitPath(unit), "org.freedesktop.DBus.Properties", "GetAll", "s", "")
	if err != nil {
		return nil, nil, err
	}
	snapshot, err := liveProperties(answer)
	if err != nil || !snapshot.exact("Id", "s", unit) {
		return nil, nil, errors.New("document worker live manager snapshot is unavailable")
	}
	return snapshot, snapshot, nil
}

// Parse the bounded busctl dictionary once. A map unmarshal would silently
// overwrite same-named properties from different interfaces.
func liveProperties(answer value) (properties, error) {
	invalid := errors.New("invalid live manager properties")
	if answer.Type != "a{sv}" {
		return nil, invalid
	}
	d := json.NewDecoder(bytes.NewReader(answer.Data))
	d.DisallowUnknownFields()
	for _, delimiter := range []json.Delim{'[', '{'} {
		if token, err := d.Token(); err != nil || token != delimiter {
			return nil, invalid
		}
	}
	snapshot := make(properties)
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || name == "" {
			return nil, invalid
		}
		var property value
		if _, duplicate := snapshot[name]; duplicate || d.Decode(&property) != nil || property.Type == "" || len(property.Data) == 0 {
			return nil, invalid
		}
		snapshot[name] = property
	}
	for _, delimiter := range []json.Delim{'}', ']'} {
		if token, err := d.Token(); err != nil || token != delimiter {
			return nil, invalid
		}
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, invalid
	}
	return snapshot, nil
}

// Only fixed installed names or instances admitted by unitPeer reach this
// function. Their alphabet requires four escapes in a D-Bus object label.
// Reading by name can load inactive configuration. Admission requires the
// active unit or original invocation; cleanup uses only the invocation path.
func liveUnitPath(unit string) string {
	return "/org/freedesktop/systemd1/unit/" + unitLabelEscapes.Replace(unit)
}

var unitLabelEscapes = strings.NewReplacer("_", "_5f", "-", "_2d", "@", "_40", ".", "_2e")

func readPropertiesAtPath(ctx context.Context, path, kind string, query managerQuery) (properties, properties, error) {
	unit, err := interfaceProperties(ctx, path, "Unit", query)
	if err != nil {
		return nil, nil, err
	}
	service, err := interfaceProperties(ctx, path, kind, query)
	if err != nil {
		return nil, nil, err
	}
	return unit, service, nil
}

func interfaceProperties(ctx context.Context, path, kind string, query managerQuery) (properties, error) {
	answer, err := query(ctx, path, "org.freedesktop.DBus.Properties", "GetAll", "s", "org.freedesktop.systemd1."+kind)
	var payload []properties
	if err != nil || answer.Type != "a{sv}" || json.Unmarshal(answer.Data, &payload) != nil || len(payload) != 1 || payload[0] == nil {
		return nil, errors.Join(errors.New("document worker effective properties are unavailable"), err)
	}
	return payload[0], nil
}

// managerCall reaches only the installed system manager on the local system
// bus. It is read-only, bounded and noninteractive; no Application supplies an
// executable, environment, bus address, method, signature or object path.
func managerCall(ctx context.Context, path, iface, method, signature string, arguments ...string) (value, error) {
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	commandArguments := []string{"--system", "--json=short", "--no-pager", "call",
		"org.freedesktop.systemd1", path, iface, method, signature}
	commandArguments = append(commandArguments, arguments...)
	command := exec.CommandContext(bounded, "/usr/bin/busctl", commandArguments...)
	command.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	output := &managerOutput{}
	command.Stdout = output
	command.Stderr = io.Discard
	if err := runOriginalCommand(command); err != nil {
		// Keep a bounded, input-free reason while preserving the refusal.
		// The system bus response and stderr are never included in diagnostics.
		if ctx.Err() != nil {
			return value{}, errors.New("document worker system manager query was cancelled")
		}
		if bounded.Err() != nil {
			return value{}, errors.New("document worker system manager query timed out")
		}
		return value{}, errors.New("document worker system manager query failed")
	}
	var answer value
	decoder := json.NewDecoder(bytes.NewReader(output.Bytes()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&answer); err != nil {
		return value{}, errors.New("document worker system manager response is invalid")
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return value{}, errors.New("document worker system manager response has trailing data")
	}
	return answer, nil
}

type managerOutput struct{ buffer bytes.Buffer }

func (output *managerOutput) Bytes() []byte { return output.buffer.Bytes() }

func (output *managerOutput) Write(body []byte) (int, error) {
	if len(body) > (512<<10)-output.buffer.Len() {
		return 0, errors.New("system manager response exceeds its bound")
	}
	return output.buffer.Write(body)
}

func (p properties) exact(name, signature string, expected any) bool {
	return observation.Matches(observation.Properties(p), name, signature, expected)
}
