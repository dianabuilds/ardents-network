//go:build !linux

package lineguard

import (
	"context"
	"io"
)

func take() (io.Closer, error) { return nil, unavailable }

func WatchStop(context.Context) (context.Context, func(), error) { return nil, nil, unavailable }
