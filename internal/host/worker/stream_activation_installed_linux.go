//go:build linux && amd64 && stream_worker_installed

package worker

import "context"

// ActivateStream is the trusted qualification activation entry for the Stream
// inventory. Ordinary Application jobs use Activate; the architecture gate restricts
// Stream callers to the qualification runner (no caller-visible selector).
func ActivateStream(ctx context.Context, role string) (*Activation, error) {
	return activate(ctx, streamInventory, role)
}

// ObserveInstanceStream is the trusted qualification re-observation entry for the
// Stream inventory. Ordinary Application jobs use ObserveInstance; the architecture gate
// restricts Stream callers to the qualification runner (no caller-visible selector).
func ObserveInstanceStream(ctx context.Context, name, role string) (Instance, error) {
	return observeInstance(ctx, streamInventory, name, role)
}

// IsStreamQualificationScope checks the fixed qualification scope bound to
// the original observed invocation, for the installed Stream test.
func (instance Instance) IsStreamQualificationScope() bool {
	return instance.inv == streamInventory && cgroupPath(streamInventory, instance.cleanupScope, instance.Name, instance.Role)
}
