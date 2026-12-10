//go:build linux

package endpoint

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
)

func publishPermissionRequest(path string, raw []byte, check func() error) error {
	return publishPermissionRequestAnchored(path, raw, check, nil)
}

func readPermissionResponse(path string) ([]byte, error) {
	return readPermissionResponseAnchored(path, nil)
}

func awaitPermissionResponse(ctx context.Context, path string, digest [32]byte, deadline time.Time, holder *stock.Owner, check func() error) (result error) {
	parent, err := openPermissionParent(path)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, parent.root.Close()) }()
	return awaitPermissionResponseAnchored(ctx, path, digest, deadline, holder, check, parent)
}

func retirePermissionHandover(requestPath, responsePath string, check func() error) (err error) {
	parent, err := openPermissionParent(requestPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, parent.root.Close()) }()
	return retirePermissionHandoverAnchored(requestPath, responsePath, check, parent)
}

func TestInstalledPermissionWaitDistinguishesMissingParent(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "handover")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	request, response := filepath.Join(parent, "request"), filepath.Join(parent, "response")
	if err := publishPermissionRequest(request, []byte("public request"), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	checks := 0
	err := awaitPermissionResponse(ctx, response, [32]byte{}, time.Now().Add(time.Minute), nil, func() error {
		checks++
		if checks == 2 {
			cancel()
		}
		return nil
	})
	cancel()
	if !errors.Is(err, context.Canceled) || checks != 2 {
		t.Fatalf("absent response did not remain pending: checks=%d err=%v", checks, err)
	}
	if err := os.Rename(parent, parent+"-retired"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	checks = 0
	err = awaitPermissionResponse(ctx, response, [32]byte{}, time.Now().Add(time.Minute), nil, func() error {
		checks++
		if checks == 2 {
			cancel()
		}
		return nil
	})
	cancel()
	if checks != 0 || !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "permission parent unavailable") {
		t.Fatalf("missing parent was retried: checks=%d err=%v", checks, err)
	}
}

func TestInstalledPermissionWaitRefusesReplacedParentBetweenPolls(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "handover")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	request, response := filepath.Join(parent, "request"), filepath.Join(parent, "response")
	if err := publishPermissionRequest(request, []byte("public request"), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	checks := 0
	err := awaitPermissionResponse(ctx, response, [32]byte{}, time.Now().Add(time.Minute), nil, func() error {
		checks++
		if checks == 2 {
			if err := os.Rename(parent, parent+"-original"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(parent, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if checks == 3 {
			cancel()
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "permission parent changed") {
		t.Fatalf("replacement parent was not refused: checks=%d err=%v", checks, err)
	}
}

func TestInstalledPermissionWaitRefusesParentReplacedAfterPublication(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "handover")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	request, response := filepath.Join(directory, "request"), filepath.Join(directory, "response")
	parent, err := openPermissionParent(request)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.root.Close()
	if err := publishPermissionRequestAnchored(request, []byte("public request"), func() error { return nil }, parent); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(directory, directory+"-original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(response, bytes.Repeat([]byte{7}, 228), 0600); err != nil {
		t.Fatal(err)
	}
	err = awaitPermissionResponseAnchored(t.Context(), response, [32]byte{}, time.Now().Add(time.Minute), nil, func() error { return nil }, parent)
	if err == nil || !strings.Contains(err.Error(), "permission parent changed") {
		t.Fatalf("replacement parent was not refused after publication: %v", err)
	}
}

func TestInstalledPermissionHandoverImportsSignedResponse(t *testing.T) {
	t.Run("original-parent", func(t *testing.T) { verifyPermissionHandoverCommit(t, false) })
	t.Run("parent-replaced-during-stock-observation", func(t *testing.T) { verifyPermissionHandoverCommit(t, true) })
}

func verifyPermissionHandoverCommit(t *testing.T, replaceParent bool) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	facts, _ := participantStockFactsAt(t, now, 1)
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	copy(facts.IssuanceAuthorityKey[:], public)
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	replaceOnObservation := false
	holder, err := stock.Open(t.TempDir(), admission.AllocationUser, func() (admission.AuthorityFacts, time.Time, error) {
		if replaceOnObservation {
			replaceOnObservation = false
			if err := os.Rename(directory, directory+"-original"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(directory + "-original") })
			if err := os.Mkdir(directory, 0700); err != nil {
				t.Fatal(err)
			}
		}
		return facts, now, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	request, digest, err := holder.Request([3]uint32{0, 4, 0})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := admission.DecodePermissionRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	permission := decoded.Permission
	copy(permission.Signature[:], ed25519.Sign(key, admission.PermissionTranscript(permission)))
	response, err := admission.EncodePermission(permission)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := openPermissionParent(filepath.Join(directory, "request"))
	if err != nil {
		t.Fatal(err)
	}
	defer parent.root.Close()
	check := func() error { return nil }
	if err := publishPermissionRequestAnchored(filepath.Join(directory, "request"), request, check, parent); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "response"), response, 0600); err != nil {
		t.Fatal(err)
	}
	replaceOnObservation = replaceParent
	err = awaitPermissionResponseAnchored(t.Context(), filepath.Join(directory, "response"), digest, permission.NotAfter, holder, check, parent)
	if replaceParent {
		if err == nil || !strings.Contains(err.Error(), "permission parent changed") || replaceOnObservation {
			t.Fatalf("handover replacement at commit was not refused: %v", err)
		}
		if holder.Status().Accepted || holder.CheckPermission(t.Context(), facts, now) == nil {
			t.Fatal("refused handover left a live permission in the original Stock")
		}
		return
	}
	if err != nil {
		t.Fatalf("signed Permission was refused: %v", err)
	}
	if err := holder.CheckPermission(t.Context(), facts, now); err != nil {
		t.Fatalf("Stock did not retain the signed Permission: %v", err)
	}
}

func TestInstalledPermissionHandover(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "request")
	raw := []byte("public request fixture")
	check := func() error { return nil } // Filesystem mechanism only; no authority fixture.
	if err := publishPermissionRequest(path, raw, check); err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := publishPermissionRequest(path, raw, check); err != nil {
		t.Fatal(err)
	}
	again, err := os.Stat(path)
	if err != nil || !os.SameFile(original, again) {
		t.Fatal("retry replaced the original request", err)
	}
	if err := publishPermissionRequest(path, []byte("another holder request"), check); err == nil {
		t.Fatal("replaced a different request")
	}
	retained, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(retained, raw) {
		t.Fatal("refusal modified retained request", err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if err := publishPermissionRequest(path, raw, check); err == nil {
		t.Fatal("accepted nonprivate request")
	}
}

func TestInstalledPermissionRefusesSymlinkAndCancellation(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	path, target := filepath.Join(directory, "request"), filepath.Join(directory, "target")
	if err := os.WriteFile(target, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if err := publishPermissionRequest(path, []byte("replacement"), func() error { return nil }); err == nil {
		t.Fatal("followed request symlink")
	}
	raw, err := os.ReadFile(target)
	if err != nil || string(raw) != "untouched" {
		t.Fatal("symlink refusal changed target", err)
	}
	absent := filepath.Join(directory, "absent")
	if err := publishPermissionRequest(absent, []byte("request"), func() error { return context.Canceled }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(absent); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled admission created a request", err)
	}
}

func TestInstalledPermissionRefusesOriginalParentReplacement(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "handover")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "request")
	calls := 0
	check := func() error {
		calls++
		if calls == 3 {
			if err := os.Rename(directory, directory+"-original"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(directory, 0700); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	if err := publishPermissionRequest(path, []byte("public request"), check); err == nil {
		t.Fatal("accepted replacement parent")
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("wrote through replacement parent", err)
	}
	original, err := os.ReadFile(filepath.Join(directory+"-original", "request"))
	if err != nil || len(original) != 0 {
		t.Fatal("wrote request after original parent loss", err)
	}
}

func TestInstalledPermissionResponseCustody(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "response")
	expected := bytes.Repeat([]byte{7}, 228)
	if err := os.WriteFile(path, expected, 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := readPermissionResponse(path)
	if err != nil || !bytes.Equal(raw, expected) {
		t.Fatal("lost owned response bytes", err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if raw, err := readPermissionResponse(path); raw != nil || err == nil {
		t.Fatal("accepted shared response")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(directory, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if raw, err := readPermissionResponse(link); raw != nil || err == nil {
		t.Fatal("accepted response symlink")
	}
	if err := os.WriteFile(path, expected[:227], 0600); err != nil {
		t.Fatal(err)
	}
	if raw, err := readPermissionResponse(path); raw != nil || err == nil {
		t.Fatal("accepted partial response")
	}
}

func TestInstalledPermissionRetireRestart(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	requestPath := filepath.Join(directory, "request")
	responsePath := filepath.Join(directory, "response")
	check := func() error { return nil } // Filesystem mechanism only; no authority fixture.
	// First boot has no handover; retirement is a no-op.
	if err := retirePermissionHandover(requestPath, responsePath, check); err != nil {
		t.Fatal("first-boot retirement", err)
	}
	original := []byte("prior invocation public request")
	if err := publishPermissionRequest(requestPath, original, check); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(responsePath, bytes.Repeat([]byte{9}, 228), 0600); err != nil {
		t.Fatal(err)
	}
	// The single-shot publish rule is unchanged: a differing fresh request is
	// refused while the prior invocation's handover is retained.
	if err := publishPermissionRequest(requestPath, []byte("fresh invocation request"), check); err == nil {
		t.Fatal("replaced a prior invocation request without retirement")
	}
	// Retirement clears the prior handover so the fresh invocation can publish.
	if err := retirePermissionHandover(requestPath, responsePath, check); err != nil {
		t.Fatal("restart retirement", err)
	}
	if _, err := os.Lstat(requestPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("retirement retained the prior request", err)
	}
	if _, err := os.Lstat(responsePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("retirement retained the prior response", err)
	}
	fresh := []byte("fresh invocation request")
	if err := publishPermissionRequest(requestPath, fresh, check); err != nil {
		t.Fatal("fresh invocation publish after retirement", err)
	}
	retained, err := os.ReadFile(requestPath)
	if err != nil || !bytes.Equal(retained, fresh) {
		t.Fatal("fresh invocation request bytes", err)
	}
}

func TestInstalledPermissionRetireResponseBeforeRequest(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	requestPath := filepath.Join(directory, "request")
	responsePath := filepath.Join(directory, "response")
	if err := os.WriteFile(requestPath, []byte("prior request"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(responsePath, bytes.Repeat([]byte{9}, 228), 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	check := func() error {
		calls++
		if calls == 2 {
			return errors.New("interrupted after response retirement")
		}
		return nil
	}
	if err := retirePermissionHandover(requestPath, responsePath, check); err == nil {
		t.Fatal("accepted interrupted retirement")
	}
	if _, err := os.Lstat(responsePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("response not retired first", err)
	}
	if _, err := os.Lstat(requestPath); err != nil {
		t.Fatal("request removed before response retirement completed", err)
	}
}

func TestInstalledPermissionRetireRefusesForeignHandover(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	requestPath := filepath.Join(directory, "request")
	responsePath := filepath.Join(directory, "response")
	check := func() error { return nil }
	// A shared-mode request is not a private handover; retirement refuses and
	// retains it rather than removing a foreign file.
	if err := os.WriteFile(requestPath, []byte("shared request"), 0600); err != nil {
		t.Fatal(err)
	}
	// Apply the shared mode after creation so the test runner's umask cannot mask it.
	if err := os.Chmod(requestPath, 0644); err != nil {
		t.Fatal(err)
	}
	if err := retirePermissionHandover(requestPath, responsePath, check); err == nil {
		t.Fatal("retired a shared-mode request")
	}
	if _, err := os.Lstat(requestPath); err != nil {
		t.Fatal("refusal removed the foreign request", err)
	}
	if err := os.Chmod(requestPath, 0600); err != nil {
		t.Fatal(err)
	}
	// A symlink response is refused without touching its target.
	target := filepath.Join(directory, "target")
	if err := os.WriteFile(target, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, responsePath); err != nil {
		t.Fatal(err)
	}
	if err := retirePermissionHandover(requestPath, responsePath, check); err == nil {
		t.Fatal("retired a symlink response")
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != "untouched" {
		t.Fatal("symlink refusal changed target", err)
	}
	if _, err := os.Lstat(responsePath); err != nil {
		t.Fatal("refusal removed the symlink entry", err)
	}
}

func TestInstalledPermissionRetireRefusesParentReplacementAndCancellation(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "handover")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	requestPath := filepath.Join(directory, "request")
	responsePath := filepath.Join(directory, "response")
	if err := os.WriteFile(requestPath, []byte("prior request"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := retirePermissionHandover(requestPath, responsePath, func() error { return context.Canceled }); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled retirement", err)
	}
	if _, err := os.Lstat(requestPath); err != nil {
		t.Fatal("cancelled retirement removed the request", err)
	}
	calls := 0
	check := func() error {
		calls++
		if calls == 2 {
			if err := os.Rename(directory, directory+"-original"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(directory, 0700); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	if err := retirePermissionHandover(requestPath, responsePath, check); err == nil {
		t.Fatal("accepted replacement parent")
	}
}
