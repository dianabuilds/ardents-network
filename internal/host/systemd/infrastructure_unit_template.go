package systemd

import _ "embed"

//go:embed infrastructure.service.in
var infrastructureTemplate string

// InfrastructureTemplate returns the authenticated unit template bytes.
func InfrastructureTemplate() string { return infrastructureTemplate }
