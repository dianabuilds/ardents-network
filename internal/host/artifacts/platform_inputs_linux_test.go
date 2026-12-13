//go:build linux

package artifacts

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestCompareExecutable(t *testing.T) {
	raw := bytes.Repeat([]byte("abcd"), 16384)
	failure := errors.New("terminal read")
	for _, tt := range []struct {
		name  string
		input io.Reader
		want  error
	}{
		{"fragmented", iotest.HalfReader(bytes.NewReader(raw)), nil},
		{"final data with EOF", iotest.DataErrReader(bytes.NewReader(raw)), nil},
		{"short", bytes.NewReader(raw[:len(raw)-1]), ErrInput},
		{"extra", io.MultiReader(bytes.NewReader(raw), strings.NewReader("x")), ErrInput},
		{"terminal error", iotest.DataErrReader(io.MultiReader(bytes.NewReader(raw), iotest.ErrReader(failure))), ErrInput},
		{"last byte", io.MultiReader(bytes.NewReader(raw[:len(raw)-1]), strings.NewReader("x")), ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := compareExecutable(tt.input, raw); err != tt.want {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}
