//go:build endpoint_pair_native

package releasefixture

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestColdPairDistribution builds only a disposable fixture. Each launch
// generates its own signing keys, unrelated to installed Release roots.
func TestColdPairDistribution(t *testing.T) {
	dir := os.Getenv("ARDENTS_PAIR_FIXTURE_DIR")
	if !filepath.IsAbs(dir) {
		t.Fatal("absolute disposable fixture directory required")
	}
	read := func(name string) []byte {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	at := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	authority := NewReleaseAuthority(t, at.Add(365*24*time.Hour), InfrastructureScope{Reference: at, Environment: "alpha", Network: "isolated-authorization"})
	_, pin, _ := InfrastructureDistribution(t, dir, read("ardents-next"), authority, 1, nil, "authorization", read("infrastructure.service.in"))
	if err := os.WriteFile(filepath.Join(dir, "inventory.pin"), []byte(pin), 0600); err != nil {
		t.Fatal(err)
	}
}
