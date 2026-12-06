package administration

import "context"

// InterfaceVersion is the stable local protocol family shared by Network and
// replaceable Applications.
const InterfaceVersion = "ardents-application-interface-v1"

// Operation is the closed local Service Administration request vocabulary.
type Operation string

const (
	Publish  Operation = "publish"
	Withdraw Operation = "withdraw"

	Published Outcome = "published"
	Withdrawn Outcome = "withdrawn"
)

// Outcome is the closed successful Administration result vocabulary.
type Outcome string

// Interface owns publication and withdrawal without accepting Service,
// Network, Route, credential, key, or transport facts from a caller. Each call
// is one non-retrying operation; nil means the requested transition committed,
// while any error is rendered as unavailable by the server Adapter. The
// local server cancels both operations on shutdown. Withdraw shares the
// socket's absolute request deadline and joins owned cleanup after cancellation.
// Implementations must serialize or reject conflicting transitions.
// A repeated withdrawal must either complete harmlessly or return
// an error; this Interface has no second success outcome in which to hide it.
type Interface interface {
	Publish(context.Context) error
	Withdraw(context.Context) error
}
