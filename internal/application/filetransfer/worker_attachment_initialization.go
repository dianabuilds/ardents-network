package filetransfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// workerAttachmentFailure keeps the local I/O error out of rendered diagnostics.
type workerAttachmentFailure struct {
	message string
	cause   error
}

func (failure workerAttachmentFailure) Error() string { return failure.message }
func (failure workerAttachmentFailure) Unwrap() error { return failure.cause }

// InitializeWorker implements the Endpoint side of the fixed local exchange.
// The caller must establish the installed worker and accepted socket before
// sending a snapshot. Readiness is only nonce/digest acknowledgement, never an
// isolation assertion or authority to issue a Principal or Grant.
func InitializeWorker(ctx context.Context, attachment io.ReadWriteCloser, mode WorkerMode, nonce [32]byte, snapshot []byte) error {
	return initializeWorker(ctx, attachment, mode, nonce, snapshot, false)
}

// InitializeSnapshotWorker starts the qualified Publisher with source requests
// over its existing attachment. Initialization carries no file contents.
func InitializeSnapshotWorker(ctx context.Context, attachment io.ReadWriteCloser, nonce [32]byte) error {
	return initializeWorker(ctx, attachment, PublisherWorker, nonce, nil, true)
}

func initializeWorker(ctx context.Context, attachment io.ReadWriteCloser, mode WorkerMode, nonce [32]byte, snapshot []byte, sourced bool) (resultErr error) {
	if ctx == nil || attachment == nil || nonce == [32]byte{} ||
		(mode != ReaderWorker && mode != PublisherWorker && mode != ByteStreamWorker) || len(snapshot) > MaximumBytes ||
		mode != PublisherWorker && len(snapshot) != 0 {
		return errors.New("document worker initialization is invalid")
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("document worker initialization: %w", err)
	}
	cleanupDone := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(cleanupDone); _ = attachment.Close() })
	defer func() {
		if !stop() {
			<-cleanupDone
		}
		if err := ctx.Err(); err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("document worker initialization: %w", err))
		}
	}()
	// Keep the digest and transmitted body in one private immutable observation.
	body := bytes.Clone(snapshot)
	defer clear(body)
	digest := sha256.Sum256(body)
	var header [77]byte
	if sourced {
		copy(header[:8], snapshotWorkerInit)
	} else if mode == ByteStreamWorker {
		copy(header[:8], "ARDSWP01")
	} else {
		copy(header[:8], "ARDTWP01")
	}
	header[8] = byte(mode)
	copy(header[9:41], nonce[:])
	binary.BigEndian.PutUint32(header[41:45], uint32(len(body)))
	copy(header[45:], digest[:])
	if _, err := io.Copy(attachment, io.MultiReader(bytes.NewReader(header[:]), bytes.NewReader(body))); err != nil {
		message := "document worker initialization write was interrupted"
		if errors.Is(err, os.ErrDeadlineExceeded) {
			message = "document worker initialization write timed out"
		}
		return workerAttachmentFailure{message: message, cause: err}
	}
	return readWorkerReadiness(attachment, nonce, digest)
}

func readWorkerReadiness(attachment io.Reader, nonce, digest [32]byte) error {
	// Read one extra byte to reject coalesced unsolicited frames. Short stream
	// reads are valid; each fragment still passes the caller's credential reader.
	var ready [73]byte
	received := 0
	for received < 72 {
		n, err := attachment.Read(ready[received:])
		if n < 0 || n > len(ready)-received {
			return errors.New("document worker readiness is invalid")
		}
		received += n
		if err != nil {
			message := "document worker readiness read was interrupted"
			if errors.Is(err, os.ErrDeadlineExceeded) {
				message = "document worker readiness read timed out"
			}
			return workerAttachmentFailure{message: message, cause: err}
		}
		if n == 0 || received > 72 {
			return errors.New("document worker readiness is interrupted or oversized")
		}
	}
	if string(ready[:8]) != "ARDTWR01" || !bytes.Equal(ready[8:40], nonce[:]) || !bytes.Equal(ready[40:72], digest[:]) {
		return errors.New("document worker readiness is bound to another job")
	}
	return nil
}
