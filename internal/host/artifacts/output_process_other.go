//go:build !linux && !darwin && !windows

package artifacts

// RunOutputHelper is unavailable on platforms without the native output adapter.
func RunOutputHelper([]string) (int, bool) { return 0, false }
