//go:build !linux

package worker

import (
	"context"
	"errors"
	"os"
)

// The portable launch checks the parent service first. The unsupported
// manager returns this refusal before any artifact, socket or cleanup pin.
var errNativeUnavailable = errors.New("ordinary Execution native platform is unavailable")

type Artifact struct{}
type Cleanup struct{}
type instanceBinding struct{}

// inventory is the refusal adapter’s empty selector: no inventory is admitted.
type inventory struct{}

func (inventory) socket(string) string { return "" }

var applicationInventory = inventory{}

// listing is the refusal adapter’s empty baseline observation.
type listing struct{}

// The capability steps below refuse with the typed unavailable outcome. The
// portable orchestration calls verifyEndpointService first, so this platform
// returns before any artifact, socket, baseline or cleanup pin is created.
func verifyEndpointService(context.Context) error { return errNativeUnavailable }

func loadArtifact(inventory) (*Artifact, error) { return nil, errNativeUnavailable }

func verifyActivationSocket(context.Context, inventory, string) error {
	return errNativeUnavailable
}

func inspectActivationSocket(inventory, string) (os.FileInfo, error) {
	return nil, errNativeUnavailable
}

func listInstances(context.Context, inventory, string) (listing, error) {
	return listing{}, errNativeUnavailable
}

func selectNewInstance(_, _ listing, _ string) (string, bool, error) {
	return "", false, errNativeUnavailable
}

func observeInstance(context.Context, inventory, string, string) (Instance, error) {
	return Instance{}, errNativeUnavailable
}

func ObserveInstance(context.Context, string, string) (Instance, error) {
	return Instance{}, errNativeUnavailable
}

func NewCleanup(Instance, func(error)) (*Cleanup, error) {
	return nil, errNativeUnavailable
}

func (*Artifact) Verify() error { return errNativeUnavailable }
func (*Cleanup) Close() error   { return errNativeUnavailable }
