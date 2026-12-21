//go:build join_limits

package transport

// ClosedJoinRoleALPN pins the isolated S inner data JOIN TLS protocol. No
// serving role or Service ALPN changes and no downgrade retry exists.
const ClosedJoinRoleALPN = ClosedRouteProfile + "-data-join-3"
