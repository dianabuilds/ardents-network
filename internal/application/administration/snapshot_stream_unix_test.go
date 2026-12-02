//go:build linux || darwin

package administration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Exercise the public client, real Unix transport and streaming receiver.
// Fixture creation and independent digest calculation are outside the timer.
func largeSnapshotFixture(t testing.TB, length int) (socket, source string, size int64) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source = filepath.Join(dir, "selected.bin")
	f, err := os.Create(source)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.New()
	block := bytes.Repeat([]byte{0, 0xff, 0x80, 7}, 8192)
	for written := 0; written < length; written += len(block) {
		if _, err := f.Write(block); err != nil {
			t.Fatal(err)
		}
		digest.Write(block)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	expected := digest.Sum(nil)
	socket = filepath.Join(os.TempDir(), fmt.Sprintf("as-%d.sock", time.Now().UnixNano()))
	srv, err := Listen(socket, testInterface{}, func(ctx context.Context, n int64, receive func(context.Context, io.Writer) error) error {
		if n != int64(length) {
			return fmt.Errorf("declared size %d, want %d", n, length)
		}
		got := sha256.New()
		if err := receive(ctx, got); err != nil {
			return err
		}
		if !bytes.Equal(expected, got.Sum(nil)) {
			return fmt.Errorf("received digest differs")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := srv.Close(); err != nil {
			t.Error(err)
		}
	})
	return socket, source, int64(length)
}

func TestPublishLocalStreamsVerifiedLargeFile(t *testing.T) {
	socket, source, _ := largeSnapshotFixture(t, 97<<20)
	if err := PublishLocal(t.Context(), socket, source); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkPublishLocal(b *testing.B) {
	socket, source, size := largeSnapshotFixture(b, 33<<20)
	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := PublishLocal(b.Context(), socket, source); err != nil {
			b.Fatal(err)
		}
	}
}

func TestReservedSnapshotCanOutliveHeaderWindow(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(os.TempDir(), fmt.Sprintf("at-%d.sock", time.Now().UnixNano()))
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	committed := make(chan error, 1)
	srv := server{ctx: t.Context(), owner: testInterface{}, snapshots: make(chan struct{}, 1)}
	srv.stageSnapshot = func(ctx context.Context, n int64, receive func(context.Context, io.Writer) error) error {
		// Kernel reads would expire under the original header deadline.
		time.Sleep(400 * time.Millisecond)
		return receive(ctx, io.Discard)
	}
	go func() {
		conn, err := listener.AcceptUnix()
		if err == nil {
			srv.handle(conn, time.Now().Add(-15*time.Second+200*time.Millisecond))
			err = conn.Close()
		}
		committed <- err
	}()
	file := filepath.Join(dir, "document")
	if err := os.WriteFile(file, []byte("past the header window"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := PublishLocal(t.Context(), path, file); err != nil {
		t.Fatal(err)
	}
	if err := <-committed; err != nil {
		t.Fatal(err)
	}
}
