//go:build !linux && !darwin && !windows

package commandoutput

// RunHelper is unavailable on platforms without the native output adapter.
func RunHelper([]string) (int, bool) { return 0, false }
