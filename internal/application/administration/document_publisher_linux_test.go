//go:build linux

package administration_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/application/administration"
)

type snapshotPublicationPeer struct {
	mu    sync.Mutex
	calls int
	body  []byte
}

func (*snapshotPublicationPeer) Publish(context.Context) error {
	return errors.New("bodyless publication forbidden")
}
func (*snapshotPublicationPeer) Withdraw(context.Context) error { return errors.New("not selected") }
func (peer *snapshotPublicationPeer) stage(ctx context.Context, _ int64, receive func(context.Context, io.Writer) error) error {
	var buf bytes.Buffer
	if err := receive(ctx, &buf); err != nil {
		return err
	}
	peer.mu.Lock()
	defer peer.mu.Unlock()
	peer.calls++
	peer.body = buf.Bytes()
	return nil
}
func (peer *snapshotPublicationPeer) observed() (int, []byte) {
	peer.mu.Lock()
	defer peer.mu.Unlock()
	return peer.calls, bytes.Clone(peer.body)
}

func TestPublishCommandImportsThenTransfersSnapshotWithoutPath(t *testing.T) {
	binary := buildArdentsNext(t)
	root := t.TempDir()
	path, socket := filepath.Join(root, "document"), filepath.Join(root, "a.sock")
	body := []byte{0x00, 0x80, 0xff, '\n'}
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	peer := &snapshotPublicationPeer{}
	server, err := administration.Listen(socket, peer, peer.stage)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	}()
	command := exec.CommandContext(t.Context(), binary, "publish", socket, path)
	var output, diagnostic bytes.Buffer
	command.Stdout, command.Stderr = &output, &diagnostic
	if err := command.Run(); err != nil || output.Len() != 0 || diagnostic.String() != `{"operation":"application.publish","phase":"command","outcome":"completed"}`+"\n" {
		t.Fatalf("publish: %v, output %q, diagnostic %q", err, &output, &diagnostic)
	}
	if calls, received := peer.observed(); calls != 1 || !bytes.Equal(received, body) {
		t.Fatal("command did not transfer the exact binary file once")
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	command = exec.CommandContext(t.Context(), binary, "publish", socket, link)
	if output, err := command.CombinedOutput(); err == nil {
		t.Fatalf("symlink accepted: %q", output)
	}
	if calls, _ := peer.observed(); calls != 1 {
		t.Fatal("symlink reached publication")
	}
}
