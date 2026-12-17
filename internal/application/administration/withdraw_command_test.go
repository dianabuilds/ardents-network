package administration_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestHeadlessAdministrationUsesOnlyTheSelectedLocalOperation(t *testing.T) {
	binary := buildArdentsNext(t)
	socket := filepath.Join(os.TempDir(), "ahc-"+time.Now().Format("150405.000000")+".sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal("listen on Administration socket")
	}
	t.Cleanup(func() {
		if err := os.Remove(socket); err != nil && !os.IsNotExist(err) {
			t.Error("remove Administration socket")
		}
		if _, err := os.Lstat(socket); !os.IsNotExist(err) {
			t.Error("Administration socket residue")
		}
	})

	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := listener.SetDeadline(deadline); err != nil {
		closeErr := listener.Close()
		t.Fatalf("set Administration accept deadline (close failed=%t)", closeErr != nil)
	}
	var peer withdrawPeer
	peerDone := make(chan struct{})
	go func() {
		defer close(peerDone)
		peer = serveWithdraw(listener, start, deadline)
		peer.done = time.Since(start)
	}()

	var output, diagnostic bytes.Buffer
	command := exec.CommandContext(ctx, binary, "endpoint", "withdraw", socket)
	command.Stdout, command.Stderr = &output, &diagnostic
	commandErr := command.Start()
	startReturned := time.Since(start)
	if commandErr == nil {
		commandErr = command.Wait()
	}
	finished, cause := time.Since(start), ctx.Err()
	// A failed start or early exit can leave Accept blocked. All accepted I/O
	// shares the command deadline. Join before inspecting even a failed exchange.
	listenerErr := listener.Close()
	<-peerDone
	budget := deadline.Sub(start)
	withdrawn := bytes.Contains(output.Bytes(), []byte("headless-service-withdrawn"))
	if commandErr != nil || cause != nil || finished >= budget || peer.done >= budget ||
		listenerErr != nil || peer.failure != "" || peer.closeFailed || !withdrawn {
		t.Fatalf("withdraw: budget=%v started=%t startReturned=%v finished=%v exit=%d commandFailed=%t context=%v withdrawn=%t stdoutBytes=%d stderrBytes=%d listenerCloseFailed=%t peer=%+v",
			budget, command.Process != nil, startReturned, finished, command.ProcessState.ExitCode(), commandErr != nil, cause,
			withdrawn, output.Len(), diagnostic.Len(), listenerErr != nil, peer)
	}
}

// Times are relative to the same start as the CLI. An empty field means the
// step was never observed. EOF after the budget may reflect process termination.
type withdrawPeer struct {
	accepted, request, eof, response, closeWrite, closed string
	received                                             int
	failure                                              string
	closeFailed                                          bool
	done                                                 time.Duration
}

func serveWithdraw(listener *net.UnixListener, start, deadline time.Time) (peer withdrawPeer) {
	elapsed := func() string { return time.Since(start).String() }
	connection, err := listener.AcceptUnix()
	if err != nil {
		peer.failure = "accept"
		return
	}
	peer.accepted = elapsed()
	defer func() {
		peer.closeFailed = connection.Close() != nil
		peer.closed = elapsed()
	}()
	if err := connection.SetWriteDeadline(deadline); err != nil {
		peer.failure = "write-deadline"
		return
	}

	// Re-arm bounded reads while waiting for the client's AF_UNIX half-close
	// on Windows. A complete request and its EOF are distinct observations.
	const request = "withdraw\n"
	var raw [len(request) + 1]byte
	for peer.received < len(raw) {
		poll := time.Now().Add(50 * time.Millisecond)
		if deadline.Before(poll) {
			poll = deadline
		}
		if err := connection.SetReadDeadline(poll); err != nil {
			peer.failure = "read-deadline"
			return
		}
		n, err := connection.Read(raw[peer.received:])
		peer.received += n
		if n > 0 && string(raw[:peer.received]) == request {
			peer.request = elapsed()
		}
		if err == io.EOF {
			peer.eof = elapsed()
			break
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			if time.Now().Before(deadline) {
				continue
			}
			peer.failure = "read-timeout"
			return
		}
		if err != nil {
			peer.failure = "read"
			return
		}
	}
	if string(raw[:peer.received]) != request || peer.eof == "" {
		peer.failure = "framing"
		return
	}

	// Match writeResponse: the CLI reads the response through EOF.
	const response = "withdrawn\n"
	if n, err := io.WriteString(connection, response); err != nil || n != len(response) {
		peer.failure = "write"
		return
	}
	peer.response = elapsed()
	if err := connection.CloseWrite(); err != nil {
		peer.failure = "close-write"
		return
	}
	peer.closeWrite = elapsed()
	return
}
