package state

import (
	"os"
	"path/filepath"

	"github.com/dianabuilds/ardents-network/internal/domain/network/state/durable"
)

func openTestDurableRoot(path string) (*durable.Root, error) {
	return durable.Open(path, storageLimits())
}

// stagingLeftover is one entry that an interrupted State transaction leaves
// behind, as the installed roles meet it after a crash.
type stagingLeftover struct {
	Name  string
	Plant func(root string) error
}

var interruptedStateStaging = []stagingLeftover{
	{Name: "epoch-generation-staging", Plant: func(root string) error {
		path := filepath.Join(root, "generations", ".stage-123456")
		if err := os.MkdirAll(filepath.Join(path, "inputs"), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(path, "epoch.bin"), []byte("partial"), 0o600); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(path, "inputs", "0000.bin"), []byte("partial"), 0o600)
	}},
	{Name: "empty-epoch-generation-staging", Plant: func(root string) error {
		return os.Mkdir(filepath.Join(root, "generations", ".stage-123456"), 0o700)
	}},
	{Name: "control-generation-staging", Plant: func(root string) error {
		path := filepath.Join(root, "distribution", "generations", ".stage-123456")
		if err := os.Mkdir(path, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(path, "state.bin"), []byte("partial"), 0o600)
	}},
	{Name: "current-pointer-staging", Plant: func(root string) error {
		return os.WriteFile(filepath.Join(root, ".current-123456"), []byte("x\n"), 0o600)
	}},
	{Name: "control-pointer-staging", Plant: func(root string) error {
		return os.WriteFile(filepath.Join(root, "distribution", ".current-123456"), []byte("x\n"), 0o600)
	}},
	{Name: "closed-profile-staging", Plant: func(root string) error {
		return os.WriteFile(filepath.Join(root, ".closed-profile-123456"), []byte("partial"), 0o600)
	}},
}

// InterruptedStateStagingForTest exposes the staging fixtures to the tests
// of the package's public surface.
var InterruptedStateStagingForTest = interruptedStateStaging
