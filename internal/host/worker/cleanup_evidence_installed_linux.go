//go:build linux && document_worker_installed

package worker

import (
	"crypto/sha256"
	"errors"
	"os"
)

// CleanupScopeEvidenceID identifies the scoped name for the installed tests'
// independent comparisons. The digest grants no cleanup or process authority.
func (instance Instance) CleanupScopeEvidenceID() [32]byte {
	return sha256.Sum256([]byte(instance.cleanupScope))
}

// cleanupScopeEvidence owns a separate test observation of an original
// kernel directory. Its accessors only open the two read-only evidence files.
type cleanupScopeEvidence struct {
	root *os.Root
}

// OpenCleanupScopeEvidence pins the directory for independent installed
// observations. Production cleanup retains its own original events descriptor.
func (instance Instance) OpenCleanupScopeEvidence() (*cleanupScopeEvidence, error) {
	if !cgroupPath(instance.inv, instance.cleanupScope, instance.Name, instance.Role) {
		return nil, errors.New("document worker cgroup identity is invalid")
	}
	root, err := os.OpenRoot("/sys/fs/cgroup" + instance.cleanupScope)
	if err != nil {
		return nil, err
	}
	return &cleanupScopeEvidence{root: root}, nil
}

func (evidence *cleanupScopeEvidence) Events() (*os.File, error) {
	return evidence.root.Open("cgroup.events")
}

func (evidence *cleanupScopeEvidence) Processes() (*os.File, error) {
	return evidence.root.Open("cgroup.procs")
}

func (evidence *cleanupScopeEvidence) Close() error {
	return evidence.root.Close()
}
