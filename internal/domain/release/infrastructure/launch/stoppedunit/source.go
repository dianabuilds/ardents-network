package stoppedunit

import "github.com/dianabuilds/ardents-network/internal/host/systemd/observation"

// SourceDeclaration checks the loaded Source declaration.
func SourceDeclaration(service observation.Properties, declaration string) bool {
	return matchesCommand(service, "source", "serve-retained", declaration)
}

// SourceStopped checks the fixed stopped Source and its retained roots.
func SourceStopped(unit, service observation.Properties, stateRoot, participation string) bool {
	return matchesStoppedUnit(unit, service, "ardents-source.service", "ardents-source", []string{stateRoot, participation})
}
