package lineguard

import (
	"context"
	"errors"
	"io"
)

var errUnavailable = errors.New("managed line unavailable")

// Hold takes the original launcher descriptor and reports custody once.
// Custody is not evidence of a particular tariff, packet or physical join.
// The caller must terminate the process on every return.
func Hold(ctx context.Context, ready io.Writer) error {
	if ctx == nil || ready == nil || ctx.Done() == nil || ctx.Err() != nil {
		return errUnavailable
	}
	lease, err := take()
	if err != nil {
		return err
	}
	return hold(ctx, ready, lease)
}

func hold(ctx context.Context, ready io.Writer, lease io.Closer) (err error) {
	defer func() { err = errors.Join(err, lease.Close()) }()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if n, e := io.WriteString(ready, "LIVE\n"); e != nil || n != 5 {
		return errors.Join(errUnavailable, e)
	}
	<-ctx.Done()
	return ctx.Err()
}
