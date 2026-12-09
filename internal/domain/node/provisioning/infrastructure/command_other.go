//go:build !linux

package infrastructure

import (
	"context"
	"errors"
	"io"
)

func Run(context.Context, []string, io.Writer) error {
	return errors.New("infrastructure provisioning requires Linux")
}
