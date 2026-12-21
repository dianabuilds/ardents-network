//go:build join_limits && (linux || darwin)

package admission

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func paidFillBytes(buf []byte, fill byte) bool {
	for _, b := range buf {
		if b != fill {
			return false
		}
	}
	return true
}

func (p *paidPair) transferOne(t *testing.T, dir, size int) {
	t.Helper()
	if err := p.transferOneErr(dir, size); err != nil {
		t.Fatal(err)
	}
}

func (p *paidPair) transferOneErr(dir, size int) error {
	writer, reader := p.sides[dir], p.sides[1-dir]
	fill := byte(0x31 + dir)
	results := make(chan error, 2)
	go func() {
		block := bytes.Repeat([]byte{fill}, 64<<10)
		for remaining := size; remaining > 0; {
			n := min(remaining, len(block))
			written, err := writer.stream.Write(block[:n])
			if err != nil || written != n {
				results <- errors.Join(errors.New("paid transfer write"), err)
				return
			}
			remaining -= n
		}
		results <- nil
	}()
	go func() {
		buf := make([]byte, 64<<10)
		for remaining := size; remaining > 0; {
			n := min(remaining, len(buf))
			if _, err := io.ReadFull(reader.stream, buf[:n]); err != nil {
				results <- errors.Join(errors.New("paid transfer read"), err)
				return
			}
			if !paidFillBytes(buf[:n], fill) {
				results <- errors.New("paid transfer bytes differ")
				return
			}
			remaining -= n
		}
		results <- nil
	}()
	var first error
	timeout := time.NewTimer(20 * time.Second)
	defer timeout.Stop()
	for range 2 {
		select {
		case err := <-results:
			if err != nil && first == nil {
				first = err
			}
		case <-p.ctx.Done():
			return errors.Join(first, p.ctx.Err())
		case <-timeout.C:
			return errors.Join(first, errors.New("paid transfer did not finish"))
		}
	}
	return first
}

func (p *paidPair) waitEnd(t *testing.T) {
	t.Helper()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for _, side := range p.sides {
		for _, done := range []chan struct{}{side.openDone, side.serveDone} {
			if done == nil {
				continue
			}
			select {
			case <-done:
			case <-timeout.C:
				t.Fatal("paid JOIN did not join")
			}
		}
	}
}

func (p *paidPair) waitRefillsSettled(t *testing.T) {
	t.Helper()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for {
		settled := true
		for _, side := range p.sides {
			grants := side.grantsCopy()
			tokens := side.tokenCount()
			if tokens != len(grants) || tokens < 2 || side.acceptCount() != tokens-1 {
				settled = false
			}
			if current := side.refill.Current(); current.Allowance().Bytes() == 0 {
				settled = false
			}
		}
		if settled {
			return
		}
		select {
		case <-p.progress:
		case <-p.ctx.Done():
			t.Fatal("paid refills did not settle", p.ctx.Err())
		case <-timeout.C:
			for _, side := range p.sides {
				t.Logf("paid refill wait side %d: tokens=%d grants=%d accepts=%d current=%d err=%v",
					side.index, side.tokenCount(), len(side.grantsCopy()), side.acceptCount(),
					side.refill.Current().Allowance().Bytes(), side.refillErr)
			}
			t.Fatal("paid refills did not settle")
		}
	}
}

func (p *paidPair) assertLiveBounds(t *testing.T) {
	t.Helper()
	for _, side := range p.sides {
		snapshot := side.stream.FeedbackSnapshot()
		if snapshot.Sealed || snapshot.Gross == 0 || snapshot.Gross > 64<<20 ||
			snapshot.Busy > 8<<10 || snapshot.Protected < 16<<10 ||
			snapshot.Offers[0] > 12 || snapshot.Offers[1] > 12 ||
			snapshot.Grants[0] > 12 || snapshot.Grants[1] > 12 ||
			snapshot.Demands[0] > 12 || snapshot.Demands[1] > 12 {
			t.Fatalf("paid holder feedback bounds side %d: %+v", side.index, snapshot)
		}
		grants := side.grantsCopy()
		tokens := side.tokenCount()
		if tokens < len(grants) || tokens > len(grants)+1 {
			t.Fatalf("paid presentation count side %d: tokens=%d grants=%d", side.index, tokens, len(grants))
		}
		for _, grant := range grants {
			allowance := grant.Allowance()
			if allowance.Deadline() != side.hello.Deadline || allowance.Bytes() == 0 || allowance.Bytes() > 64<<20 {
				t.Fatalf("paid grant side %d: bytes=%d deadline=%v", side.index, allowance.Bytes(), allowance.Deadline())
			}
		}
	}
}

func (p *paidPair) assertStableAccounting(t *testing.T) {
	t.Helper()
	var refills uint64
	var seen = make(map[string]bool)
	for _, side := range p.sides {
		grants := side.grantsCopy()
		tokens := side.tokenCount()
		if tokens != len(grants) {
			t.Fatalf("paid unsettled presentations side %d: tokens=%d grants=%d", side.index, tokens, len(grants))
		}
		for i := 0; i < tokens; i++ {
			token := side.tokenCopy(i)
			if len(token) != joinClosedTokenBytes {
				t.Fatalf("paid token length side %d index %d: %d", side.index, i, len(token))
			}
			key := string(token)
			if seen[key] {
				t.Fatalf("paid duplicate token side %d index %d", side.index, i)
			}
			seen[key] = true
			clear(token)
		}
		if len(grants) < 2 {
			t.Fatalf("paid expected sequential refills side %d: grants=%d", side.index, len(grants))
		}
		admit := side.admitFrames()
		if len(admit) != len(grants)-1 {
			t.Fatalf("paid ADMIT count side %d: frames=%d refills=%d", side.index, len(admit), len(grants)-1)
		}
		acceptCount := side.acceptCount()
		if acceptCount != len(grants)-1 {
			t.Fatalf("paid ACCEPT count side %d: frames=%d refills=%d", side.index, acceptCount, len(grants)-1)
		}
		for index, frame := range admit {
			token := side.tokenCopy(index + 1)
			if len(token) != joinClosedTokenBytes || len(frame) != ardp.HeaderSize+1+joinClosedTokenBytes ||
				!bytes.Equal(frame[ardp.HeaderSize+1:], token) {
				t.Fatalf("paid ADMIT token side %d index %d", side.index, index)
			}
			clear(token)
		}
		refills += uint64(len(grants) - 1)
	}
	want := 2*paidInitialReserved + refills*paidRefillReserved
	if got := paidReserved(t, p.fixture.Budget); got != want {
		t.Fatalf("paid Hosting coverage before join: got=%d want=%d refills=%d", got, want, refills)
	}
}

func TestJoinPaidRefillCycle(t *testing.T) {
	const perDirection = 25 << 20
	p := openPaidPair(t, 8)
	if got := paidReserved(t, p.fixture.Budget); got != 2*paidInitialReserved {
		t.Fatalf("paid initial Hosting coverage: got=%d want=%d", got, 2*paidInitialReserved)
	}
	p.assertLiveBounds(t)
	var peaks [2]paidNestedPeak
	for i, side := range p.sides {
		i, side := i, side
		sample := func() { peaks[i].observe(side.stream.FeedbackSnapshot()) }
		side.holderWire.setSample(sample)
		side.relayWire.setSample(sample)
	}
	sent := [2]int{}
	first := 0
	const chunk = 1 << 20
	for sent[0] < perDirection || sent[1] < perDirection {
		dir := first
		if sent[dir] >= perDirection {
			dir = 1 - dir
		}
		n := min(perDirection-sent[dir], chunk)
		p.transferOne(t, dir, n)
		sent[dir] += n
		p.assertLiveBounds(t)
		first = 1 - first
	}
	p.waitRefillsSettled(t)
	p.assertStableAccounting(t)
	p.finish(t)
	for i, side := range p.sides {
		peaks[i].check(t, i)
		offers := side.holderWire.kindCount(ardp.KindJoinOffer) + side.relayWire.kindCount(ardp.KindJoinOffer)
		grants := side.holderWire.kindCount(ardp.KindJoinGrant) + side.relayWire.kindCount(ardp.KindJoinGrant)
		if offers <= 12 || grants <= 12 {
			t.Fatalf("paid expected more than twelve controls side %d: offers=%d grants=%d", i, offers, grants)
		}
	}
	if got := paidReserved(t, p.fixture.Budget); got != 2*paidInitialReserved+4*paidRefillReserved {
		t.Fatalf("paid Hosting coverage after join before release: got=%d", got)
	}
	if err := p.releaseGrants(); err != nil {
		t.Fatal("paid grant release", err)
	}
	if err := p.releaseCapacity(); err != nil {
		t.Fatal("paid capacity release", err)
	}
	if got := paidReserved(t, p.fixture.Budget); got != 0 {
		t.Fatalf("paid Hosting coverage after release: got=%d", got)
	}
	for _, side := range p.sides {
		if side.refillErr != nil {
			t.Fatalf("paid refill error side %d: %v", side.index, side.refillErr)
		}
		assertPaidBudgetFree(t, side.queue, paidQueueBudget)
	}
	assertPaidBudgetFree(t, p.shared, paidSharedBudget)
}
