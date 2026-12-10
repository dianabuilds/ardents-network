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
	// The Endpoint and its two public activation sockets have fixed manager
	// object paths. A name-path read can load inactive configuration. Each
	// caller independently requires the exact active service or listening socket.
	const root = "/org/freedesktop/systemd1/unit/"
	switch unit {
	case "ardents-endpoint.service":
		return readPropertiesAtPath(ctx, root+"ardents_2dendpoint_2eservice", kind, query)
	case "ardents-text-reader.socket":
		return readPropertiesAtPath(ctx, root+"ardents_2dtext_2dreader_2esocket", kind, query)
	case "ardents-text-publisher.socket":
		return readPropertiesAtPath(ctx, root+"ardents_2dtext_2dpublisher_2esocket", kind, query)
	}
	path, err := loadedUnitPath(ctx, unit, query)
	if err != nil {
		return nil, nil, err
	}
	return readPropertiesAtPath(ctx, path, kind, query)
}

func loadedUnitPath(ctx context.Context, unit string, query managerQuery) (string, error) {
	var paths []string
	answer, err := query(ctx, "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager", "GetUnit", "s", unit)
	if err != nil || answer.Type != "o" || json.Unmarshal(answer.Data, &paths) != nil || len(paths) != 1 || !strings.HasPrefix(paths[0], "/org/freedesktop/systemd1/unit/") {
		return "", errors.New("document worker system manager binding is unavailable")
	}
	return paths[0], nil
}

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
