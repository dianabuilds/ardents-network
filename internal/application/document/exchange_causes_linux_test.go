package document_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"

	"github.com/dianabuilds/ardents-network/internal/application/document"
	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

func TestReceiveFileRetainsTransferCauses(t *testing.T) {
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	var staged bytes.Buffer
	for _, scenario := range []struct {
		name     string
		readTail io.Reader
		output   io.Writer
		closeErr error
		stage    error
		causes   []error
	}{
		{"read", iotest.ErrReader(syscall.EIO), &staged, nil, document.ErrReadResponse, []error{syscall.EIO}},
		{"write", strings.NewReader(""), full, nil, document.ErrWriteResponse, []error{syscall.ENOSPC}},
		{"write and close", strings.NewReader(""), full, syscall.EBADF, document.ErrWriteResponse, []error{syscall.ENOSPC, syscall.EBADF}},
		{"short write", strings.NewReader(""), shortStageWriter{}, nil, document.ErrWriteResponse, []error{io.ErrShortWrite}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			done := make(chan endpointstream.Outcome, 1)
			done <- endpointstream.Outcome{Class: endpointstream.CleanClose}
			close(done)
			stream := &responseStream{
				input: io.MultiReader(strings.NewReader("abc"), scenario.readTail),
				done:  done, closeErr: scenario.closeErr,
			}
			err := document.ReceiveFile(t.Context(), stream, scenario.output)
			t.Logf("ReceiveFile returned %v", err)
			if !errors.Is(err, scenario.stage) || (errors.Is(err, document.ErrReadResponse) && errors.Is(err, document.ErrWriteResponse)) {
				t.Errorf("ReceiveFile error %v does not distinguish %v", err, scenario.stage)
			}
			for _, cause := range scenario.causes {
				if !errors.Is(err, cause) {
					t.Errorf("ReceiveFile error %v does not retain %v", err, cause)
				}
			}
			if !stream.closed || !stream.inputClosed || stream.request.Len() != 0 {
				t.Fatal("transfer did not join a single half-closed stream")
			}
		})
	}
	if staged.String() != "abc" {
		t.Fatalf("provisional response before read failure = %q", &staged)
	}
}

type shortStageWriter struct{}

func (shortStageWriter) Write(body []byte) (int, error) { return len(body) - 1, nil }
