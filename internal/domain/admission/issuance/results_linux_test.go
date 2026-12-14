//go:build linux

package issuance

import "github.com/dianabuilds/ardents-network/internal/domain/admission/quota"

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/cloudflare/circl/blindsign/blindrsa"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuerprofile"
)

func resultFixture(t *testing.T, v Inventory, class uint8, count uint16, id byte) ([]byte, admission.Facts, quota.LedgerBinding, func([]byte)) {
	t.Helper()
	authority := ed25519.NewKeyFromSeed(make([]byte, 32))
	seed := make([]byte, 32)
	seed[0] = 1
	holder := ed25519.NewKeyFromSeed(seed)
	b := quota.LedgerBinding{Network: v.Binding.Network, Issuer: v.Binding.Issuer, Authority: [32]byte(authority.Public().(ed25519.PublicKey)), Profile: [32]byte{9}, Duty: 7, Start: v.Binding.Start, End: v.Binding.End}
	for _, k := range v.Keys {
		b.Keys = append(b.Keys, issuerprofile.Key{Window: k.Window, Class: k.Class, SPKI: append([]byte(nil), k.SPKI...)})
	}
	f := admission.Facts{Network: b.Network, Issuer: b.Issuer, Authority: b.Authority, Holder: [32]byte(holder.Public().(ed25519.PublicKey)), Duty: b.Duty, DutyNotBefore: b.Start, DutyNotAfter: b.End, Now: b.Start, Class: class, Count: uint32(count)}
	permission := make([]byte, 228)
	copy(permission, b.Network[:])
	copy(permission[32:], b.Issuer[:])
	binary.BigEndian.PutUint64(permission[64:], b.Duty)
	permission[72] = class
	copy(permission[104:], f.Holder[:])
	binary.BigEndian.PutUint64(permission[136:], uint64(b.Start.Unix()))
	binary.BigEndian.PutUint64(permission[144:], uint64(b.Start.Unix()+3600))
	for i := 0; i < 3; i++ {
		binary.BigEndian.PutUint32(permission[152+4*i:], 64)
	}
	copy(permission[164:], ed25519.Sign(authority, append([]byte("ardents-issuance-permission-v1\x00"), permission[:164]...)))
	spki := v.Keys[class-1].SPKI
	public, err := issuerprofile.ParseKey(spki)
	if err != nil {
		t.Fatal("SPKI")
	}
	client, e := blindrsa.NewClient(blindrsa.SHA384PSSDeterministic, public)
	if e != nil {
		t.Fatal(e)
	}
	elements := make([]byte, 0, int(count)*259)
	var verifiers []func([]byte)
	for i := 0; i < int(count); i++ {
		message := []byte{class, id, byte(i)}
		prepared, e := client.Prepare(rand.Reader, message)
		if e != nil {
			t.Fatal(e)
		}
		blinded, state, e := client.Blind(rand.Reader, prepared)
		if e != nil {
			t.Fatal(e)
		}
		keyID := sha256.Sum256(spki)
		elements = append(elements, 0, 2, keyID[31])
		elements = append(elements, blinded...)
		verifiers = append(verifiers, func(sig []byte) {
			final, e := client.Finalize(state, sig)
			if e != nil {
				t.Fatal(e)
			}
			digest := sha512.Sum384(prepared)
			if e = rsa.VerifyPSS(public, crypto.SHA384, digest[:], final, &rsa.PSSOptions{SaltLength: 48, Hash: crypto.SHA384}); e != nil {
				t.Fatal(e)
			}
		})
	}
	request := [32]byte{id}
	raw := append([]byte("ARDIBR01"), permission...)
	raw = append(raw, request[:]...)
	raw = append(raw, class)
	raw = binary.BigEndian.AppendUint64(raw, uint64(b.Start.Unix()))
	raw = append(raw, spki...)
	raw = binary.BigEndian.AppendUint16(raw, count)
	raw = append(raw, elements...)
	transcript := append([]byte("ardents-issuance-request-v1\x00"), permission[72:104]...)
	transcript = append(transcript, request[:]...)
	transcript = append(transcript, class)
	transcript = binary.BigEndian.AppendUint64(transcript, uint64(b.Start.Unix()))
	transcript = binary.BigEndian.AppendUint16(transcript, count)
	sum := sha256.Sum256(elements)
	transcript = append(transcript, sum[:]...)
	raw = append(raw, ed25519.Sign(holder, transcript)...)
	verify := func(response []byte) {
		if len(response) != 16347 || string(response[:8]) != "ARDIOR01" || response[8] != 1 || response[9] != byte(count) {
			t.Fatal("result grammar")
		}
		for i, verify := range verifiers {
			verify(response[10+i*256 : 10+(i+1)*256])
		}
		if !bytes.Equal(response[10+int(count)*256:], make([]byte, 16347-10-int(count)*256)) {
			t.Fatal("nonzero tail")
		}
	}
	return raw, f, b, verify
}
func resultOwners(t *testing.T) (Store, Inventory, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "keys")
	b := testBinding(1)
	if e := Initialize(t.Context(), root, b); e != nil {
		t.Fatal(e)
	}
	s, e := Open(t.Context(), root, b)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = s.Close() })
	v, e := s.Inventory()
	if e != nil {
		t.Fatal(e)
	}
	return s, v, filepath.Join(t.TempDir(), "results")
}
func TestConfirmedIssuanceRoundTrip(t *testing.T) {
	store, v, root := resultOwners(t)
	_, _, binding, _ := resultFixture(t, v, 1, 1, 1)
	ledgerRoot := filepath.Join(t.TempDir(), "admission")
	if e := quota.Initialize(ledgerRoot, binding); e != nil {
		t.Fatal(e)
	}
	l, e := quota.Open(ledgerRoot, binding)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	if e := InitializeResults(t.Context(), root, store, binding); e != nil {
		t.Fatal(e)
	}
	r, e := OpenResults(t.Context(), root, store, binding)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e := r.Issue(t.Context(), quota.DebitConfirmation{}, binding.Start); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	var last []byte
	var grant quota.DebitConfirmation
	for class := uint8(1); class <= 3; class++ {
		raw, f, _, verify := resultFixture(t, v, class, 32, class)
		outcome, c := l.DebitObserved(t.Context(), raw, f, quota.Bootstrap, func() (time.Time, error) { return f.Now, nil })
		if outcome != quota.Debited {
			t.Fatal(outcome)
		}
		response, replay, e := r.Issue(t.Context(), c, f.Now)
		if e != nil || replay {
			t.Fatal(e, replay)
		}
		verify(response)
		repeated, replay, e := r.Issue(t.Context(), c, f.Now)
		if e != nil || !replay || !bytes.Equal(repeated, response) {
			t.Fatal("retry", e)
		}
		last = response
		grant = c
	}
	later := binding.Start.Add(time.Second)
	before, err := os.ReadFile(filepath.Join(root, "results.journal"))
	if err != nil {
		t.Fatal(err)
	}
	repeated, replay, err := r.Issue(t.Context(), grant, later)
	if err != nil || !replay || !bytes.Equal(repeated, last) {
		t.Fatal("advance replay floor", err)
	}
	clear(repeated)
	copyOwner := r
	if e = r.Close(); e != nil {
		t.Fatal(e)
	}
	if copyOwner.state.records != nil {
		t.Fatal("closed owner retained journal index")
	}
	if e = copyOwner.Close(); e != nil {
		t.Fatal(e)
	}
	r, e = OpenResults(t.Context(), root, store, binding)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	if _, _, err := r.Issue(t.Context(), grant, binding.Start); !errors.Is(err, ErrValidity) {
		t.Fatal("lost replay floor", err)
	}
	restored, replay, e := r.Issue(t.Context(), grant, later)
	if e != nil || !replay || !bytes.Equal(last, restored) {
		t.Fatal("restart", e)
	}
	clear(restored)
	again, replay, err := r.Issue(t.Context(), grant, later)
	if err != nil || !replay || !bytes.Equal(again, last) {
		t.Fatal("aliased restored result", err)
	}
	after, err := os.ReadFile(filepath.Join(root, "results.journal"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("replay changed journal", err)
	}
	if _, _, e = r.Issue(t.Context(), grant, binding.End); !errors.Is(e, ErrValidity) {
		t.Fatal(e)
	}
	original := filepath.Join(store.state.path, "issuer.keys")
	held := filepath.Join(t.TempDir(), "held")
	if err := os.Rename(original, held); err != nil {
		t.Fatal(err)
	}
	refuseRetry := func(owner ResultStore) {
		t.Helper()
		if response, replay, err := owner.Issue(t.Context(), grant, later); !errors.Is(err, ErrUncertain) || replay || response != nil {
			t.Fatal("retry after key loss", err, replay)
		}
	}
	copyOwner = r
	refuseRetry(r)
	if err := os.Rename(held, original); err != nil {
		t.Fatal(err)
	}
	refuseRetry(copyOwner)
	if err := store.Check(); !errors.Is(err, ErrUnavailable) {
		t.Fatal("key loss forgotten", err)
	}
	if err := r.Close(); !errors.Is(err, ErrUnavailable) {
		t.Fatal("lost close cause", err)
	}
}
func TestResultWriteFaultsAndReopen(t *testing.T) {
	store, v, _ := resultOwners(t)
	raw, f, b, _ := resultFixture(t, v, 1, 1, 1)
	ledgerRoot := filepath.Join(t.TempDir(), "admission")
	if e := quota.Initialize(ledgerRoot, b); e != nil {
		t.Fatal(e)
	}
	l, e := quota.Open(ledgerRoot, b)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	outcome, c := l.DebitObserved(t.Context(), raw, f, quota.Bootstrap, func() (time.Time, error) { return f.Now, nil })
	if outcome != quota.Debited {
		t.Fatal(outcome)
	}
	for _, phase := range []string{"request-write", "response-write", "append-sync", "append-close", "floor-rename"} {
		t.Run(phase, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "results")
			if e := InitializeResults(t.Context(), root, store, b); e != nil {
				t.Fatal(e)
			}
			r, e := OpenResults(t.Context(), root, store, b)
			if e != nil {
				t.Fatal(e)
			}
			r.state.fault = func(p string) error {
				if p == phase {
					return errors.New("injected")
				}
				return nil
			}
			now := f.Now
			if phase == "floor-rename" {
				now = now.Add(time.Second)
			}
			if _, _, e = r.Issue(t.Context(), c, now); !errors.Is(e, ErrUncertain) {
				t.Fatal(e)
			}
			if _, _, e = r.Issue(t.Context(), c, now); !errors.Is(e, ErrUncertain) {
				t.Fatal("owner not terminal")
			}
			_ = r.Close()
			reopened, e := OpenResults(t.Context(), root, store, b)
			if phase == "response-write" || phase == "floor-rename" {
				if e == nil {
					_ = reopened.Close()
					t.Fatal("partial accepted")
				}
			} else {
				if e != nil {
					t.Fatal(e)
				}
				response, replay, e := reopened.Issue(t.Context(), c, f.Now)
				if e != nil || len(response) != 16347 || (phase != "request-write" && !replay) {
					t.Fatal(e, replay)
				}
				_ = reopened.Close()
			}
			again, _ := l.DebitObserved(t.Context(), raw, f, quota.Bootstrap, func() (time.Time, error) { return f.Now, nil })
			if again != quota.AlreadyDebited {
				t.Fatal("refunded", again)
			}
		})
	}
}
func TestResultTampering(t *testing.T) {
	store, v, _ := resultOwners(t)
	_, _, b, _ := resultFixture(t, v, 1, 1, 1)
	for _, name := range []string{"results.pin", "results.floor", "results.journal", "results.pending", "extra"} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "results")
			if e := InitializeResults(t.Context(), root, store, b); e != nil {
				t.Fatal(e)
			}
			if e := os.WriteFile(filepath.Join(root, name), []byte("corrupt"), 0600); e != nil {
				t.Fatal(e)
			}
			if r, e := OpenResults(t.Context(), root, store, b); e == nil {
				_ = r.Close()
				t.Fatal("corrupt accepted")
			}
		})
	}
}

func TestResultPermissionsSubstitutionAndBusy(t *testing.T) {
	store, v, _ := resultOwners(t)
	_, _, b, _ := resultFixture(t, v, 1, 1, 1)
	for _, attack := range []string{"mode", "root-mode", "symlink", "hardlink", "missing", "binding"} {
		t.Run(attack, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "results")
			if e := InitializeResults(t.Context(), root, store, b); e != nil {
				t.Fatal(e)
			}
			name := filepath.Join(root, "results.journal")
			switch attack {
			case "mode":
				if e := os.Chmod(name, 0644); e != nil {
					t.Fatal(e)
				}
			case "root-mode":
				if e := os.Chmod(root, 0755); e != nil {
					t.Fatal(e)
				}
			case "symlink":
				if e := os.Rename(name, name+".saved"); e != nil {
					t.Fatal(e)
				}
				if e := os.Symlink(name+".saved", name); e != nil {
					t.Fatal(e)
				}
			case "hardlink":
				if e := os.Link(name, filepath.Join(filepath.Dir(root), "linked")); e != nil {
					t.Fatal(e)
				}
			case "missing":
				if e := os.Remove(name); e != nil {
					t.Fatal(e)
				}
			case "binding":
				b2 := b
				b2.Profile[0]++
				if r, e := OpenResults(t.Context(), root, store, b2); e == nil {
					_ = r.Close()
					t.Fatal("binding accepted")
				}
				return
			}
			if r, e := OpenResults(t.Context(), root, store, b); e == nil {
				_ = r.Close()
				t.Fatal("attack accepted")
			}
		})
	}
	root := filepath.Join(t.TempDir(), "results")
	if e := InitializeResults(t.Context(), root, store, b); e != nil {
		t.Fatal(e)
	}
	r, e := OpenResults(t.Context(), root, store, b)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := OpenResults(t.Context(), root, store, b); !errors.Is(e, ErrBusy) {
		t.Fatal(e)
	}
	path := filepath.Join(root, "results.journal")
	saved, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(path, path+".old"); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, saved, 0600); e != nil {
		t.Fatal(e)
	}
	if e = r.Close(); e == nil {
		t.Fatal("cleanup lost substitution")
	}
	if r.Close() == nil {
		t.Fatal("close retry lost error")
	}
}

func resultTree(t *testing.T, root string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string, len(entries))
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(root, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = string(raw)
	}
	return files
}

// A first initialization interrupted between creating one of its first files
// and finishing it leaves a directory that neither OpenResults nor a repeated
// InitializeResults ever uses: nothing repairs or replaces it. Such a directory
// never held results, so the initialization starts over on a new vacant path.
func TestResultInterruptedFirstCreationIsRefusedAndNeverReplaced(t *testing.T) {
	store, inventory, root := resultOwners(t)
	_, _, binding, _ := resultFixture(t, inventory, 1, 1, 1)
	for _, state := range []struct {
		name  string
		files []string
	}{
		{"pin-only", []string{"results.pin"}},
		{"pin-lock", []string{"results.pin", "results.lock"}},
		{"pin-lock-journal", []string{"results.pin", "results.lock", "results.journal"}},
		{"leftover-pending", nil},
	} {
		t.Run(state.name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "results")
			if state.name == "leftover-pending" {
				if err := InitializeResults(t.Context(), directory, store, binding); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(directory, "results.pending"), []byte{1}, 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Mkdir(directory, 0700); err != nil {
					t.Fatal(err)
				}
				for _, name := range state.files {
					raw := []byte("interrupted")
					if name == "results.lock" {
						raw = nil
					}
					if name == "results.journal" {
						raw = make([]byte, 32)
					}
					if err := os.WriteFile(filepath.Join(directory, name), raw, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			before := resultTree(t, directory)
			if results, err := OpenResults(t.Context(), directory, store, binding); err == nil {
				_ = results.Close()
				t.Fatal("interrupted first creation was accepted")
			}
			if err := InitializeResults(t.Context(), directory, store, binding); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("repeated initialization of an interrupted directory: %v", err)
			}
			if after := resultTree(t, directory); !reflect.DeepEqual(before, after) {
				t.Fatalf("refused directory changed: %v -> %v", before, after)
			}
		})
	}
	// Control: the first initialization of a new vacant path succeeds.
	if err := InitializeResults(t.Context(), root, store, binding); err != nil {
		t.Fatalf("first initialization of a vacant results directory refused: %v", err)
	}
	results, err := OpenResults(t.Context(), root, store, binding)
	if err != nil {
		t.Fatal(err)
	}
	if err := results.Close(); err != nil {
		t.Fatal(err)
	}
}
