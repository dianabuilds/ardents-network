package localread_test

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer/localread"
)

func TestDocumentReadStageOpenFailsBeforeDial(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "local.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "private-missing-directory"))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	assertStageFailure(t, ctx, socket, localread.ErrOpenPresentationStage, syscall.ENOENT)
	if err := listener.SetDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	conn, err := listener.AcceptUnix()
	if err == nil {
		conn.Close()
		t.Fatal("read dialed the socket before opening presentation storage")
	}
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("checking for unexpected Dial: %v", err)
	}
}

func TestDocumentReadStageFileSizeLimit(t *testing.T) {
	const socketEnv = "ARDENTS_TEST_STAGE_FILE_LIMIT_SOCKET"
	if socket := os.Getenv(socketEnv); socket != "" {
		control, err := os.CreateTemp("", "stage-limit-control-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(control.Name())
		defer control.Close()
		signal.Ignore(syscall.SIGXFSZ)
		var limit syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
			t.Fatal(err)
		}
		limit.Cur = 1
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
			t.Fatal(err)
		}
		if _, err := control.WriteAt([]byte("x"), 1); !errors.Is(err, syscall.EFBIG) {
			t.Fatalf("control write at the size limit = %v, want EFBIG", err)
		}
		assertStageFailure(t, t.Context(), socket, filetransfer.ErrWriteResponse, syscall.EFBIG)
		return
	}
	peer := &documentReadPeer{response: []byte("abc"), class: endpointstream.CleanClose}
	socket := documentReadSocket(t, peer)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDocumentReadStageFileSizeLimit$", "-test.v")
	command.Env = append(os.Environ(), socketEnv+"="+socket)
	log, err := command.CombinedOutput()
	t.Logf("isolated file-size limit: %v\n%s", err, log)
	if err != nil || peer.opens.Load() != 1 {
		t.Errorf("isolated read = %v, opens = %d", err, peer.opens.Load())
	}
}

func TestDocumentReadStagePresentsAfterCleanClose(t *testing.T) {
	peer := &documentReadPeer{response: []byte("abc"), class: endpointstream.CleanClose}
	output := &presentationOutput{}
	err := localread.Run(t.Context(), documentReadSocket(t, peer), io.NopCloser(strings.NewReader("fixture-link\n")), output)
	if err != nil || !output.closed || output.String() != "abc" || peer.opens.Load() != 1 {
		t.Fatalf("clean close: error=%v, closed=%v, stdout=%q, opens=%d", err, output.closed, output.String(), peer.opens.Load())
	}
}

func assertStageFailure(t *testing.T, ctx context.Context, socket string, stage, cause error) {
	t.Helper()
	output := &presentationOutput{}
	err := localread.Run(ctx, socket, io.NopCloser(strings.NewReader("fixture-link\n")), output)
	diagnostic := localread.Failure(err)
	t.Logf("Run returned %v; stdout=%q; diagnostic=%q", err, output.String(), diagnostic)
	if !errors.Is(err, stage) || !errors.Is(err, cause) {
		t.Errorf("Run error %v does not retain %v and %v", err, stage, cause)
	}
	if !output.closed || output.Len() != 0 || diagnostic != "document operation unavailable" {
		t.Fatalf("pre-presentation failure: closed=%v, stdout=%q, diagnostic=%q", output.closed, output.String(), diagnostic)
	}
}
