package signing

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReleaseSigningReceivesPriorCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, args := range [][]string{
		{"join", "prepare-release-keys"},
		{"source", "prepare-release-keys"},
	} {
		output := filepath.Join(t.TempDir(), "output")
		var receipt bytes.Buffer
		err := Run(ctx, append(args, output), &receipt)
		if !errors.Is(err, context.Canceled) || receipt.Len() != 0 {
			t.Errorf("%v: error %v, receipt %q", args, err, &receipt)
		}
		if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%v: cancellation touched output: %v", args, err)
		}
	}
}
