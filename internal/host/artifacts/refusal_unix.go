//go:build linux || darwin

package artifacts

// Refuse presents the selected public failure without disclosing native details.
func Refuse(cause error, message string) error {
	return &refusal{cause, message}
}

type refusal struct {
	cause   error
	message string
}

func (e *refusal) Error() string { return e.message }
func (e *refusal) Unwrap() error { return e.cause }
