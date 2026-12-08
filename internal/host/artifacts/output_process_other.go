//go:build !linux && !darwin

package artifacts

// RunOutputHelper is unavailable on platforms without the Unix output adapter.
func RunOutputHelper([]string) (int, bool) { return 0, false }
