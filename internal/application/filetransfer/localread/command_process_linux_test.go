//go:build linux

package localread_test

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
)

func TestDocumentReadSetupDeadline(t *testing.T) {
	const setupTimeout = 60 * time.Second
	binary := buildArdentsNext(t)
	for _, accept := range []bool{false, true} {
		name := "silent"
		if accept {
			name = "established"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			socket := filepath.Join(t.TempDir(), "local.sock")
			listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			if err := listener.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}

			const link = "fixture-link"
			ctx, cancel := context.WithTimeout(t.Context(), setupTimeout+20*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, binary, "read", socket)
			command.Stdin = strings.NewReader(link + "\n")
			var output, diagnostic bytes.Buffer
			command.Stdout, command.Stderr = &output, &diagnostic
			started := time.Now()
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if command.ProcessState == nil {
					_ = command.Process.Kill()
					_ = command.Wait()
				}
			}()

			peer, err := listener.AcceptUnix()
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			request, err := endpointstream.ReadRequest(peer)
			if err != nil || request != (endpointstream.Request{Destination: endpointstream.TargetLink, Value: link}) {
				t.Fatalf("fixture did not receive the AAI4 request: request=%+v err=%v", request, err)
			}

			const response = "document after the setup window\n"
			wantCode, wantOutput := 0, response
			if accept {
				sendDocumentAfterSetupDeadline(t, peer, setupTimeout, response)
			} else {
				wantCode, wantOutput = 2, ""
				if err := peer.SetReadDeadline(time.Now().Add(setupTimeout + 5*time.Second)); err != nil {
					t.Fatal(err)
				}
				var byteRead [1]byte
				n, err := peer.Read(byteRead[:])
				if elapsed := time.Since(started); n != 0 || err != io.EOF || elapsed < setupTimeout {
					t.Fatalf("silent peer after %s: expected socket EOF at the setup deadline, got n=%d err=%v", elapsed, n, err)
				}
			}
			waitErr := command.Wait()
			code := command.ProcessState.ExitCode()
			t.Logf("elapsed=%s exit=%d stdout=%q stderr=%q", time.Since(started), code, &output, &diagnostic)
			if code != wantCode || output.String() != wantOutput || (accept && waitErr != nil) {
				t.Fatalf("want exit=%d stdout=%q, process error=%v", wantCode, wantOutput, waitErr)
			}
			if !accept && !strings.HasPrefix(diagnostic.String(), "read timed out\n") {
				t.Fatalf("expected read timed out, got %q", &diagnostic)
			}
		})
	}
}

func sendDocumentAfterSetupDeadline(t *testing.T, peer *net.UnixConn, setupTimeout time.Duration, response string) {
	t.Helper()
	if _, err := peer.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	var eof [4]byte
	// The command sends its directional EOF only after processing the accepted
	// status. Wait a full setup window beyond that observed handoff.
	if _, err := io.ReadFull(peer, eof[:]); err != nil || eof != [4]byte{} {
		t.Fatalf("fixture did not receive the directional EOF after status: frame=%x err=%v", eof, err)
	}
	time.Sleep(setupTimeout)
	if err := peer.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := endpointstream.WriteData(peer, []byte(response)); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Write(eof[:]); err != nil {
		t.Fatal(err)
	}
	if err := endpointstream.WriteTerminal(peer, endpointstream.Outcome{Class: endpointstream.CleanClose}); err != nil {
		t.Fatal(err)
	}
}

func TestDocumentReadCancellationDuringSetupAndTerminalWait(t *testing.T) {
	binary := buildArdentsNext(t)
	for _, phase := range []string{"setup", "terminal"} {
		t.Run(phase, func(t *testing.T) {
			ready := make(chan struct{})
			var peer endpointstream.Interface
			if phase == "setup" {
				peer = &setupBlockingDocumentReadPeer{entered: ready}
			} else {
				peer = &documentReadPeer{response: []byte("secret"), class: endpointstream.CleanClose,
					terminal: make(chan struct{}), responseSent: ready}
			}
			socket := documentReadSocket(t, peer)
			command := exec.CommandContext(t.Context(), binary, "read", socket)
			command.Stdin = strings.NewReader("fixture-link\n")
			var output, diagnostic bytes.Buffer
			command.Stdout, command.Stderr = &output, &diagnostic
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- command.Wait() }()
			joined := false
			defer func() {
				if !joined {
					_ = command.Process.Kill()
					<-done
				}
			}()
			select {
			case <-ready:
			case err := <-done:
				joined = true
				t.Fatalf("process exited before %s: %v", phase, err)
			case <-time.After(3 * time.Second):
				t.Fatalf("process did not reach %s", phase)
			}
			select {
			case err := <-done:
				joined = true
				t.Fatalf("process completed before %s was released: %v", phase, err)
			default:
			}
			if err := command.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				joined = true
				if command.ProcessState.ExitCode() != 2 || output.Len() != 0 || diagnostic.String() != "read cancelled\n"+`{"operation":"application.read","phase":"command","outcome":"usage-or-output-failure"}`+"\n" {
					t.Fatalf("cancellation: error=%v, output=%q, diagnostic=%q", err, &output, &diagnostic)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("cancellation did not join")
			}
		})
	}
}

func TestTrustedDocumentProcessCancellationInterruptsInheritedPipes(t *testing.T) {
	binary := buildArdentsNext(t)
	for _, stalledOutput := range []bool{false, true} {
		name := "pending-input"
		if stalledOutput {
			name = "stalled-output"
		}
		t.Run(name, func(t *testing.T) {
			peer := &documentReadPeer{response: bytes.Repeat([]byte("x"), filetransfer.MaximumBytes), class: endpointstream.CleanClose}
			socket := documentReadSocket(t, peer)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, binary, "read", socket)
			input, err := command.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			output, err := command.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer output.Close()
			var diagnostic bytes.Buffer
			command.Stderr = &diagnostic
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- command.Wait() }()
			joined := false
			defer func() {
				if !joined {
					_ = command.Process.Kill()
					<-done
				}
			}()
			if stalledOutput {
				if _, err := io.WriteString(input, "fixture-link\n"); err != nil {
					t.Fatal(err)
				}
				if err := input.Close(); err != nil {
					t.Fatal(err)
				}
				// The first byte proves the child completed the exchange and
				// entered presentation. Leave the rest of this real pipe unread.
				var first [1]byte
				if _, err := io.ReadFull(output, first[:]); err != nil {
					t.Fatal(err)
				}
				time.Sleep(100 * time.Millisecond)
			} else {
				// No line/EOF is supplied; allow the fresh process to install
				// signal handling and block in its inherited stdin read.
				time.Sleep(250 * time.Millisecond)
			}
			if err := command.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				joined = true
				if err == nil || diagnostic.String() != "read cancelled\n"+`{"operation":"application.read","phase":"command","outcome":"usage-or-output-failure"}`+"\n" {
					t.Fatalf("terminal result=%v, diagnostic=%q", err, diagnostic.String())
				}
			case <-time.After(2 * time.Second):
				t.Fatal("SIGTERM did not interrupt and join the inherited pipe")
			}
		})
	}
}

func TestDocumentReadPreservesInheritedPipeFlags(t *testing.T) {
	binary := buildArdentsNext(t)
	peer := &documentReadPeer{response: []byte("hello"), class: endpointstream.CleanClose}
	socket := documentReadSocket(t, peer)
	input, inputWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	defer inputWriter.Close()
	outputReader, output, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer outputReader.Close()
	defer output.Close()
	flags := func(file *os.File) uintptr {
		t.Helper()
		value, _, errno := syscall.Syscall(syscall.SYS_FCNTL, file.Fd(), syscall.F_GETFL, 0)
		if errno != 0 {
			t.Fatal(errno)
		}
		return value
	}
	inputFlags, outputFlags := flags(input), flags(output)
	if _, err := io.WriteString(inputWriter, "fixture-link\n"); err != nil {
		t.Fatal(err)
	}
	if err := inputWriter.Close(); err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), binary, "read", socket)
	command.Stdin, command.Stdout = input, output
	var diagnostic bytes.Buffer
	command.Stderr = &diagnostic
	if err := command.Run(); err != nil {
		t.Fatalf("document read: %v; diagnostic: %s", err, diagnostic.String())
	}
	if flags(input) != inputFlags || flags(output) != outputFlags {
		t.Fatal("document read changed inherited pipe flags")
	}
}
