//go:build !linux

package lineguard

import (
	"context"
	"io"
	"net"
)

func TakePorts(int) (*Ports, error) { return nil, errUnavailable }

func take() (io.Closer, error) { return nil, errUnavailable }

func HoldTerminal(context.Context, io.Writer) error { return errUnavailable }

func WatchStop(context.Context) (context.Context, func(), error) { return nil, nil, errUnavailable }

func Operate(context.Context) error { return errUnavailable }

func EndpointPort() (net.Conn, uint64, error) { return nil, 0, nil }
