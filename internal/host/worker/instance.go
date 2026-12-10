package worker

// Instance is one detached original invocation observation. It grants no
// local permission, cleanup completion or right to signal a replacement.
// Equality includes the private platform binding.
type Instance struct {
	inv          inventory
	cleanupScope string
	Name         string
	Role         string
	PID          uint32
	UID          uint32
	Invocation   [16]byte
}
