//go:build linux

package worker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"time"

	"github.com/dianabuilds/ardents-network/internal/host/systemd/observation"
	"github.com/dianabuilds/ardents-network/internal/host/systemd/unit"
)

// The calling Endpoint must be the installed system service's main process.
// BindsTo plus After ties each worker to loss of this service, including an
// uncatchable Endpoint exit. Socket EOF alone cannot terminate a hostile fork.
func verifyEndpointService(ctx context.Context) error {
	if ctx == nil {
		return errors.New("document worker Endpoint service is unavailable")
	}
	if runtime.GOARCH != "amd64" {
		return errors.New("unsupported worker architecture")
	}
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return awaitServiceObservation(bounded, observeEndpointService)
}

func awaitServiceObservation(ctx context.Context, observe func(context.Context) error) error {
	if ctx == nil || observe == nil {
		return errors.New("document worker Endpoint service is unavailable")
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	var last error
	for {
		if err := observe(ctx); err == nil {
			return nil
		} else {
			last = err
		}
		select {
		case <-ctx.Done():
			return errors.Join(last, ctx.Err())
		case <-ticker.C:
		}
	}
}

func observeEndpointService(ctx context.Context) error {
	observed, service, err := readFixedUnitProperties(ctx, "ardents-endpoint.service", "Service", managerCall)
	if err != nil {
		return err
	}
	version, err := managerVersion(ctx)
	if err != nil {
		return err
	}
	if !observed.exact("Id", "s", "ardents-endpoint.service") || !observed.exact("ActiveState", "s", "active") {
		return errors.New("document worker Endpoint service is not active")
	}
	if os.Geteuid() == 0 || !service.exact("MainPID", "u", uint32(os.Getpid())) ||
		!service.exact("User", "s", "ardents-endpoint") || !service.exact("Group", "s", "ardents-endpoint") || !unit.StopsWithMain(observation.Properties(service), version) {
		return errors.New("document worker caller is not the Endpoint service")
	}
	return nil
}

// Loaded socket facts are distinct from pinned on-disk artifact bytes. A
// changed effective socket cannot authorize either activation or READY handoff.
func verifyActivationSocket(ctx context.Context, inv inventory, role string) error {
	if ctx == nil || role != "reader" && role != "publisher" {
		return errors.New("worker activation socket observation is unavailable")
	}
	observed, socket, err := readFixedUnitProperties(ctx, inv.prefix+"-"+role+".socket", "Socket", managerCall)
	if err != nil {
		return err
	}
	if err := unit.VerifyListeningSocketAt(observation.Properties(observed), observation.Properties(socket), role, inv.prefix+"-"+role+".socket", inv.socket(role)); err != nil {
		return errors.New("document worker effective activation socket differs")
	}
	return nil
}

func unitAfterEndpoint(unit properties) bool {
	value, ok := unit["After"]
	var units []string
	if !ok || value.Type != "as" || json.Unmarshal(value.Data, &units) != nil {
		return false
	}
	for _, name := range units {
		if name == "ardents-endpoint.service" {
			return true
		}
	}
	return false
}

func decodeManagerVersion(answer value) uint16 {
	var variants []value
	var version string
	if answer.Type != "v" || json.Unmarshal(answer.Data, &variants) != nil || len(variants) != 1 ||
		variants[0].Type != "s" || json.Unmarshal(variants[0].Data, &version) != nil {
		return 0
	}
	return unit.ManagerMajor(version)
}

func managerVersion(ctx context.Context) (uint16, error) {
	if ctx == nil {
		return 0, errors.New("document worker systemd version unavailable")
	}
	answer, err := managerCall(ctx, "/org/freedesktop/systemd1", "org.freedesktop.DBus.Properties", "Get", "ss", "org.freedesktop.systemd1.Manager", "Version")
	if err != nil {
		return 0, err
	}
	version := decodeManagerVersion(answer)
	if version == 0 {
		return 0, errors.New("document worker systemd version unavailable")
	}
	return version, nil
}
