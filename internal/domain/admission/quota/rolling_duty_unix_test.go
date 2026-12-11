//go:build unix

package quota

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

func TestRollingDutyRetainsLegacyDebitsAndSerializesNewCredit(t *testing.T) {
	const (
		currentHour = 7200
		dutyEnd     = 10800
		previousAt  = currentHour - 2
		expiry      = previousAt + 3600
		limit       = 65_536
	)
	_, _, binding := batchFixtureAt(t, currentHour, dutyEnd, 2, 32, limit, 1)
	root := filepath.Join(t.TempDir(), "ledger")
	if err := Initialize(root, binding); err != nil {
		t.Fatal(err)
	}
	// Both peaks satisfy the v1 per-hour rule. At reopen their combined
	// rolling debit is 131071. The retained current-hour batch can still retry.
	journal, retry := writeLegacyDebits(t, root, binding,
		legacyDebitGroup{previousAt, limit}, legacyDebitGroup{currentHour, limit - 1})

	ledger, err := Open(root, binding)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ledger.Close() })
	_, retried, _ := batchFixtureAt(t, currentHour, dutyEnd, 2, 31, limit, 1)
	for range 2 {
		outcome, confirmation := ledger.DebitVerified(t.Context(), retry, retried, Admitted)
		if _, _, _, _, ok := confirmation.Snapshot(); outcome != AlreadyDebited || !ok {
			t.Fatalf("exact retry while rolling quota is over capacity: %s, confirmation %t", outcome, ok)
		}
	}

	probe, facts, _ := batchFixtureAt(t, currentHour, dutyEnd, 1, 1, limit, 1)
	if got := debitOutcome(ledger, t.Context(), probe, facts, Admitted); got != Exhausted {
		t.Fatalf("hour boundary released committed debit: %s", got)
	}
	facts.Now = time.Unix(expiry-1, 0).UTC()
	if got := debitOutcome(ledger, t.Context(), probe, facts, Admitted); got != Exhausted {
		t.Fatalf("one second before expiry: %s", got)
	}
	readJournal := func() []byte {
		t.Helper()
		body, err := os.ReadFile(filepath.Join(root, "admission.journal"))
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	if !bytes.Equal(readJournal(), journal) {
		t.Fatal("refusal or retry appended a debit")
	}

	// At the exact rolling boundary the previous peak ages out. Only one
	// token is available because the current-hour peak remains. Every caller
	// has a distinct signed request, and the winning request is replayable.
	facts.Now = time.Unix(expiry, 0).UTC()
	const contenders = 16
	var wg sync.WaitGroup
	var outcomes [contenders]admission.Outcome
	var requests [contenders][]byte
	start := make(chan struct{})
	ctx := t.Context()
	for i := range requests {
		requests[i], _, _ = batchFixtureAt(t, currentHour, dutyEnd, 1, 1, limit, byte(i+2))
		wg.Go(func() {
			<-start
			outcomes[i] = debitOutcome(ledger, ctx, requests[i], facts, Admitted)
		})
	}
	close(start)
	wg.Wait()
	var winner []byte
	for i, result := range outcomes {
		switch result {
		case Debited:
			if winner != nil {
				t.Fatal("concurrent distinct requests exceeded the duty limit")
			}
			winner = requests[i]
		case Exhausted:
		default:
			t.Fatalf("unexpected concurrent result %s", result)
		}
	}
	if winner == nil {
		t.Fatal("debit exactly sixty minutes old failed to release its quota")
	}
	if got := debitOutcome(ledger, t.Context(), probe, facts, Admitted); got != Exhausted {
		t.Fatalf("successful live debit did not close the window: %s", got)
	}
	committed := readJournal()
	if len(committed) != len(journal)+recordSize || !bytes.HasPrefix(committed, journal) {
		t.Fatal("expected exactly one appended debit and unchanged legacy history")
	}
	if err := ledger.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(root, binding)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	facts.Now = facts.Now.Add(-time.Second) // still inside the same Permission
	if got := debitOutcome(reopened, t.Context(), winner, facts, Admitted); got != admission.Validity {
		t.Fatalf("persisted floor did not reject rollback on exact retry: %s", got)
	}
	if got := debitOutcome(reopened, t.Context(), probe, facts, Admitted); got != admission.Validity {
		t.Fatalf("persisted floor did not reject rollback on fresh request: %s", got)
	}
	facts.Now = facts.Now.Add(time.Second)
	if got := debitOutcome(reopened, t.Context(), winner, facts, Admitted); got != AlreadyDebited {
		t.Fatalf("winning request was lost across reopen: %s", got)
	}
	if got := debitOutcome(reopened, t.Context(), probe, facts, Admitted); got != Exhausted {
		t.Fatalf("reopen lost the concurrent debit: %s", got)
	}
	if !bytes.Equal(committed, readJournal()) {
		t.Fatal("rollback, refusal or exact retry changed the journal")
	}
}

func TestRollingDutyAgesDebitsFromSameHourSeparately(t *testing.T) {
	const (
		firstAt  = 7170
		secondAt = 7180
		hour     = 7200
		dutyEnd  = 10800
		limit    = 65_536
	)
	first, facts, binding := batchFixtureAt(t, hour, dutyEnd, 1, 1, limit, 1)
	second, _, _ := batchFixtureAt(t, hour, dutyEnd, 1, 1, limit, 2)
	both, bothFacts, _ := batchFixtureAt(t, hour, dutyEnd, 1, 2, limit, 3)
	root := filepath.Join(t.TempDir(), "ledger")
	if err := Initialize(root, binding); err != nil {
		t.Fatal(err)
	}
	writeLegacyDebits(t, root, binding, legacyDebitGroup{firstAt, 1},
		legacyDebitGroup{secondAt, 1}, legacyDebitGroup{hour, limit - 2})
	ledger, err := Open(root, binding)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ledger.Close() })
	expect := func(ledger *Ledger, at int64, raw []byte, facts admission.Facts, want admission.Outcome) {
		t.Helper()
		facts.Now = time.Unix(at, 0).UTC()
		if got := debitOutcome(ledger, t.Context(), raw, facts, Admitted); got != want {
			t.Fatalf("at %d: got %s, want %s", at, got, want)
		}
	}
	expect(ledger, firstAt+3599, first, facts, Exhausted)
	expect(ledger, firstAt+3600, both, bothFacts, Exhausted)
	expect(ledger, firstAt+3600, first, facts, Debited)
	if err := ledger.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root, binding)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	expect(reopened, secondAt+3599, second, facts, Exhausted)
	expect(reopened, secondAt+3600, second, facts, Debited)
	expect(reopened, secondAt+3600, both, bothFacts, Exhausted)
}

type legacyDebitGroup struct {
	at    int64
	count int
}

// Write a committed v1 snapshot in one operation, using signed, verified
// batches and the v1 record format. This avoids thousands of fsyncs per test.
func writeLegacyDebits(t *testing.T, root string, binding LedgerBinding, groups ...legacyDebitGroup) ([]byte, []byte) {
	t.Helper()
	path := filepath.Join(root, "admission.journal")
	journal, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var tail [32]byte
	copy(tail[:], journal)
	header := tail
	var retry []byte
	var id uint32
	for _, peak := range groups {
		hour := peak.at / 3600 * 3600
		raw, facts, _ := batchFixtureAt(t, hour, binding.End.Unix(), 2, 32, 65_536, 0xff)
		facts.Now = time.Unix(peak.at, 0).UTC()
		for remaining := peak.count; remaining > 0; remaining -= int(facts.Count) {
			if count := min(remaining, 32); count != int(facts.Count) {
				raw, _, _ = batchFixtureAt(t, hour, binding.End.Unix(), 2, uint16(count), 65_536, 0xff)
				facts.Count = uint32(count)
			}
			id++
			binary.BigEndian.PutUint32(raw[237:241], id)
			resignPermissionBatch(t, raw)
			batch, outcome := verifyBatch(t.Context(), raw, facts, binding)
			if outcome != admission.Accepted {
				t.Fatalf("invalid v1 fixture batch at %d: %s", peak.at, outcome)
			}
			record := recordBytes(debitRecord{batch: batch, kind: Admitted, now: uint64(peak.at)}, tail)
			record[len(record)-1] = 1
			journal = append(journal, record...)
			copy(tail[:], record[len(record)-33:len(record)-1])
		}
		retry = raw
	}
	if err := os.WriteFile(path, journal, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "admission.floor"), floorBytes(uint64(groups[len(groups)-1].at), header), 0600); err != nil {
		t.Fatal(err)
	}
	return journal, retry
}
