//go:build linux || windows

package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

func TestConfirmationLineContentLimit(t *testing.T) {
	for _, size := range []int{1023, 1024, 1025} {
		for _, prefix := range []string{"a", "я"} {
			for _, ending := range []string{"\n", "\r\n"} {
				t.Run(fmt.Sprintf("%d/%s/%q", size, prefix, ending), func(t *testing.T) {
					content := strings.Repeat(prefix, size/len(prefix)) + strings.Repeat("x", size%len(prefix))
					got, err := readSyntheticConfirmationLine(t, context.Background(), content+ending)
					if size > 1024 {
						if err == nil || !strings.Contains(err.Error(), "custody terminal input exceeds bound") || got != nil {
							t.Fatalf("oversize returned %d bytes, %v", len(got), err)
						}
					} else if err != nil || string(got) != content {
						t.Fatalf("returned %d bytes, %v", len(got), err)
					}
				})
			}
		}
	}
}

func TestConfirmationLineIncomplete(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		ctx  context.Context
		want error
	}{{context.Background(), io.EOF}, {ctx, context.Canceled}} {
		got, err := readSyntheticConfirmationLine(t, tc.ctx, "replace")
		if got != nil || !errors.Is(err, tc.want) {
			t.Fatalf("returned %d bytes, %v; want %v", len(got), err, tc.want)
		}
	}
}

func readSyntheticConfirmationLine(t *testing.T, ctx context.Context, input string) ([]byte, error) {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "input")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(input); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	return readTerminalLine(ctx, file, false, nil)
}
