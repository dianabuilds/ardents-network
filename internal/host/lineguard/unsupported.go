//go:build !linux

package lineguard

import (
	"context"
	"io"
)

func take() (io.Closer, error) { return nil, unavailable }

func HoldTerminal(context.Context, io.Writer) error { return unavailable }

func WatchStop(context.Context) (context.Context, func(), error) { return nil, nil, unavailable }
