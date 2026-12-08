package administration

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"path/filepath"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/host/snapshot"
)

var errPublicationSourceRead = errors.New("local publication source read failed")

// PublishLocal imports an explicit snapshot and transfers its bytes through the
// separately authorized Administration connection. It confirms the input after
// two reads and returns only once the publication commits.
func PublishLocal(ctx context.Context, socket, path string) error {
	if ctx == nil || !filepath.IsAbs(socket) || !filepath.IsAbs(path) {
		return endpointstream.ErrInvalidLocalInput
	}
	err := snapshot.SendVerified(ctx, path, math.MaxInt64, func(size int64, copyFile func(io.Writer) error) error {
		_, err := requestSnapshot(ctx, socket, func(output io.ReadWriter) error {
			if err := beginSnapshot(output, size); err != nil {
				return err
			}
			return copyFile(output)
		})
		return err
	})
	if errors.Is(err, snapshot.ErrInvalidInput) {
		return errors.Join(endpointstream.ErrInvalidLocalInput, err)
	}
	if errors.Is(err, snapshot.ErrReadFailed) {
		return errors.Join(errPublicationSourceRead, err)
	}
	return err
}

// PublishFailure reports a local publication failure without naming the file,
// socket, or the Endpoint's private reason for refusing work.
func PublishFailure(err error) string {
	const inspectPublication = " Check the ardents-endpoint service log for the publication stage."
	switch {
	case errors.Is(err, context.Canceled):
		return "publication cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "publication timed out"
	case errors.Is(err, endpointstream.ErrInvalidLocalInput):
		return "publication requires an accessible, unchanged regular file"
	case errors.Is(err, errPublicationSourceRead):
		return "could not read the selected file for publication"
	case errors.Is(err, errSnapshotRefused):
		return "Endpoint did not accept the snapshot for staging." + inspectPublication
	case errors.Is(err, errAdministrationResponse):
		return "Endpoint did not confirm publication." + inspectPublication
	}
	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() {
		return "publication timed out"
	}
	if failure, ok := errors.AsType[*net.OpError](err); ok && failure.Op == "dial" {
		return "could not connect to Endpoint Administration"
	}
	return "publication outcome unknown"
}
