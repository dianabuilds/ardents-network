// Package process retains original Linux process observations for Endpoint
// invocation and Source repair. Invocation observes the original proc
// directory, start clock, executable, arguments, credentials, cgroup and
// InvocationID. RetainSelf observes the actual non-root caller.
//
// Source recovery separately checks that no other process retains the original
// Source principal. State still owns retained leases and its original repair
// decision. These observations grant no Release or startup authority. Local
// CLI entry points use the separate interrupt context for joined shutdown.
package process

import "errors"

var errBinding = errors.New("installation process: observation mismatch")
