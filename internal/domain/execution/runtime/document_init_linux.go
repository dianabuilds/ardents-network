//go:build linux

package runtime

import (
	"context"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
	"github.com/dianabuilds/ardents-network/internal/host/worker"
)

// Fixed bounded document INIT belongs to the document Application. This platform seam performs only that
// destination-free exchange; common launch owns Job, artifact and Grant checks.
func (protocol documentProtocol) initialize(ctx context.Context, attachment *worker.Attachment, nonce [32]byte, role string) error {
	mode := filetransfer.ReaderWorker
	if role == "publisher" {
		mode = filetransfer.PublisherWorker
	} else if role != "reader" {
		return errors.New("execution worker role is invalid")
	}
	if protocol.sourced {
		if mode != filetransfer.PublisherWorker {
			return errors.New("snapshot source requires a Publisher worker")
		}
		return filetransfer.InitializeSnapshotWorker(ctx, attachment, nonce)
	}
	return filetransfer.InitializeWorker(ctx, attachment, mode, nonce, protocol.snapshot)
}
