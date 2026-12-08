package administration

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net"
	"time"
)

const (
	// SnapshotTimeout bounds an idle staging exchange and completion after its last byte.
	SnapshotTimeout      = 45 * time.Second
	snapshotRequest      = "stage-v1\n"
	snapshotCommit  byte = 1
	snapshotReady        = "ready\n"
)

var errSnapshotRefused = errors.New("local Service snapshot input refused")

func requestSnapshot(ctx context.Context, path string, stage func(io.ReadWriter) error) (Outcome, error) {
	return requestOperation(ctx, path, func(output io.ReadWriter) error {
		if err := stage(output); err != nil {
			return err
		}
		_, err := output.Write([]byte{snapshotCommit})
		return err
	}, Published, SnapshotTimeout)
}

func beginSnapshot(connection io.ReadWriter, size int64) error {
	var header [len(snapshotRequest) + 8]byte
	copy(header[:], snapshotRequest)
	binary.BigEndian.PutUint64(header[len(snapshotRequest):], uint64(size))
	if _, err := connection.Write(header[:]); err != nil {
		return err
	}
	var response [len(snapshotReady)]byte
	if _, err := io.ReadFull(connection, response[:]); err != nil {
		return err
	}
	if string(response[:]) != snapshotReady {
		return errSnapshotRefused
	}
	return nil
}

func (server *server) handleSnapshot(connection *net.UnixConn, input requestInput) {
	// Publish the terminal response only after the reserved operation joins
	// and releases the admission slot. Receipt permits the next local request.
	response := "unavailable\n"
	defer func() {
		if response != "" {
			writeResponse(connection, response)
		}
	}()
	if server.stageSnapshot == nil {
		return
	}
	// Ordinary withdrawal remains reachable while staging is in progress.
	select {
	case server.snapshots <- struct{}{}:
		defer func() { <-server.snapshots }()
	default:
		return
	}
	var size [8]byte
	if _, err := io.ReadFull(input, size[:]); err != nil {
		return
	}
	length := binary.BigEndian.Uint64(size[:])
	if length > math.MaxInt64 {
		return
	}
	ctx, cancel := context.WithCancel(server.ctx)
	defer cancel()
	input.deadline = time.Now().Add(SnapshotTimeout)
	watchdog := time.AfterFunc(time.Until(input.deadline), cancel)
	defer watchdog.Stop()
	progress := snapshotProgressReader{input, watchdog}
	if err := connection.SetWriteDeadline(input.deadline); err != nil {
		return
	}
	if err := localRequestError(ctx, nil); err != nil {
		return
	}
	if err := server.publishSnapshot(ctx, connection, &progress, int64(length)); err != nil {
		var original interface{ JoinedSnapshotCleanup() error }
		if errors.As(err, &original) {
			if cleanup := original.JoinedSnapshotCleanup(); cleanup != nil {
				server.mu.Lock()
				if server.snapshotCleanup == nil {
					server.snapshotCleanup = cleanup
				}
				server.mu.Unlock()
			}
		}
		if errors.Is(err, errSnapshotUnreadTail) {
			response = ""
		}
		return
	}
	if localRequestError(ctx, nil) == nil {
		response = "published\n"
	}
}

func (server *server) publishSnapshot(ctx context.Context, connection *net.UnixConn, input *snapshotProgressReader, length int64) error {
	receive := func(receiveContext context.Context, output io.Writer) error {
		interrupted := make(chan struct{})
		stop := context.AfterFunc(receiveContext, func() {
			defer close(interrupted)
			_ = connection.CloseRead()
		})
		defer func() {
			if !stop() {
				<-interrupted
			}
		}()
		if err := receiveContext.Err(); err != nil {
			return err
		}
		if _, err := io.WriteString(connection, snapshotReady); err != nil {
			return err
		}
		if err := receiveSnapshotBody(receiveContext, input, output, length); err != nil {
			return err
		}
		if err := localRequestError(receiveContext, nil); err != nil {
			return err
		}
		deadline, ok := ctx.Deadline()
		if !ok {
			deadline = time.Now().Add(SnapshotTimeout)
		}
		return connection.SetWriteDeadline(deadline)
	}
	return server.stageSnapshot(ctx, length, receive)
}

type snapshotProgressReader struct {
	input requestInput
	timer *time.Timer
}

func (r *snapshotProgressReader) Read(p []byte) (int, error) {
	n, err := r.input.Read(p)
	if n > 0 {
		r.recordProgress()
	}
	return n, err
}

func (r *snapshotProgressReader) recordProgress() {
	r.input.deadline = time.Now().Add(SnapshotTimeout)
	r.timer.Reset(time.Until(r.input.deadline))
}

var errSnapshotUnreadTail = errors.New("local Service snapshot surplus exceeds its drain bound")

// receiveSnapshotBody validates the input before the caller can commit its
// staged output. The destination must remain private and provisional.
func receiveSnapshotBody(ctx context.Context, input *snapshotProgressReader, output io.Writer, length int64) error {
	if err := copySnapshotBody(ctx, input, output, length); err != nil {
		return err
	}
	var ending [1]byte
	if _, err := io.ReadFull(input.input, ending[:]); err != nil {
		return err
	}
	if ending[0] != snapshotCommit {
		return errors.New("local Service snapshot commit marker is invalid")
	}
	input.recordProgress()
	// The valid commit marker is the last progress. Use the original socket
	// reader for EOF and refusal cleanup so the drain keeps that deadline and
	// still re-arms pending EOF reads on Windows.
	tail := input.input
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(tail.deadline) {
		tail.deadline = deadline
	}
	if n, err := tail.Read(ending[:]); n != 0 || err != io.EOF {
		if !drainMalformedTail(tail, n, err) {
			return errSnapshotUnreadTail
		}
		return errors.New("local Service snapshot has an invalid tail")
	}
	return nil
}

func copySnapshotBody(ctx context.Context, input io.Reader, output io.Writer, length int64) error {
	var scratch [16 << 10]byte
	defer clear(scratch[:])
	for remaining := length; remaining > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		block := scratch[:min(int64(len(scratch)), remaining)]
		if _, err := io.ReadFull(input, block); err != nil {
			return err
		}
		n, err := output.Write(block)
		if err != nil {
			return err
		}
		if n != len(block) {
			return io.ErrShortWrite
		}
		remaining -= int64(n)
	}
	return ctx.Err()
}
