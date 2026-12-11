package command

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/dianabuilds/ardents-network/internal/domain/custody"
	"github.com/dianabuilds/ardents-network/internal/host/commandoutput"
	"golang.org/x/term"
)

const terminalLineLimit = 1024

// terminalSecretInput confines interactive secret entry to a real terminal.
// It deliberately does not fall back to an argument, environment variable, or
// a stream shared with application data.
type terminalSecretInput struct {
	terminal *os.File
	prompts  io.Writer
}

func (input terminalSecretInput) ReadSecret(ctx context.Context, prompt custody.SecretPrompt) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input.terminal == nil || !term.IsTerminal(int(input.terminal.Fd())) {
		return nil, errors.New("custody secret input requires an interactive terminal")
	}
	value, err := readTerminalLine(ctx, input.terminal, true, func() error {
		_, err := fmt.Fprintf(commandoutput.Writer(ctx, input.prompts), "%s password: ", prompt)
		return err
	})
	report, finish := commandoutput.Final(ctx, input.prompts)
	defer finish()
	_, newlineErr := fmt.Fprintln(report)
	if err = errors.Join(err, newlineErr); err != nil {
		clear(value)
		return nil, fmt.Errorf("read terminal password: %w", err)
	}
	return value, nil
}

func (input terminalSecretInput) Confirm(ctx context.Context, prompt custody.ConfirmationPrompt) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if input.terminal == nil || !term.IsTerminal(int(input.terminal.Fd())) {
		return false, errors.New("custody confirmation requires an interactive terminal")
	}
	confirmation := "replace"
	if prompt == custody.ConfirmationPromptVaultPurge {
		confirmation = "purge"
	}
	raw, err := readTerminalLine(ctx, input.terminal, false, func() error {
		_, err := fmt.Fprintf(commandoutput.Writer(ctx, input.prompts), "confirm %s by typing %s: ", prompt, confirmation)
		return err
	})
	line := string(raw)
	clear(raw)
	if err != nil {
		return false, fmt.Errorf("read terminal confirmation: %w", err)
	}
	return strings.TrimSpace(line) == confirmation, nil
}

func (input terminalSecretInput) ReadServiceRequestCommitment(ctx context.Context) ([32]byte, error) {
	return input.readRequestCommitment(ctx, "service-request", "requesting Endpoint")
}

func (input terminalSecretInput) ReadAdmissionRequestCommitment(ctx context.Context) ([32]byte, error) {
	return input.readRequestCommitment(ctx, "admission-request", "independent approval channel")
}

func (input terminalSecretInput) readRequestCommitment(ctx context.Context, name, source string) ([32]byte, error) {
	if err := ctx.Err(); err != nil {
		return [32]byte{}, err
	}
	if input.terminal == nil || !term.IsTerminal(int(input.terminal.Fd())) {
		return [32]byte{}, errors.New(name + " commitment requires an interactive terminal")
	}
	raw, err := readTerminalLine(ctx, input.terminal, false, func() error {
		_, err := fmt.Fprintf(commandoutput.Writer(ctx, input.prompts), "%s SHA-256 from the %s: ", name, source)
		return err
	})
	line := string(raw)
	clear(raw)
	if err != nil {
		return [32]byte{}, fmt.Errorf("read %s commitment: %w", name, err)
	}
	text := strings.TrimSpace(line)
	decoded, err := hex.DecodeString(text)
	if err != nil || len(text) != 64 || len(decoded) != 32 || hex.EncodeToString(decoded) != text {
		return [32]byte{}, errors.New(name + " commitment must be lowercase SHA-256")
	}
	var commitment [32]byte
	copy(commitment[:], decoded)
	return commitment, nil
}
