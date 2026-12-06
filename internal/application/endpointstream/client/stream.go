package client

import (
	"fmt"
	"io"
	"net"
	"sync"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

var errOutputAfterTerminal = fmt.Errorf("application stream completed: %w", net.ErrClosed)

type clientTransport interface {
	io.ReadWriteCloser
	CloseWrite() error
}

// client is the local Adapter side of the Connection Interface. Write and
// CloseInput are serialized so the zero-length input-close frame follows every
// accepted data frame. Close and context cancellation instead abort the owned
// transport independently, interrupt in-flight operations, join client-owned
// work, and publish LocalCancellation only after the receiver had its chance to
// complete a verified remote outcome. A failed Write may report only its
// completed payload prefix and is never a clean terminal result.
type client struct {
	connection       clientTransport
	directionalEOF   bool
	stream           *io.PipeReader
	sink             *io.PipeWriter
	writeMu          sync.Mutex
	stateMu          sync.Mutex
	outputOperations sync.WaitGroup
	closing          bool
	terminal         bool
	done             chan endpointstream.Outcome
	receiveDone      chan struct{}
	closeOnce        sync.Once
	inputOnce        sync.Once
	inputClosed      bool
	inputErr         error
	closeErr         error
	stopContext      func() bool
}

func newClientWithStop(transport clientTransport, stopContext func() bool) *client {
	stream, sink := io.Pipe()
	opened := &client{connection: transport, stream: stream, sink: sink,
		done: make(chan endpointstream.Outcome, 1), receiveDone: make(chan struct{}), stopContext: stopContext}
	return opened
}

func (connection *client) Read(destination []byte) (int, error) {
	if connection == nil || connection.stream == nil {
		return 0, net.ErrClosed
	}
	return connection.stream.Read(destination)
}

func (connection *client) Write(source []byte) (int, error) {
	if connection == nil || connection.connection == nil {
		return 0, net.ErrClosed
	}
	if err := connection.beginOperation(); err != nil {
		return 0, err
	}
	defer connection.outputOperations.Done()
	connection.writeMu.Lock()
	defer connection.writeMu.Unlock()
	if connection.inputClosed {
		return 0, net.ErrClosed
	}
	written := 0
	for len(source) > 0 {
		length := min(len(source), endpointstream.MaximumFrame)
		if err := endpointstream.WriteData(connection.connection, source[:length]); err != nil {
			return written, err
		}
		written += length
		source = source[length:]
	}
	return written, nil
}

// Done returns the one bounded terminal outcome.
func (connection *client) Done() <-chan endpointstream.Outcome {
	if connection == nil {
		return nil
	}
	return connection.done
}

// CloseInput completes only the Adapter-to-Service byte direction.
func (connection *client) CloseInput() error {
	if connection == nil {
		return nil
	}
	connection.inputOnce.Do(func() {
		if err := connection.beginOperation(); err != nil {
			connection.inputErr = err
			return
		}
		defer connection.outputOperations.Done()
		connection.writeMu.Lock()
		defer connection.writeMu.Unlock()
		connection.inputClosed = true
		var frame [4]byte
		if _, err := connection.connection.Write(frame[:]); err != nil {
			connection.inputErr = err
			return
		}
		connection.inputErr = connection.connection.CloseWrite()
	})
	return connection.inputErr
}

func (connection *client) beginOperation() error {
	connection.stateMu.Lock()
	defer connection.stateMu.Unlock()
	if connection.closing {
		return net.ErrClosed
	}
	if connection.terminal {
		return errOutputAfterTerminal
	}
	connection.outputOperations.Add(1)
	return nil
}

func (connection *client) isClosing() bool {
	connection.stateMu.Lock()
	defer connection.stateMu.Unlock()
	return connection.closing
}

func (connection *client) publishDone(outcome endpointstream.Outcome) {
	connection.stateMu.Lock()
	defer connection.stateMu.Unlock()
	if connection.terminal {
		return
	}
	// Refuse new output before Done is observable. Already admitted writers
	// remain interruptible by the Dial context until the attachment closes.
	connection.terminal = true
	connection.done <- outcome
	close(connection.done)
}

// Close withdraws only this local Adapter attachment.
func (connection *client) Close() error {
	if connection == nil {
		return nil
	}
	connection.closeOnce.Do(func() {
		connection.stateMu.Lock()
		connection.closing = true
		connection.stateMu.Unlock()
		if connection.stopContext != nil {
			connection.stopContext()
		}
		connection.closeErr = connection.connection.Close()
		_ = connection.stream.Close()
		connection.outputOperations.Wait()
		<-connection.receiveDone
		connection.publishDone(endpointstream.Outcome{Class: endpointstream.LocalCancellation, Reason: "Application Adapter closed the local connection"})
	})
	return connection.closeErr
}
