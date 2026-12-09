package plan

import "github.com/dianabuilds/ardents-network/internal/host/pathsyntax"

// IndependentRoots checks the declared State root together with the role roots.
func (network Network) IndependentRoots(roots ...string) bool {
	return pathsyntax.DisjointRoots(append([]string{network.Root}, roots...)...)
}
