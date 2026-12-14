//go:build unix

package quota

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

func resignPermissionBatch(t *testing.T, raw []byte) {
	t.Helper()
	authority := ed25519.NewKeyFromSeed(make([]byte, 32))
	seed := make([]byte, 32)
	seed[0] = 1
	holder := ed25519.NewKeyFromSeed(seed)
	copy(raw[172:236], ed25519.Sign(authority, append([]byte("ardents-issuance-permission-v1\x00"), raw[8:172]...)))
	transcript := append([]byte("ardents-issuance-request-v1\x00"), raw[80:112]...)
	transcript = append(transcript, raw[236:277]...)
	transcript = append(transcript, raw[623:625]...)
	sum := sha256.Sum256(raw[625 : len(raw)-64])
	transcript = append(transcript, sum[:]...)
	copy(raw[len(raw)-64:], ed25519.Sign(holder, transcript))
}

func writerFixture(t *testing.T) (*Ledger, string, LedgerBinding, []byte, admission.Facts) {
	t.Helper()
	raw, facts, binding := batchFixtureAt(t, 3600, 10800, 2, 1, 65_536, 1)
	root := filepath.Join(t.TempDir(), "quota")
	if err := Initialize(root, binding); err != nil {
		t.Fatal(err)
	}
	ledger := reopenWriter(t, root, binding)
	return ledger, root, binding, raw, facts
}

func reopenWriter(t *testing.T, root string, binding LedgerBinding) *Ledger {
	t.Helper()
	l, err := Open(root, binding)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func writerBytes(t *testing.T, root, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestWriterV2CloseJoinsSealAndBlocksEveryOtherDebit(t *testing.T) {
	l, root, binding, raw, facts := writerFixture(t)
	type response struct {
		outcome admission.Outcome
		proof   DebitConfirmation
	}
	entered, release := make(chan struct{}), make(chan struct{})
	answer := make(chan response, 1)
	ctx := t.Context()
	go func() {
		observe := func() (time.Time, error) {
			close(entered)
			<-release
			// The real Issuer observer also checks the same ledger.
			return facts.Now.Add(time.Second + time.Nanosecond), l.Check()
		}
		o, c := l.DebitObserved(ctx, raw, facts, Admitted, observe)
		answer <- response{o, c}
	}()
	select {
	case <-entered:
	case premature := <-answer:
		t.Fatalf("debit returned before observing: %s", premature.outcome)
	case <-time.After(5 * time.Second):
		t.Fatal("observer was not reached")
	}
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	if length := len(writerBytes(t, root, "admission.journal")); length != 32+recordSize {
		t.Fatalf("expected a durable debit without seal, journal length %d", length)
	}
	never := func() (time.Time, error) {
		t.Error("another operation obtained the observation slot")
		return time.Time{}, ErrUnavailable
	}
	other, _, _ := batchFixtureAt(t, 3600, 10800, 2, 1, 65_536, 2)
	for _, request := range [][]byte{raw, other} {
		if got, _ := l.DebitObserved(ctx, request, facts, Admitted, never); got != Busy {
			t.Fatalf("concurrent new/replayed debit: %s", got)
		}
	}
	if err := l.RecoverObserved(ctx, never); !errors.Is(err, ErrBusy) {
		t.Fatalf("recovery did not join the original observation: %v", err)
	}
	closed := make(chan error, 1)
	go func() { closed <- l.Close() }()
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for {
		l.state.mu.Lock()
		closing := l.state.closing
		l.state.mu.Unlock()
		if closing {
			break
		}
		if wait.Err() != nil {
			t.Fatal("Close did not start")
		}
		runtime.Gosched()
	}
	select {
	case <-closed:
		t.Fatal("Close returned while the original observation was live")
	default:
	}
	if another, err := Open(root, binding); !errors.Is(err, ErrBusy) {
		if another != nil {
			_ = another.Close()
		}
		t.Fatalf("lease escaped during Close: %v", err)
	}
	if got, _ := l.DebitObserved(ctx, raw, facts, Admitted, never); got != Unavailable {
		t.Fatalf("Close did not stop new admission: %s", got)
	}
	close(release)
	result := <-answer
	if _, _, _, _, ok := result.proof.Snapshot(); result.outcome != admission.Canceled || ok {
		t.Fatalf("late observation minted after Close: %s, proof %t", result.outcome, ok)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	l = reopenWriter(t, root, binding)
	facts.Now = facts.Now.Add(time.Second)
	got, proof := l.DebitObserved(ctx, raw, facts, Admitted, never)
	_, kept, kind, checked, ok := proof.Snapshot()
	wantDigest, _ := BindingDigest(binding)
	gotDigest, _ := BindingDigest(kept)
	if got != AlreadyDebited || !ok || gotDigest != wantDigest || kind != Admitted || !checked.Equal(facts.Now) {
		t.Fatalf("sealed retry changed original binding or result: %s, proof %t", got, ok)
	}
}

func TestWriterV2RecoversExactDebitAfterObservationAndSyncFailures(t *testing.T) {
	for _, phase := range []string{"observer", "cancel", "rollback", "custody lost", "commit-sync", "floor-sync", "floor-rename", "seal-journal-write", "seal-commit-sync", "seal-journal-commit"} {
		t.Run(phase, func(t *testing.T) {
			l, root, binding, raw, facts := writerFixture(t)
			cause := errors.New(phase)
			l.state.fault = func(at string) error {
				if at == phase {
					return cause
				}
				return nil
			}
			request, cancel := context.WithCancel(t.Context())
			defer cancel()
			got, grant := l.DebitObserved(request, raw, facts, Admitted, func() (time.Time, error) {
				switch phase {
				case "observer":
					return time.Time{}, cause
				case "cancel":
					cancel()
				case "rollback":
					return facts.Now.Add(-time.Second), nil
				case "custody lost":
					if err := os.Rename(filepath.Join(root, "admission.journal"), filepath.Join(root, "held")); err != nil {
						t.Fatal(err)
					}
				}
				return facts.Now.Add(7*time.Second + time.Nanosecond), nil
			})
			if phase == "cancel" {
				_, _, _, _, minted := grant.Snapshot()
				if got != admission.Canceled || minted || l.Check() != nil {
					t.Fatalf("canceled request affected healthy custody: %s, confirmation %t, error %v", got, minted, l.Check())
				}
				facts.Now = facts.Now.Add(7 * time.Second)
				got, _ := l.DebitObserved(t.Context(), raw, facts, Admitted, func() (time.Time, error) {
					t.Error("cancellation retry tried to reseal")
					return time.Time{}, ErrUnavailable
				})
				if got != AlreadyDebited {
					t.Fatal(got)
				}
				return
			}
			switch phase {
			case "rollback":
				cause = ErrInvalid
			case "custody lost":
				cause = ErrUnavailable
			}
			if _, _, _, _, ok := grant.Snapshot(); got != Uncertain || ok || !errors.Is(l.Check(), cause) {
				t.Fatalf("got %s, grant %t, cause %v", got, ok, l.Check())
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}

			if phase == "custody lost" {
				if err := os.Rename(filepath.Join(root, "held"), filepath.Join(root, "admission.journal")); err != nil {
					t.Fatal(err)
				}
			}
			l, err := Open(root, binding)
			if phase == "seal-journal-commit" || phase == "floor-rename" {
				if !errors.Is(err, ErrUnavailable) {
					if l != nil {
						_ = l.Close()
					}
					t.Fatalf("partial seal frame was admitted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			before := writerBytes(t, root, "admission.journal")
			original := facts.Now
			facts.Now = original.Add(12 * time.Second)
			sealed := phase == "seal-commit-sync"
			if !sealed {
				if got, _ := l.DebitObserved(t.Context(), raw, facts, Admitted, func() (time.Time, error) {
					t.Error("ordinary retry tried to complete an unsealed debit")
					return time.Time{}, ErrUnavailable
				}); got != Busy {
					t.Fatalf("unsealed debit accepted a fresh operation: %s", got)
				}
			}
			observations := 0
			if err := l.RecoverObserved(t.Context(), func() (time.Time, error) {
				observations++
				return facts.Now.Add(time.Nanosecond), l.Check()
			}); err != nil {
				t.Fatal(err)
			}
			wantSize, age := len(before), 8
			if !sealed {
				wantSize += sealSize
				age = 13
			}
			journal := writerBytes(t, root, "admission.journal")
			if len(journal) != wantSize || !bytes.HasPrefix(journal, before) ||
				(observations == 0) != sealed || len(l.state.records) != 1 {
				t.Fatal("recovery duplicated a debit or an already visible seal")
			}
			if got, _ := l.DebitObserved(t.Context(), raw, facts, Admitted, func() (time.Time, error) {
				t.Error("exact retry tried to observe a second seal")
				return time.Time{}, ErrUnavailable
			}); got != AlreadyDebited {
				t.Fatalf("exact retry after recovery: %s", got)
			}
			bound := uint64(original.Unix()) + uint64(age) + issuerDutyWindowSeconds
			if l.state.duty.usedAt(bound-1) != 1 || l.state.duty.usedAt(bound) != 0 {
				t.Fatal("debit was not held until 60 minutes from the post-sync observation")
			}
		})
	}
}

func TestWriterV2UsesPostSyncRollingCapacityInLiveDebitAndReplay(t *testing.T) {
	const (
		firstAt    = 3900
		sealAt     = firstAt + 7
		expires    = sealAt + 1 + issuerDutyWindowSeconds
		lastSealAt = sealAt + 3
	)
	l, root, binding, _, _ := writerFixture(t)
	chain, header := l.state.tail, l.state.header
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	journal := append([]byte(nil), header[:]...)
	raw, facts, _ := batchFixtureAt(t, 3600, 10800, 2, 32, 65_536, 255)
	facts.Now = time.Unix(firstAt, 0).UTC()
	coin := time.Unix(sealAt, 1).UTC()
	for i := range uint32(65536 / 32) {
		if i == 1 {
			facts.Now = coin.Truncate(time.Second)
		}
		if i == 65536/32-1 {
			coin = time.Unix(lastSealAt, 0).UTC()
		}
		binary.BigEndian.PutUint32(raw[237:241], i+1)
		resignPermissionBatch(t, raw)
		batch, got := verifyBatch(t.Context(), raw, facts, binding)
		if got != admission.Accepted {
			t.Fatal("invalid signed fixture", got)
		}
		payload := recordBytes(debitRecord{batch: batch, kind: Admitted, now: uint64(facts.Now.Unix())}, chain)
		payload[recordSize-1] = 1
		journal = append(journal, payload...)
		copy(chain[:], payload[recordSize-33:recordSize-1])
		seal := unsealedDebit{end: uint64(len(journal)), hash: chain}.sealBytes(coin)
		seal[sealSize-1] = 1
		journal = append(journal, seal...)
		copy(chain[:], seal[sealFields:sealSize-1])
	}
	path := filepath.Join(root, "admission.journal")
	floor := filepath.Join(root, "admission.floor")
	put := func(path string, raw []byte) {
		t.Helper()
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}

	// A canonical committed row would be valid in the next UTC hour under
	// v1 policy, but its v2 replay must refuse spending before the seal ages.
	second, nextFacts, _ := batchFixtureAt(t, 7200, 10800, 2, 1, 65_536, 1)
	nextFacts.Now = time.Unix(expires-1, 0).UTC()
	batch, outcome := verifyBatch(t.Context(), second, nextFacts, binding)
	if outcome != admission.Accepted {
		t.Fatal("invalid second signed fixture", outcome)
	}
	overdraw := recordBytes(debitRecord{batch: batch, kind: Admitted, now: expires - 1}, chain)
	overdraw[recordSize-1] = 1
	put(path, append(append([]byte(nil), journal...), overdraw...))
	put(floor, floorBytes(expires-1, header))
	if invalid, err := Open(root, binding); !errors.Is(err, ErrUnavailable) {
		if invalid != nil {
			_ = invalid.Close()
		}
		t.Fatalf("v2 reopen accepted a rolling overdraw: %v", err)
	}

	put(path, journal)
	l = reopenWriter(t, root, binding)
	observe := func() (time.Time, error) { return nextFacts.Now, l.Check() }
	if got, _ := l.DebitObserved(t.Context(), second, nextFacts, Admitted, observe); got != Exhausted {
		t.Fatalf("v2 released at the pre-sync boundary: %s", got)
	}
	nextFacts.Now = nextFacts.Now.Add(time.Second)
	if got, _ := l.DebitObserved(t.Context(), second, nextFacts, Admitted, observe); got != Debited {
		t.Fatalf("v2 did not release at the post-sync boundary: %s", got)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	l = reopenWriter(t, root, binding)
	if got, _ := l.DebitObserved(t.Context(), second, nextFacts, Admitted, observe); got != AlreadyDebited {
		t.Fatalf("v2 replay lost the valid row: %s", got)
	}
	if before := l.state.duty.usedAt(lastSealAt + issuerDutyWindowSeconds - 1); before != 33 {
		t.Fatalf("same-hour later debit aged with the first group: remaining %d", before)
	}
	if after := l.state.duty.usedAt(lastSealAt + issuerDutyWindowSeconds); after != 1 {
		t.Fatalf("same-hour later debit did not age at its own boundary: remaining %d", after)
	}
}

func TestReplayAcceptsOnlyCompleteFrameBoundaries(t *testing.T) {
	l, root, binding, raw, f := writerFixture(t)
	if out, _ := l.DebitObserved(t.Context(), raw, f, Admitted, func() (time.Time, error) { return f.Now, nil }); out != Debited {
		t.Fatal(out)
	}
	header := l.state.header
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	journal := writerBytes(t, root, "admission.journal")
	debitEnd := sha256.Size + recordSize
	if len(journal) != debitEnd+sealSize {
		t.Fatal("unexpected journal size")
	}
	for end := 0; end <= len(journal); end++ {
		s := ledgerState{binding: binding, header: header, tail: header, floor: uint64(f.Now.Unix()), records: map[[32]byte]debitRecord{}, used: map[quotaKey]uint64{}, permissions: map[[32]byte]permissionQuota{}}
		err := s.replayObserved(bytes.NewReader(journal[:end]), int64(end))
		complete := end == sha256.Size || end == debitEnd || end == len(journal)
		if (err == nil) != complete || (s.pending != nil) != (end == debitEnd) {
			t.Fatalf("end %d err %v pending %t", end, err, s.pending != nil)
		}
	}
}
