package server

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

// Local outcome delivery gets one second, the same budget used for an AAI4
// capacity refusal. A ready Stream shares that one absolute write deadline
// across its remaining data, directional EOF and terminal frame.
const localOutcomeWriteTimeout = time.Second

// ServeStream owns the established local framing and joins its workers.
// Local callers must authorize the stream before passing it here.
func ServeStream(ctx context.Context, local *net.UnixConn, application endpointstream.Stream, directionalEOF bool) (result error) {
	stop := context.AfterFunc(ctx, func() { _ = application.Close() })
	defer stop()
	defer func() { result = errors.Join(result, application.Close()) }()
	serving, cancel := context.WithCancel(ctx)
	var outcome endpointstream.Outcome
	observed := make(chan struct{})
	go func() {
		defer close(observed)
		outcome = observeStreamOutcome(serving, local, application.Done())
	}()
	var workers sync.WaitGroup
	defer func() {
		cancel()
		// An incomplete frame ends at socket EOF, even while physical Stream
		// cleanup is joining. No further marker can follow that prefix.
		_ = local.Close()
		_ = application.Close()
		workers.Wait()
		<-observed
	}()
	if _, err := local.Write([]byte{1}); err != nil {
		return
	}
	// The sole frame reader can block in Application.Write. Observe full
	// disconnect independently, including after a successful directional EOF.
	workers.Go(func() {
		waitForPeerHangup(serving, local)
		if serving.Err() == nil {
			_ = application.Close()
		}
	})
	workers.Go(func() {
		if readFrames(local, application) != nil {
			_ = application.Close()
		}
	})
	const headerSize = 4
	frame := make([]byte, headerSize+endpointstream.MaximumFrame)
	for {
		read, readErr := application.Read(frame[headerSize:])
		if read > 0 {
			binary.BigEndian.PutUint32(frame, uint32(read))
			data := frame[:headerSize+read]
			if n, err := local.Write(data); err != nil || n != len(data) {
				return
			}
		}
		if readErr != nil {
			if directionalEOF && errors.Is(readErr, io.EOF) {
				if _, err := local.Write([]byte{0, 0, 0, 0}); err != nil {
					return
				}
			}
			break
		}
	}
	<-observed
	if outcome.Class == "" {
		outcome = endpointstream.Outcome{Class: endpointstream.IndeterminateFailure, Reason: "Application Connection ended without an outcome"}
	}
	if err := application.Close(); err != nil && (!directionalEOF || outcome.Class == endpointstream.CleanClose) {
		outcome = endpointstream.Outcome{Class: endpointstream.IndeterminateFailure, Reason: "Application cleanup did not complete"}
	}
	_ = endpointstream.WriteTerminal(local, outcome)
	return result
}

// This observer is the sole receiver of the original terminal result.
// Its deadline interrupts pending writes. ServeStream owns all bytes.
func observeStreamOutcome(ctx context.Context, local *net.UnixConn, done <-chan endpointstream.Outcome) endpointstream.Outcome {
	var outcome endpointstream.Outcome
	select {
	case outcome = <-done:
	case <-ctx.Done():
		select {
		case outcome = <-done:
		default:
			return endpointstream.Outcome{Class: endpointstream.LocalTimeout, Reason: "Endpoint stopped"}
		}
	}
	deadline := time.Now().Add(localOutcomeWriteTimeout)
	if original, ok := ctx.Deadline(); ok && original.Before(deadline) {
		deadline = original
	}
	if err := local.SetWriteDeadline(deadline); err != nil {
		_ = local.Close()
	}
	return outcome
}

func readFrames(reader io.Reader, application interface {
	io.Writer
	CloseInput() error
}) error {
	var header [4]byte
	var payload []byte
	defer func() { clear(payload) }()
	for {
		if _, err := io.ReadFull(reader, header[:]); err != nil {
			return err
		}
		length := binary.BigEndian.Uint32(header[:])
		if length == 0 {
			return application.CloseInput()
		}
		if length > endpointstream.MaximumFrame {
			return errors.New("local Application frame exceeds its bound")
		}
		if payload == nil {
			payload = make([]byte, endpointstream.MaximumFrame)
		}
		data := payload[:length]
		if _, err := io.ReadFull(reader, data); err != nil {
			return err
		}
		n, err := application.Write(data)
		if err != nil {
			return err
		}
		if n != len(data) {
			return io.ErrShortWrite
		}
	}
}

// WriteSetupRefusal writes the refused setup marker and terminal outcome.
func WriteSetupRefusal(writer io.Writer, cause error) error {
	return writeSetupOutcome(writer, classifySetupRefusal(cause))
}

func writeSetupOutcome(writer io.Writer, outcome endpointstream.Outcome) error {
	if _, err := writer.Write([]byte{0}); err != nil {
		return err
	}
	return endpointstream.WriteTerminal(writer, outcome)
}
