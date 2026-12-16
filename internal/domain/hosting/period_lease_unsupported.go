//go:build !linux && !darwin

package hosting

import (
	"context"
	"os"
)

type hostingLease struct{}

func acquireHostingLease(context.Context, *os.Root) (*hostingLease, error) {
	return nil, ErrUnsupportedPlatform
}

func (*hostingLease) close() error { return ErrUnsupportedPlatform }

func acquireTransactionLease(ctx context.Context, root *os.Root) (*hostingLease, error) {
	return acquireHostingLease(ctx, root)
}

func queuePeriod(context.Context, *os.Root, *periodRequest) (*hostingLease, error) {
	return nil, ErrUnsupportedPlatform
}
