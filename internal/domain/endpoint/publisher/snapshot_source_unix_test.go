//go:build linux || darwin

package publisher

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
)

func TestFailedSnapshotPublicationRetainsJoinedSourceCleanup(t *testing.T) {
	for _, test := range []struct {
		name       string
		failClose  bool
		concurrent bool
	}{
		{name: "clean close"},
		{name: "failed close", failClose: true},
		{name: "failed close during shutdown", failClose: true, concurrent: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "snapshot")
			const body = "finished snapshot"
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if test.failClose {
				if err := file.Close(); err != nil {
					t.Fatal(err)
				}
			}

			synctest.Test(t, func(t *testing.T) {
				// Model the outer StageSnapshot flight at its handoff. The
				// original read-only file is owned by the real publish call.
				owner := New(Config{Context: t.Context()})
				staging := newPublicationSetup(owner.ctx)
				defer staging.cancel(nil)
				owner.staging = staging
				owner.flights.Add(1)
				var releases int
				source := &snapshotSource{file: file, size: int64(len(body)), staging: staging, release: func() {
					releases++
				}}
				closed := make(chan error, 1)
				if test.concurrent {
					go func() { closed <- owner.Close() }()
					synctest.Wait()
					if len(closed) != 0 {
						t.Error("Publisher.Close preceded the staging join")
					}
				}
				operation := owner.publish(t.Context(), nil, source, nil)
				owner.flights.Done()
				if operation == nil || !strings.HasPrefix(operation.Error(), "installed Publisher is unavailable") {
					t.Errorf("publication lost its original refusal: %v", operation)
				}

				var receipt interface{ JoinedSnapshotCleanup() error }
				if hasReceipt := errors.As(operation, &receipt); hasReceipt != test.failClose {
					t.Errorf("publication cleanup receipt present = %t, want %t", hasReceipt, test.failClose)
				}
				var first error
				if test.concurrent {
					first = <-closed
				} else {
					first = owner.Close()
				}
				if test.failClose {
					var physical *os.PathError
					if !errors.Is(operation, os.ErrClosed) || !errors.As(operation, &physical) ||
						physical.Op != "close" || physical.Path != path {
						t.Errorf("publication lost the original descriptor failure: %v", operation)
					} else {
						if receipt != nil && receipt.JoinedSnapshotCleanup() != physical {
							t.Errorf("Administration receipt = %v, want only %v", receipt.JoinedSnapshotCleanup(), physical)
						}
						if first == nil || first.Error() != physical.Error() || !errors.Is(first, physical) {
							t.Errorf("Publisher.Close = %v, want only original failure %v", first, physical)
						}
					}
					if releases != 0 {
						t.Errorf("released slot after failed close %d times", releases)
					}
				} else if first != nil || releases != 1 {
					t.Errorf("clean close = %v and %d releases, want nil and one release", first, releases)
				}
				if repeated := owner.Close(); repeated != first {
					t.Errorf("Publisher.Close replaced retained result: %v then %v", first, repeated)
				}
				if _, err := file.Stat(); !errors.Is(err, os.ErrClosed) {
					t.Errorf("snapshot source still open after refusal: %v", err)
				}
			})
		})
	}
}

func TestSnapshotSourceIsRetainedUntilPublicationServingJoins(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "snapshot")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	const body = "selected bytes"
	if _, err := file.WriteString(body); err != nil {
		t.Fatal(err)
	}

	synctest.Test(t, func(t *testing.T) {
		released := false
		source := &snapshotSource{file: file, size: int64(len(body)), release: func() { released = true }}
		served := make(chan struct{})
		closed := make(chan error, 1)
		publication := &published{snapshot: source, cancel: func() {}, started: true, served: served}
		go func() { closed <- publication.Close() }()
		synctest.Wait()

		if released {
			t.Error("storage reservation released before the serving borrower joined")
		}
		first, second := source.openReader(), source.openReader()
		prefix := make([]byte, 2)
		if _, err := io.ReadFull(first, prefix); err != nil {
			t.Error(err)
		}
		if got, err := io.ReadAll(second); err != nil || string(got) != body {
			t.Errorf("independent reader = %q, %v", got, err)
		}
		close(served)
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
		if !released {
			t.Fatal("joined Publication retained the storage reservation")
		}
		if _, err := source.openReader().Read(prefix); !errors.Is(err, os.ErrClosed) && !errors.Is(err, syscall.EBADF) {
			t.Fatalf("retired source read error = %v", err)
		}
	})
}
