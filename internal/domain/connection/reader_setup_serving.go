//go:build !connection_limits

package connection

import "context"

// runInitiatorRouteSetup keeps the serving A concurrent Submission/JOIN setup
// unchanged.
func runInitiatorRouteSetup(setup context.Context, interrupt func() error, submit func(context.Context) error, openJoin func() error) error {
	return runInitiatorSetupFlights(setup, interrupt, submit, openJoin)
}
