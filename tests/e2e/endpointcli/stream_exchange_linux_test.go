//go:build linux

package endpointcli_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStreamCommandsExchangeBytesWithLocalPeer(t *testing.T) {
	binaryPath := buildArdentsNext(t)
	directory := t.TempDir()
	link := filepath.Join(directory, "link")
	const destination = "synthetic-target"
	if err := os.WriteFile(link, []byte(destination+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name       string
		args       []string
		request    string
		class      string
		reason     string
		status     int
		diagnostic string
	}{
		{
			name: "connect", args: []string{"--link-file", link},
			request: "AAI4\x02\x00\x10" + destination,
			class:   "clean service connection close",
		},
		{
			name: "publish", request: "stream!!\n",
			class: "indeterminate failure", reason: "Service cleanup failed", status: 1,
			diagnostic: "Application stream failed: authenticated stream did not complete (indeterminate failure): Service cleanup failed\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			deadline, _ := ctx.Deadline()
			path := filepath.Join(directory, test.name+".sock")
			listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			if err := listener.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}

			var stdout, diagnostic bytes.Buffer
			command := exec.CommandContext(ctx, binaryPath, append([]string{"stream", test.name, path}, test.args...)...)
			command.Stdin = bytes.NewReader([]byte{255, 0, 128})
			command.Stdout = &stdout
			command.Stderr = &diagnostic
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
			if err := peer.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			request := make([]byte, len(test.request))
			if _, err := io.ReadFull(peer, request); err != nil || string(request) != test.request {
				t.Fatalf("opening request = %q, %v; want %q", request, err, test.request)
			}
			if _, err := peer.Write([]byte{1}); err != nil {
				t.Fatal(err)
			}
			var frame [11]byte
			wantInput := [11]byte{0, 0, 0, 3, 255, 0, 128, 0, 0, 0, 0}
			if _, err := io.ReadFull(peer, frame[:]); err != nil || frame != wantInput {
				t.Fatalf("stdin DATA and directional EOF = %x, %v; want %x", frame, err, wantInput)
			}
			var trailing [1]byte
			if _, err := peer.Read(trailing[:]); err != io.EOF {
				t.Fatalf("socket write half did not close: %v", err)
			}

			// Emit two DATA frames, directional EOF, and the AAI4 Terminal.
			response := []byte{0, 0, 0, 2, 0, 254, 0, 0, 0, 1, 129, 0, 0, 0, 0, 255, 255, 255, 255}
			response = binary.BigEndian.AppendUint16(response, uint16(len(test.class)))
			response = binary.BigEndian.AppendUint16(response, uint16(len(test.reason)))
			response = append(response, test.class+test.reason...)
			if _, err := peer.Write(response); err != nil {
				t.Fatal(err)
			}
			err = command.Wait()
			if command.ProcessState == nil || command.ProcessState.ExitCode() != test.status || (err == nil) != (test.status == 0) {
				t.Errorf("stream %s exit = %v, want status %d", test.name, err, test.status)
			}
			if want := []byte{0, 254, 129}; !bytes.Equal(stdout.Bytes(), want) {
				t.Errorf("stdout = %x; want %x", stdout.Bytes(), want)
			}
			if test.diagnostic != "" && !strings.HasPrefix(diagnostic.String(), test.diagnostic) {
				t.Errorf("diagnostic = %q; want prefix %q", diagnostic.String(), test.diagnostic)
			}
		})
	}
}
