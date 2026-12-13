//go:build linux || darwin

package artifacts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// unixTempDir resolves the platform temp root to its real path: on macOS the
// system temp directory lives behind the /var symlink, and the no-follow walk
// must refuse symlinked ancestors rather than traverse them.
func unixTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestArtifactInputsRetainActualFilesAndLatchLoss(t *testing.T) {
	for _, change := range []string{"replace", "same-inode", "cancel"} {
		t.Run(change, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			path := filepath.Join(unixTempDir(t), "public")
			original := []byte("original-public-input\n")
			if err := os.WriteFile(path, original, 0644); err != nil {
				t.Fatal(err)
			}
			inputs := &Inputs{ctx: ctx}
			defer inputs.Close()
			raw, err := inputs.Read(path, 128)
			if err != nil || !bytes.Equal(raw, original) {
				t.Fatal(string(raw), err)
			}
			if err := inputs.Check(); err != nil {
				t.Fatal("own read changed original custody", err)
			}
			switch change {
			case "replace":
				if err := os.Rename(path, path+".retained"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, original, 0644); err != nil {
					t.Fatal(err)
				}
			case "same-inode":
				if err := os.WriteFile(path, []byte("changed-original-input\n"), 0644); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				cancel()
			}
			failure := inputs.Check()
			if failure == nil || change == "cancel" && !errors.Is(failure, context.Canceled) {
				t.Fatal("original loss not retained", failure)
			}
			if change == "replace" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+".retained", path); err != nil {
					t.Fatal(err)
				}
			} else if change == "same-inode" {
				if err := os.WriteFile(path, original, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if inputs.Check() != failure {
				t.Fatal("restoration replaced original failure")
			}
		})
	}
}

func TestArtifactInputsReobserveEarlierNamespaceAfterLaterRead(t *testing.T) {
	for _, change := range []string{"unchanged", "file", "ancestor"} {
		t.Run(change, func(t *testing.T) {
			root := unixTempDir(t)
			earlier := filepath.Join(root, "earlier")
			if err := os.Mkdir(earlier, 0700); err != nil {
				t.Fatal(err)
			}
			first, last := filepath.Join(earlier, "public"), filepath.Join(root, "last")
			for _, path := range []string{first, last} {
				if err := os.WriteFile(path, []byte("same public bytes"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			inputs := &Inputs{ctx: t.Context()}
			defer inputs.Close()
			for _, path := range []string{first, last} {
				if _, err := inputs.Read(path, 128); err != nil {
					t.Fatal(err)
				}
			}
			lastFile := inputs.files[len(inputs.files)-1].file
			entered, release := make(chan struct{}), make(chan struct{})
			done := make(chan error, 1)
			go func() {
				done <- inputs.observeRead(func(file *os.File, raw []byte) (int, error) {
					if file == lastFile {
						close(entered)
						<-release
					}
					return file.ReadAt(raw, 0)
				})
			}()
			<-entered // All earlier native content and link checks have finished.
			var mutation error
			if change == "file" {
				mutation = os.Rename(first, first+".original")
				if mutation == nil {
					mutation = os.WriteFile(first, []byte("same public bytes"), 0600)
				}
			} else if change == "ancestor" {
				mutation = os.Rename(earlier, earlier+".original")
				if mutation == nil {
					mutation = os.Mkdir(earlier, 0700)
				}
				if mutation == nil {
					mutation = os.WriteFile(first, []byte("same public bytes"), 0600)
				}
			}
			close(release)
			err := <-done // Join the actual final native read before releasing inputs.
			if mutation != nil || (err == nil) != (change == "unchanged") {
				t.Fatalf("post-read namespace observation: change=%s mutation=%v result=%v", change, mutation, err)
			}
		})
	}
}

func TestDirectoryChainPreservesOriginalPathAndAccessPolicy(t *testing.T) {
	root := filepath.Join(unixTempDir(t), "writable")
	child := filepath.Join(root, "selected")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0777); err != nil {
		t.Fatal(err)
	}
	uid := uint32(os.Geteuid())
	chain, err := OpenDirectoryChain(t.Context(), child, &uid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := chain.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := chain.CheckOriginalAccess(); err != nil {
		t.Fatal("original Source access to its directory refused", err)
	}
	if err := chain.CheckRootAccess(); !errors.Is(err, ErrInput) {
		t.Fatal("protected operation accepted a writable ancestor", err)
	}
	if err := os.Rename(child, child+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := chain.CheckOriginalAccess(); !errors.Is(err, ErrInput) {
		t.Fatal("replacement directory accepted as the original", err)
	}
}

func TestArtifactInputsScratchLifetime(t *testing.T) {
	for _, mode := range []string{"success", "short", "extra", "error", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			in := NewInputs(ctx)
			defer in.Close()
			root := unixTempDir(t)
			values := []string{"longest input", "x", "middle", "larger than the first"}
			for i, name := range []string{"a", "b", "c", "d"} {
				path := filepath.Join(root, name)
				if err := os.WriteFile(path, []byte(values[i]), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := in.Read(path, 64); err != nil {
					t.Fatal(err)
				}
			}
			injected := errors.New("read failed")
			var scratch []byte
			calls := 0
			err := in.observeRead(func(file *os.File, raw []byte) (int, error) {
				if !bytes.Equal(scratch, make([]byte, len(scratch))) {
					t.Fatal("previous scratch not cleared", calls)
				}
				if len(raw) != len(values[calls])+1 || cap(raw) != len(raw) {
					t.Fatal("incorrect growth probe", calls)
				}
				if len(raw) > len(scratch) {
					scratch = raw
				} else if &raw[0] != &scratch[0] {
					t.Fatal("scratch not reused", calls)
				}
				calls++
				n, err := file.ReadAt(raw, 0)
				if calls == 2 {
					switch mode {
					case "short":
						return n - 1, io.EOF
					case "extra":
						return n + 1, nil
					case "error":
						return n, injected
					case "cancel":
						cancel()
					}
				}
				return n, err
			})
			want := len(values)
			switch mode {
			case "success":
				if err != nil {
					t.Fatal(err)
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			default:
				want = 2
				if !errors.Is(err, ErrInput) || mode == "error" && !errors.Is(err, injected) || mode == "short" && !errors.Is(err, io.EOF) {
					t.Fatal(err)
				}
			}
			if calls != want || !bytes.Equal(scratch, make([]byte, len(scratch))) {
				t.Fatal("read count or scratch cleanup", calls)
			}
		})
	}
}

func TestArtifactInputsReadLatchesEarlierLoss(t *testing.T) {
	root := unixTempDir(t)
	first, next := filepath.Join(root, "first"), filepath.Join(root, "next")
	for _, path := range []string{first, next} {
		if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	in := NewInputs(t.Context())
	raw, err := in.Read(first, 64)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(first, first+".held"); err != nil {
		t.Fatal(err)
	}
	later, failure := in.Read(next, 64)
	if err := os.Rename(first+".held", first); err != nil {
		t.Fatal(err)
	}
	if failure == nil || in.Check() != failure {
		t.Fatal("later Read must latch loss of first input", failure)
	}
	if err := in.Close(); !errors.Is(err, failure) || !bytes.Equal(raw, make([]byte, 8)) || !bytes.Equal(later, make([]byte, 8)) {
		t.Fatal("close lost failure or retained input bytes", err)
	}
}

func BenchmarkInputChecks(b *testing.B) {
	for _, profile := range []struct {
		name  string
		sizes [4]int
	}{
		{"small", [4]int{900, 512, 119, 512}},
		{"limits", [4]int{16384, 65536, 16384, 65536}},
	} {
		b.Run(profile.name, func(b *testing.B) {
			root, err := filepath.EvalSymlinks(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			var paths [4]string
			for i, n := range profile.sizes {
				paths[i] = filepath.Join(root, []string{"plan", "cert", "key", "ca"}[i])
				if err := os.WriteFile(paths[i], bytes.Repeat([]byte{byte(i + 1)}, n), 0600); err != nil {
					b.Fatal(err)
				}
			}
			acquire := func(b *testing.B) *Inputs {
				in := NewInputs(b.Context())
				for _, p := range paths {
					if _, err := in.Read(p, 65536); err != nil {
						b.Fatal(err)
					}
				}
				return in
			}
			b.Run("check", func(b *testing.B) {
				in := acquire(b)
				defer in.Close()
				b.ReportAllocs()
				for b.Loop() {
					if err := in.Check(); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("lifetime", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					in := acquire(b)
					for range 2 {
						if err := in.Check(); err != nil {
							b.Fatal(err)
						}
					}
					if err := in.Close(); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}
