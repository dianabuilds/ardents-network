package stock

import (
	"fmt"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
)

func BenchmarkStockAvailability(b *testing.B) {
	for _, size := range []int{0, 64, 512} {
		for _, requests := range []int{1, 32} {
			b.Run(fmt.Sprintf("others=%d/requests=%d", size, requests), func(b *testing.B) {
				now := time.Unix(3600, 0).UTC()
				p := permission{stock: make(map[token.ClosedTokenContext][][]byte)}
				ch := token.ClosedTokenContext{ReceiverDutyGeneration: 1, Class: 2, WindowStart: now}
				for i := 0; i <= size; i++ {
					k := ch
					k.ReceiverDutyGeneration += uint64(i)
					var e [][]byte
					if i%2 == 0 {
						e = [][]byte{{1}}
					}
					p.stock[k] = e
				}
				for b.Loop() {
					for range requests {
						if _, n := p.available(ch.ReceiverNodeID, ch.ReceiverDutyGeneration, ch.Class, now); n != 1 {
							b.Fatal("wrong stock count")
						}
					}
				}
			})
		}
	}
}

func TestAvailabilityAcrossDelegatedCohorts(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 7, 0, 0, time.UTC)
	p := permission{stock: make(map[token.ClosedTokenContext][][]byte)}
	p.profile.NotBefore = start
	p.profile.IssuerNodeID[0] = 1
	p.accepted.Delegated = true
	old := token.ClosedTokenContext{IssuerNodeID: p.profile.IssuerNodeID, ReceiverNodeID: p.profile.IssuerNodeID, ReceiverDutyGeneration: 3, Class: 1, ShortCohort: true, WindowStart: start}
	next := old
	next.WindowStart = start.Add(30 * time.Minute)
	p.stock[old] = [][]byte{{1}}
	p.stock[next] = [][]byte{{2}}
	for _, change := range []func(*token.ClosedTokenContext){
		func(c *token.ClosedTokenContext) { c.ReceiverDutyGeneration++ },
		func(c *token.ClosedTokenContext) { c.Class++ },
		func(c *token.ClosedTokenContext) { c.ProfileDigest[0]++ },
		func(c *token.ClosedTokenContext) { c.ReceiverNodeID[0]++ },
		func(c *token.ClosedTokenContext) { c.ShortCohort = false },
	} {
		foreign := next
		change(&foreign)
		p.stock[foreign] = [][]byte{{3}}
	}
	for _, test := range []struct {
		elapsed time.Duration
		want    token.ClosedTokenContext
		count   int
	}{
		{30*time.Minute - time.Nanosecond, old, 1},
		{30 * time.Minute, old, 2},
		{32*time.Minute - time.Nanosecond, old, 2},
		{32 * time.Minute, next, 1},
		{62 * time.Minute, token.ClosedTokenContext{}, 0},
	} {
		got, n := p.available(old.ReceiverNodeID, old.ReceiverDutyGeneration, old.Class, start.Add(test.elapsed))
		if n != test.count || n > 0 && got != test.want {
			t.Fatalf("at %v got window %v and %d tokens", test.elapsed, got.WindowStart, n)
		}
	}
}
