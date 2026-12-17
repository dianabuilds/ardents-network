//go:build linux || darwin

package endpointinstalled_test

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type journeyLinkOutput struct {
	body   strings.Builder
	limit  int
	cancel context.CancelFunc
}

func (out *journeyLinkOutput) Write(p []byte) (int, error) {
	if len(p) > out.limit-out.body.Len() {
		out.cancel()
		return 0, io.ErrShortBuffer
	}
	return out.body.Write(p)
}

// Preserve the CLI line, including LF, for the Reader's private file.
// Administration supplies only the comparison value.
func journeyStreamLink(parent context.Context, binary, socket, published string) (string, error) {
	const completed = `{"operation":"application.link","phase":"command","outcome":"completed"}` + "\n"
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	stdout := &journeyLinkOutput{limit: 512 + 1, cancel: cancel}
	stderr := &journeyLinkOutput{limit: len(completed), cancel: cancel}
	cmd := exec.CommandContext(ctx, binary, "link", socket)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil || ctx.Err() != nil || stderr.body.String() != completed {
		return "", errors.New("stream link command failed")
	}
	line := stdout.body.String()
	if published == "" || line != published+"\n" {
		return "", errors.New("stream link did not match the active publication")
	}
	return line, nil
}

func TestJourneyStreamLink(t *testing.T) {
	const owner = "ardents://fixture-owner"
	const valid = "printf 'ardents://fixture-owner\\n'"
	for _, tc := range []struct {
		name, action string
		want         string
	}{
		{"original", valid, owner + "\n"},
		{"refused-after-output", valid + "; exit 1", ""},
		{"empty", "exit 0", ""},
		{"blank", "printf '\\n'", ""},
		{"unterminated", "printf 'ardents://fixture-owner'", ""},
		{"two-lines", valid + "; " + valid, ""},
		{"foreign", "printf 'ardents://fixture-foreign\\n'", ""},
		{"extra-output", valid + "; printf '%0600d' 1", ""},
		{"private-diagnostic", valid + "; printf 'ardents://fixture-secret' >&2", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binary := filepath.Join(t.TempDir(), "publisher")
			script := `#!/bin/sh
[ "$#" = 2 ] && [ "$1" = link ] && [ "$2" = /fixture/admin ] || exit 2
echo '{"operation":"application.link","phase":"command","outcome":"completed"}' >&2
` + tc.action + "\n"
			if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			got, err := journeyStreamLink(t.Context(), binary, "/fixture/admin", owner)
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatal("unexpected link command acceptance or Reader file contents")
			}
			if err != nil && strings.Contains(err.Error(), "fixture") {
				t.Fatal("link failure disclosed private output")
			}
		})
	}
}
