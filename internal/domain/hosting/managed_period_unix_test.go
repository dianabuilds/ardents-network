//go:build darwin || linux

package hosting

import (
	"errors"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestManagedPeriodRetainsUnconfirmedGeneration(t *testing.T) {
	root := filepath.Join(t.TempDir(), "period")
	now := time.Unix(1770000000, 0).UTC()
	p := LinePlan{Root: root, Policy: Policy{Provider: "fixture", Start: now.Add(-time.Hour), End: now.Add(time.Hour), Unit: "B", Quantity: 1000, Directions: "tx+rx", Interfaces: []string{"edge0", "edge1"}, InitialUsedBytes: 10, LowWatermarkBytes: 10}, Work: []uint64{100, 200}, Terminal: 30}
	original := counters.Reading{Boot: "boot", Interfaces: []counters.Interface{{Name: "edge0", Index: 2}, {Name: "edge1", Index: 3}}}
	j, l, r, e := createLine(t.Context(), p, 8, 1, original, now)
	if e != nil {
		t.Fatal(e)
	}
	defer j.root.Close()
	if e = l.close(); e != nil {
		t.Fatal(e)
	}
	if _, e = j.readState(true); e == nil {
		t.Fatal("ordinary reader adopted managed root")
	}
	if _, _, _, e = createLine(t.Context(), p, 8, 1, original, now); e == nil {
		t.Fatal("reissued generation")
	}
	actual := counters.Reading{Boot: "boot", Interfaces: []counters.Interface{{Name: "edge0", Index: 2, Tx: 21}, {Name: "edge1", Index: 3, Rx: 20}}}
	lost := r
	if lost.interrupt(actual, now) != nil || !lost.receipt().Interrupted || lost.Used != 51 || lost.Reserved != 660 || lost.checkpoint(actual, now, 21) == nil || lost.retire(actual, now, 0, 0) == nil {
		t.Fatal("lost custody", lost.receipt())
	}
	if r.checkpoint(actual, now, 20) == nil || r.checkpoint(actual, now, 21) != nil || r.checkpoint(actual, now, 21) == nil {
		t.Fatal("checkpoint")
	}
	if snapshot := r.receipt(); snapshot.Pending != 1 || snapshot.Unused != 618 || snapshot.Used != 51 || snapshot.Reserved != 660 {
		t.Fatal(snapshot)
	}
	actual.Interfaces = append([]counters.Interface(nil), actual.Interfaces...)
	if r.retire(actual, now, 21, 0) == nil || r.Reserved != 660 {
		t.Fatal("pending traffic returned")
	}
	actual.Interfaces[1].Rx = 21
	if r.retire(actual, now, 20, 0) == nil || r.retire(actual, now, 22, 0) == nil || r.retire(actual, now, 0, 31) == nil {
		t.Fatal("invalid receipt")
	}
	stored, e := InspectLine(t.Context(), root)
	if e != nil || stored.Retired || stored.Reserved != 660 || stored.Generation != 1 {
		t.Fatal(stored, e)
	}
	if r.retire(actual, now, 21, 0) != nil || r.retire(actual, now, 21, 0) == nil || j.writeRecord(r) != nil {
		t.Fatal("retirement")
	}
	stored, e = InspectLine(t.Context(), root)
	if e != nil || !stored.Retired || stored.Reserved != 0 || stored.Used != 52 {
		t.Fatal(stored, e)
	}
	if os.WriteFile(filepath.Join(root, periodPendingFile), nil, 0600) != nil {
		t.Fatal("fixture")
	}
	if _, e = InspectLine(t.Context(), root); !errors.Is(e, ErrUncertain) {
		t.Fatal(e)
	}
	ordinary, _, _ := hostingFixture(t)
	if _, e = InspectLine(t.Context(), ordinary); e == nil {
		t.Fatal("adopted ordinary budget")
	}
}
