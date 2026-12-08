package localread_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

const privateOutcomeReason = "private fixture detail"

func TestDocumentReadProjectsOutcomeAtOpenAndDone(t *testing.T) {
	binary := buildArdentsNext(t)
	const unavailable = "document operation unavailable"
	scenarios := []struct {
		class      endpointstream.OutcomeClass
		open, done string
	}{
		{endpointstream.LocalTimeout, "read timed out", "read timed out"},
		{endpointstream.CapacityUnavailable, "document capacity unavailable", "document capacity unavailable"},
		{endpointstream.IndeterminateFailure, "connection outcome unknown", "connection outcome unknown"},
		{endpointstream.LocalCancellation, "read cancelled", unavailable},
		{endpointstream.LocalFailure, "local connection failed", unavailable},
		{endpointstream.ServiceUnavailable, unavailable, unavailable},
		{"fixture private class", unavailable, unavailable},
		{endpointstream.CleanClose, unavailable, ""},
	}
	t.Run("Open", func(t *testing.T) {
		for _, scenario := range scenarios {
			t.Run(string(scenario.class), func(t *testing.T) {
				peer := &refusingDocumentReadPeer{outcome: endpointstream.Outcome{Class: scenario.class, Reason: privateOutcomeReason}}
				assertDocumentReadCommand(t, binary, documentReadSocket(t, peer), "", scenario.open)
				if opens := peer.opens.Load(); opens != 1 {
					t.Fatalf("opens=%d, want 1", opens)
				}
			})
		}
	})
	t.Run("Done", func(t *testing.T) {
		for _, scenario := range scenarios {
			t.Run(string(scenario.class), func(t *testing.T) {
				peer := &documentReadPeer{response: []byte("abc"), class: scenario.class, reason: privateOutcomeReason}
				var output string
				if scenario.class == endpointstream.CleanClose {
					output = "abc"
				}
				assertDocumentReadCommand(t, binary, documentReadSocket(t, peer), output, scenario.done)
				if opens, sent := peer.opens.Load(), peer.requestBytes.Load(); opens != 1 || sent != 0 {
					t.Fatalf("opens=%d, request bytes=%d, want 1 and 0", opens, sent)
				}
			})
		}
	})
}

func TestDocumentReadWithholdsResponseWithoutTerminalFrame(t *testing.T) {
	binary := buildArdentsNext(t)
	socket := filepath.Join(t.TempDir(), "local.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	delivery := make(chan error, 1)
	go func() { delivery <- sendDocumentWithoutTerminal(listener) }()
	t.Cleanup(func() {
		listener.Close()
		if err := <-delivery; err != nil {
			t.Errorf("incomplete peer exchange: %v", err)
		}
	})
	assertDocumentReadCommand(t, binary, socket, "", "document operation unavailable")
}

func sendDocumentWithoutTerminal(listener *net.UnixListener) error {
	conn, err := listener.AcceptUnix()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	request, err := endpointstream.ReadRequest(conn)
	if err != nil {
		return err
	}
	if request != (endpointstream.Request{Destination: endpointstream.TargetLink, Value: "fixture-link"}) {
		return errors.New("unexpected destination in fixture request")
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		return err
	}
	var eof [4]byte
	if _, err := io.ReadFull(conn, eof[:]); err != nil {
		return err
	}
	if eof != [4]byte{} {
		return fmt.Errorf("expected input EOF frame, got %x", eof)
	}
	if err := endpointstream.WriteData(conn, []byte("abc")); err != nil {
		return err
	}
	_, err = conn.Write(eof[:])
	return err
}

func assertDocumentReadCommand(t *testing.T, binary, socket, wantOutput, failure string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "read", socket)
	command.Stdin = strings.NewReader("fixture-link\n")
	var output, diagnostic bytes.Buffer
	command.Stdout, command.Stderr = &output, &diagnostic
	var exit *exec.ExitError
	code := 0
	if err := command.Run(); errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	const completed = `{"operation":"application.read","phase":"command","outcome":"completed"}` + "\n"
	const failed = `{"operation":"application.read","phase":"command","outcome":"usage-or-output-failure"}` + "\n"
	wantCode, wantDiagnostic := 0, completed
	if failure != "" {
		wantCode, wantDiagnostic = 2, failure+"\n"+failed
	}
	t.Logf("exit=%d stdout=%q stderr=%q", code, &output, &diagnostic)
	if strings.Contains(diagnostic.String(), privateOutcomeReason) {
		t.Error("stderr exposed the peer's Reason")
	}
	if code != wantCode || output.String() != wantOutput || diagnostic.String() != wantDiagnostic {
		t.Errorf("want exit=%d stdout=%q stderr=%q", wantCode, wantOutput, wantDiagnostic)
	}
}
