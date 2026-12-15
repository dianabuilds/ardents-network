package hosting

import (
	"errors"
	"testing"
	"time"
)

func TestLinePlanProtectsGroupCompletionInsideFixedLimit(t *testing.T) {
	const egress = 419495936
	const tail = 128 << 10 // fixture provision per participant
	start := time.Unix(1770000000, 0).UTC()
	p := LinePlan{
		Root: t.TempDir(),
		Policy: Policy{
			Provider: "fixture", Start: start, End: start.Add(time.Hour),
			Unit: "B", Quantity: 2*egress + 12, InitialUsedBytes: 9, LowWatermarkBytes: 2,
			Directions: "tx+rx", Interfaces: []string{"edge0", "edge1"},
		},
	}
	for _, users := range []uint64{1, 16, 64} {
		p.Terminal = users * tail
		p.Work = make([]uint64, users)
		for i := range p.Work {
			p.Work[i] = egress/users - tail
		}
		work, err := p.bounds()
		if err != nil || work != egress-p.Terminal {
			t.Fatalf("%d users: work %d, error %v", users, work, err)
		}
		// Only one billed byte remains above the floor. Either extension
		// would need two, even if other users have not started sending.
		p.Terminal++
		if _, err := p.bounds(); !errors.Is(err, ErrCapacity) {
			t.Fatalf("%d users: extended completion: %v", users, err)
		}
		p.Terminal--
		p.Work[users-1]++
		if _, err := p.bounds(); !errors.Is(err, ErrCapacity) {
			t.Fatalf("%d users: extended work: %v", users, err)
		}
	}
}
