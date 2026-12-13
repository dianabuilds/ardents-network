//go:build !linux

package worker

import (
	"context"
	"errors"
)

// ServeLifetime requires the installed Linux service manager and peer credentials.
func ServeLifetime(context.Context, string, string) error {
	return errors.New("worker lifetime service unavailable")
}
