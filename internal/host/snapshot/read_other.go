//go:build !linux && !darwin

package snapshot

import (
	"context"
	"errors"
	"io"
)

// Read is unavailable outside the Unix-family (Linux and macOS)
// import boundary; every other platform receives the same explicit refusal.
func Read(context.Context, string, int64) ([]byte, error) {
	return nil, errUnavailable
}

var errUnavailable = errors.New("document snapshot import requires the Unix-family platform boundary")

// SendVerified refuses before selecting an output on an unsupported host.
func SendVerified(context.Context, string, int64, func(int64, func(io.Writer) error) error) error {
	return errUnavailable
}
