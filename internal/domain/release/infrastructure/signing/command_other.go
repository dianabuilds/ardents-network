//go:build !linux

package signing

import (
	"context"
	"errors"
	"io"
)

func Run(context.Context, []string, io.Writer) error {
	return errors.New("infrastructure Release signing requires Linux")
}
