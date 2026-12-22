//go:build connection_limits

package connection

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func checkLimitedMemory(t *testing.T, bases, send, receive int) {
	t.Helper()
	a, b := &limitedProcess.send, &limitedProcess.receive
	a.mu.Lock()
	defer a.mu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	if a.base != int64(bases)*786432 || a.expanded != send*4194304 || b.expanded != receive*4194304 {
		t.Fatalf("bytes base/send/receive %d/%d/%d", a.base, a.expanded, b.expanded)
	}
}

func TestLimitedBaseAndJoinedRelease(t *testing.T) {
	o := new(LimitedOwner)
	var claims []*limitedClaim
	for range 319 {
		c, err := o.Reserve()
		limitedOK(t, err)
		claims = append(claims, c)
	}
	s := startLimited(t, o, wire.RolePublisher)
	checkLimitedMemory(t, 320, 0, 0)
	if _, err := new(LimitedOwner).Reserve(); err != transfer.ErrBackpressure {
		t.Fatal("321st base")
	}
	for _, c := range claims {
		if !c.Cancel() || c.Cancel() {
			t.Fatal("return claim")
		}
	}
	limitedOK(t, s.Write(t.Context(), []byte{7}))
	w := nextLimited(t, s, 1)
	r, err := s.BeginRecord(1)
	limitedOK(t, err)
	if s.Retire() {
		t.Fatal("live reader/writer")
	}
	checkLimitedMemory(t, 1, 0, 0)
	limitedRefusal(t, s.EndRecord(r, limitedBytes(1, 0, []byte{1}), nil))
	if s.Retire() {
		t.Fatal("live writer")
	}
	limitedOK(t, s.Finish(w, nil))
	if !s.Retire() || s.Retire() {
		t.Fatal("retirement")
	}
	checkLimitedMemory(t, 0, 0, 0)
}

func fullLimitedSend(t *testing.T, s *limitedStream) {
	t.Helper()
	for left := 262144; left > 0; left -= 49152 {
		limitedOK(t, s.Write(t.Context(), make([]byte, min(left, 49152))))
		w := nextLimited(t, s, 1)
		if w.Record.Data == nil {
			t.Fatal("missing DATA")
		}
		limitedOK(t, s.Finish(w, nil))
	}
}

func TestLimitedPartitionsAndLateGrant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := new(LimitedOwner)
		var holders []*limitedStream
		p := bytes.Repeat([]byte("xyz!"), 65536)
		for range 4 {
			s := startLimited(t, owner, wire.RoleInitiator)
			fullLimitedSend(t, s)
			limitedOK(t, s.Write(t.Context(), []byte{8}))
			fillLimited(t, s, p)
			readLimited(t, s, p[:1])
			holders = append(holders, s)
		}
		checkLimitedMemory(t, 4, 4, 4)
		a := new(LimitedOwner)
		x := startLimited(t, a, wire.RolePublisher)
		y := startLimited(t, a, wire.RolePublisher)
		z := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
		fullLimitedSend(t, x)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- x.Write(ctx, []byte{8}) }()
		synctest.Wait()
		if len(done) != 0 {
			t.Fatal("exceeded four sender grants")
		}
		cancel()
		if !errors.Is(<-done, context.Canceled) {
			t.Fatal("writer cancellation")
		}
		go func() { done <- x.Write(t.Context(), []byte{8}) }()
		synctest.Wait()
		limitedOK(t, receiveLimited(t, x, 1, limitedPair(1, 1, 262144)))
		limitedOK(t, <-done)
		for _, s := range []*limitedStream{x, y, z} {
			fillLimited(t, s, p)
			readLimited(t, s, p[:1])
			w := nextLimited(t, s, 1)
			expectPair(t, w, 1, 262144, 262145)
			limitedOK(t, s.Finish(w, nil))
		}
		checkLimitedMemory(t, 7, 4, 4)
		limitedOK(t, receiveLimited(t, x, 1, limitedBytes(1, 262144, []byte{77})))
		w := nextLimited(t, x, 1)
		expectPair(t, w, 1, 262145, 262145)
		limitedOK(t, x.Finish(w, nil))
		waiter := make(chan *transfer.LimitedWrite, 1)
		go func() { v, _ := x.Admit(t.Context(), 1); waiter <- v }()
		synctest.Wait()
		if len(waiter) != 0 {
			t.Fatal("fifth receiver grant")
		}
		if !holders[0].Retire() || holders[0].Retire() {
			t.Fatal("double return")
		}
		w = <-waiter
		expectPair(t, w, 1, 262145, 4194305)
		limitedOK(t, x.Finish(w, nil))
		checkLimitedMemory(t, 6, 3, 4)
		if !holders[1].Retire() {
			t.Fatal("return second")
		}
		// The other owner rotates ahead of y and cancels after assignment.
		if !z.receive.request.granted || y.receive.request.granted || !z.Retire() {
			t.Fatal("rotation")
		}
		w = nextLimited(t, y, 1)
		expectPair(t, w, 1, 262144, 4194305)
		limitedOK(t, y.Finish(w, nil))
		limitedOK(t, receiveLimited(t, x, 1, limitedBytes(1, 262143, []byte{'!', 77})))
		limitedRefusal(t, receiveLimited(t, x, 1, limitedBytes(1, 0, []byte{'x'})))
		readLimited(t, x, p[1:])
		readLimited(t, x, []byte{77})
		for _, s := range []*limitedStream{x, y, holders[2], holders[3]} {
			if !s.Retire() {
				t.Fatal("release")
			}
		}
		checkLimitedMemory(t, 0, 0, 0)
	})
}

// The isolated Attachment takes its one claim from the per-Reader or
// per-Publication owner and returns it when the failed setup closes.
func TestAttachmentLimitedClaimFollowsOwnerAndClose(t *testing.T) {
	owner := new(LimitedOwner)
	attachment := &AuthenticatedAttachment{}
	attachment.self = attachment
	if err := attachment.reserveEditionMemory(owner); err != nil {
		t.Fatal(err)
	}
	if attachment.edition.claim == nil {
		t.Fatal("missing limited claim")
	}
	checkLimitedMemory(t, 1, 0, 0)
	if err := attachment.Close(); !errors.Is(err, transfer.ErrIntegrity) {
		t.Fatal(err)
	}
	if attachment.edition.claim != nil {
		t.Fatal("closed Attachment retained its claim")
	}
	checkLimitedMemory(t, 0, 0, 0)
	if err := attachment.Close(); !errors.Is(err, transfer.ErrIntegrity) {
		t.Fatal(err)
	}
	checkLimitedMemory(t, 0, 0, 0)
}

func TestLimitedDrainedBase(t *testing.T) {
	const base = 256 << 10
	for _, mode := range []string{"read", "step", "busy"} {
		t.Run(mode, func(t *testing.T) {
			owner := new(LimitedOwner)
			var holders []*limitedStream
			if mode == "busy" {
				for range 4 {
					h := startLimited(t, owner, wire.RolePublisher)
					fillLimited(t, h, make([]byte, base))
					readLimited(t, h, []byte{0})
					holders = append(holders, h)
				}
			}
			s := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
			p := bytes.Repeat([]byte{0x5a}, 32<<10)
			dst := make([]byte, len(p))
			// Empty each record immediately. Stop one byte before the
			// first full turnover, then cross it without filling the ring.
			for offset := 0; offset < base; {
				chunk := p[:min(len(p), base-1-offset)]
				if offset == base-1 {
					chunk = p[:1]
				}
				limitedOK(t, receiveLimited(t, s, 1, limitedBytes(1, uint64(offset), chunk)))
				if s.receive.request != nil {
					t.Fatal("retention alone requested expansion")
				}
				if mode == "read" {
					readLimited(t, s, chunk)
				} else {
					n, err, _ := s.readStep(t.Context(), dst)
					limitedOK(t, err)
					if !bytes.Equal(dst[:n], chunk) {
						t.Fatal("wrong prefix")
					}
				}
				offset += len(chunk)
			}
			w := nextLimited(t, s, 1)
			if mode == "busy" {
				expectPair(t, w, 1, base, 2*base)
				limitedOK(t, s.Finish(w, nil))
				checkLimitedMemory(t, 5, 0, 4)
				if s.receive.request == nil || !holders[0].Retire() {
					t.Fatal("missing pending request or release")
				}
				// No additional DATA or Application call is needed.
				w = nextLimited(t, s, 1)
			}
			expectPair(t, w, 1, base, base+(4<<20))
			limitedOK(t, s.Finish(w, nil))
			for _, h := range holders {
				h.Retire()
			}
			checkLimitedMemory(t, 1, 0, 1)
			if !s.Retire() {
				t.Fatal("retire")
			}
			checkLimitedMemory(t, 0, 0, 0)
		})
	}
}
