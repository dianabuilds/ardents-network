package stoppedunit

import "github.com/dianabuilds/ardents-network/internal/host/systemd/observation"

// NodeDeclaration checks the retained declaration bound to a Node role.
func NodeDeclaration(service observation.Properties, declaration string, role string) bool {
	return matchesCommand(service, "node", role, "--retained-config", declaration)
}

// NodeStopped checks the fixed stopped unit and its retained writable roots.
func NodeStopped(unit, service observation.Properties, writableRoots []string, role string) bool {
	return matchesStoppedUnit(unit, service, "ardents-"+role+".service", "ardents-node", writableRoots)
}
