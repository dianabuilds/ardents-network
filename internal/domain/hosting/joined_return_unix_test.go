//go:build linux || darwin

package hosting

import (
	"errors"
	"os"
	"testing"
	"time"
)

func reserveJoinedReturn(t *testing.T, owner *Budget, now time.Time) (*Reservation, *Reservation, *Reservation) {
	t.Helper()
	original, err := owner.Reserve(t.Context(), confirmationRequest(now, 100))
	if err != nil {
		t.Fatal(err)
	}
	request := AdditionalReservationRequest{Work: JointTraffic{Tx: 50, Total: 50}}
	first, err := owner.ReserveAdditionalJoint(t.Context(), original, request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := owner.ReserveAdditionalJoint(t.Context(), original, request)
	if err != nil {
		t.Fatal(err)
	}
	return original, first, second
}

func TestJoinedAdditionalReturnsUseOneTransaction(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	original, first, second := reserveJoinedReturn(t, owner, *now)
	unrelated, err := owner.Reserve(t.Context(), confirmationRequest(*now, 60))
	if err != nil {
		t.Fatal(err)
	}
	if err := first.ReturnThroughOriginal(); err != nil {
		t.Fatal(err)
	}
	if err := original.ReleaseJoined(); !errors.Is(err, ErrReservationInUse) {
		t.Fatalf("original returned while an addition was still held: %v", err)
	}
	state, err := readCommittedHostingState(owner.root)
	if err != nil || state.Reserved != 280 {
		t.Fatalf("return transfer changed the journal: held=%d, err=%v", state.Reserved, err)
	}
	firstCopy, secondCopy := *first, *second
	start := make(chan struct{})
	results := make(chan error, 4)
	for _, addition := range []*Reservation{first, &firstCopy, second, &secondCopy} {
		go func() {
			<-start
			results <- addition.ReturnThroughOriginal()
		}()
	}
	close(start)
	for range cap(results) {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if err := secondCopy.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}

	var files, directories int
	owner.syncFile = func(file *os.File) error {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if info.IsDir() {
			directories++
		} else {
			files++
		}
		return file.Sync()
	}
	reading.Interfaces[0].Tx += 7
	originalCopy := *original
	go func() { results <- original.ReleaseJoined() }()
	go func() { results <- originalCopy.ReleaseJoined() }()
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	state, err = readCommittedHostingState(owner.root)
	if err != nil || state.Reserved != 70 || state.Used != 107 || files != 1 || directories != 1 {
		t.Fatalf("joined return: held=%d, used=%d, syncs=%d/%d, err=%v", state.Reserved, state.Used, files, directories, err)
	}
	if err := unrelated.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openHostingFixture(t, root, reading, now)
	view, err := reopened.Observe(t.Context())
	if err != nil || view.ReservedBytes != 0 || view.UsedBytes != 107 {
		t.Fatalf("reopened budget: %+v, err=%v", view, err)
	}
}

func TestJoinedAdditionalReturnRetainsSyncFailure(t *testing.T) {
	for _, tc := range []struct {
		name      string
		directory bool
		reserved  uint64
		used      uint64
	}{
		{"before rename", false, 210, 100},
		{"after rename", true, 0, 107},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, reading, now := hostingFixture(t)
			owner := openHostingFixture(t, root, reading, now)
			original, first, second := reserveJoinedReturn(t, owner, *now)
			for _, addition := range []*Reservation{first, second} {
				if err := addition.ReturnThroughOriginal(); err != nil {
					t.Fatal(err)
				}
			}
			reading.Interfaces[0].Tx += 7
			fault := errors.New("original sync fault")
			owner.syncFile = failPeriodSync(tc.directory, fault)
			result := original.ReleaseJoined()
			if !errors.Is(result, ErrUncertain) || !errors.Is(result, fault) {
				t.Fatalf("joined return lost the uncertainty or its cause: %v", result)
			}
			owner.syncFile = (*os.File).Sync
			copyOriginal := *original
			if err := copyOriginal.ReleaseJoined(); err != result {
				t.Fatalf("repeated joined return changed its original result: %v", err)
			}
			if err := first.ReleaseJoined(); err != nil {
				t.Fatalf("transferred handle performed another return: %v", err)
			}
			state, err := readCommittedHostingState(owner.root)
			if err != nil || state.Reserved != tc.reserved || state.Used != tc.used {
				t.Fatalf("committed state: held=%d, used=%d, err=%v", state.Reserved, state.Used, err)
			}
			if err := owner.Close(); err != nil {
				t.Fatal(err)
			}
			if !tc.directory {
				if reopened, err := Open(root); reopened != nil || !errors.Is(err, ErrUncertain) {
					t.Fatalf("reopened incomplete replacement: %v, %v", reopened, err)
				}
				return
			}
			reopened := openHostingFixture(t, root, reading, now)
			view, err := reopened.Observe(t.Context())
			if err != nil || view.ReservedBytes != 0 || view.UsedBytes != 107 {
				t.Fatalf("reopened renamed state: %+v, err=%v", view, err)
			}
		})
	}
}

func TestRefillsKeepOneBorrowerUntilJoined(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	original, err := owner.Reserve(t.Context(), confirmationRequest(*now, 100))
	if err != nil {
		t.Fatal(err)
	}
	work := JointTraffic{Tx: 10, Rx: 10, Total: 10}
	var group func() error
	for i := 1; i <= 69; i++ {
		resolve, err := owner.ReserveRefill(t.Context(), original, work)
		if err != nil {
			t.Fatal(i, err)
		}
		next, err := resolve(true)
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			group = next
		} else if next != nil {
			t.Fatal("duplicate return handle")
		}
		if group == nil || original.borrowers != 1 || original.refills.workBytes != uint64(10*i) {
			t.Fatal("missing coverage", i)
		}
	}
	if _, err := owner.ReserveRefill(t.Context(), original, work); !errors.Is(err, ErrCapacity) {
		t.Fatal("oversubscribed period", err)
	}
	if err := original.ReleaseJoined(); !errors.Is(err, ErrReservationInUse) {
		t.Fatal("premature return", err)
	}
	if err := group(); err != nil {
		t.Fatal(err)
	}
	if err := group(); err != nil {
		t.Fatal(err)
	}
	state, err := readCommittedHostingState(owner.root)
	if err != nil || state.Reserved != 800 {
		t.Fatal("changed debit before join", state.Reserved, err)
	}
	if err := original.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	state, err = readCommittedHostingState(owner.root)
	if err != nil || state.Reserved != 0 {
		t.Fatal("held after join", state.Reserved, err)
	}
}

func TestUnusedRefillReturnsOnlyItsOwnDebit(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	other := openHostingFixture(t, root, reading, now)
	first, err := owner.Reserve(t.Context(), confirmationRequest(*now, 100))
	if err != nil {
		t.Fatal(err)
	}
	work := JointTraffic{Tx: 100, Rx: 100, Total: 100}
	active, err := owner.ReserveRefill(t.Context(), first, work)
	if err != nil {
		t.Fatal(err)
	}
	joined, err := active(true)
	if err != nil || joined == nil {
		t.Fatal(err)
	}
	if _, err := active(false); !errors.Is(err, ErrInvalid) {
		t.Fatal("reversed exposure", err)
	}
	pending, err := owner.ReserveRefill(t.Context(), first, work)
	if err != nil {
		t.Fatal(err)
	}
	reading.Interfaces[0].Tx += 7
	competitor := confirmationRequest(*now, 573)
	if _, err := other.Reserve(t.Context(), competitor); !errors.Is(err, ErrCapacity) {
		t.Fatal("pending work lent", err)
	}
	results := make(chan error, 8)
	for range 8 {
		go func() {
			release, err := pending(false)
			if release != nil {
				t.Error("unused work transferred")
			}
			results <- err
		}()
	}
	for range 8 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pending(true); !errors.Is(err, ErrInvalid) {
		t.Fatal("resurrected", err)
	}
	next, err := other.Reserve(t.Context(), competitor)
	if err != nil {
		t.Fatal(err)
	}
	view, err := owner.Observe(t.Context())
	if err != nil || view.UsedBytes != 107 || view.ReservedBytes != 793 || view.RemainingBytes != 100 || first.borrowers != 1 {
		t.Fatal(view, err)
	}
	if err := errors.Join(next.ReleaseJoined(), joined(), first.ReleaseJoined()); err != nil {
		t.Fatal(err)
	}
	view, err = other.Observe(t.Context())
	if err != nil || view.UsedBytes != 107 || view.ReservedBytes != 0 {
		t.Fatal(view, err)
	}
}

func TestUnusedRefillNeverRetriesUncertainReturn(t *testing.T) {
	for _, after := range []bool{false, true} {
		root, reading, now := hostingFixture(t)
		owner := openHostingFixture(t, root, reading, now)
		first, err := owner.Reserve(t.Context(), confirmationRequest(*now, 100))
		if err != nil {
			t.Fatal(err)
		}
		resolve, err := owner.ReserveRefill(t.Context(), first, JointTraffic{Tx: 100, Total: 100})
		if err != nil {
			t.Fatal(err)
		}
		fault := errors.New("return sync failed")
		owner.syncFile = failPeriodSync(after, fault)
		_, err = resolve(false)
		if !errors.Is(err, ErrUncertain) || !errors.Is(err, fault) {
			t.Fatal(err)
		}
		owner.syncFile = (*os.File).Sync
		if _, again := resolve(false); again != err {
			t.Fatal("release retried", again)
		}
		if err := first.ReleaseJoined(); !errors.Is(err, ErrUncertain) {
			t.Fatal("uncertain dependency released", err)
		}
		if err := owner.Close(); err != nil {
			t.Fatal(err)
		}
		if after {
			view, err := openHostingFixture(t, root, reading, now).Observe(t.Context())
			if err != nil || view.ReservedBytes != 110 {
				t.Fatal(view, err)
			}
		} else if reopened, err := Open(root); reopened != nil || !errors.Is(err, ErrUncertain) {
			t.Fatal("pending journal reopened", err)
		}
	}
}
