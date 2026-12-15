//go:build !linux

package lineguard

import "io"

func take() (io.Closer, error) { return nil, unavailable }
