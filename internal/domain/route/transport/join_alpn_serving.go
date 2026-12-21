//go:build !join_limits

package transport

// ClosedJoinRoleALPN pins the serving A inner data JOIN TLS protocol.
const ClosedJoinRoleALPN = ClosedRouteProfile + "-data-join-2"
