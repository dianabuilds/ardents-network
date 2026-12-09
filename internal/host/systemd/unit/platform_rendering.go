package unit

import (
	"bytes"
	"strings"

	"github.com/dianabuilds/ardents-network/internal/encoding/hex32"
	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

func platformCheckArgs(program, manifest, pin string) []string {
	return []string{program, "platform", "check", manifest, pin}
}

// RenderPlatform adds the exact privileged check to the enrolled unit body.
func RenderPlatform(base []byte, program, manifest, pin string) ([]byte, error) {
	if !pathsyntax.LiteralPOSIXPath(program) || !pathsyntax.LiteralPOSIXPath(manifest) ||
		!hex32.Valid(pin) || bytes.Contains(base, []byte("ExecStartPre=")) {
		return nil, ErrBinding
	}
	pre := "ExecStartPre=+:" + strings.Join(platformCheckArgs(program, manifest, pin), " ") + "\n"
	rendered := bytes.Replace(base, []byte("ExecStart="), []byte(pre+"ExecStart="), 1)
	if bytes.Equal(rendered, base) {
		return nil, ErrBinding
	}
	return rendered, nil
}
