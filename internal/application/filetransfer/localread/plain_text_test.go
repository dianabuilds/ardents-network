package localread

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
)

func TestPlainTextEscapesControlsBeforePresentation(t *testing.T) {
	body := []byte("text\n\t\x00\x08\x0d\x1b\x7f\u0085\u009b\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069 https://example.invalid/ Привет")
	want := "text\n\t\\u0000\\u0008\\u000d\\u001b\\u007f\\u0085\\u009b\\u061c\\u200e\\u200f\\u202a\\u202b\\u202c\\u202d\\u202e\\u2066\\u2067\\u2068\\u2069 https://example.invalid/ Привет"
	var output bytes.Buffer
	if err := presentStaged(t.Context(), &output, bytes.NewReader(body)); err != nil || output.String() != want {
		t.Fatalf("safe presentation = %q, %v", output.String(), err)
	}
}

func TestPlainTextFinalReadCancellationPreventsFlush(t *testing.T) {
	readFailure := errors.New("presentation read failed")
	for _, readErr := range []error{io.EOF, readFailure} {
		t.Run(readErr.Error(), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			input := io.MultiReader(strings.NewReader("text\n\x1b"), finalPresentationRead{
				cancel: cancel,
				err:    readErr,
			})
			want := readFailure
			if readErr == io.EOF {
				want = context.Canceled
			}
			var output bytes.Buffer
			err := writeEscapedText(ctx, &output, input)
			if err != want || output.Len() != 0 {
				t.Fatalf("final read produced %q, %v; want empty output and %v", output.String(), err, want)
			}
		})
	}
}

type finalPresentationRead struct {
	cancel context.CancelFunc
	err    error
}

func (r finalPresentationRead) Read([]byte) (int, error) {
	r.cancel()
	return 0, r.err
}

func TestPlainTextRejectsInvalidCompleteBodyBeforeOutput(t *testing.T) {
	for _, body := range [][]byte{{0xff}, []byte("valid prefix\xff")} {
		var output bytes.Buffer
		if err := presentStaged(t.Context(), &output, bytes.NewReader(body)); err == nil || output.Len() != 0 {
			t.Fatal("invalid body reached presentation")
		}
	}
	if err := presentStaged(t.Context(), nil, bytes.NewReader(nil)); err == nil {
		t.Fatal("missing presentation output accepted")
	}
}

func TestPlainTextBoundsExpansionAndReportsOutputFailure(t *testing.T) {
	body := bytes.Repeat([]byte{0}, filetransfer.MaximumBytes+1)
	var output bytes.Buffer
	if err := presentStaged(t.Context(), &output, bytes.NewReader(body)); err != nil || output.Len() != 6*(filetransfer.MaximumBytes+1) ||
		strings.Trim(output.String(), "\\u0") != "" {
		t.Fatal("maximum control-only document was not bounded and escaped")
	}
	if err := presentStaged(t.Context(), rejectPresentation{}, bytes.NewReader([]byte("ok"))); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("presentation lost output failure")
	}
}

type rejectPresentation struct{}

func (rejectPresentation) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
