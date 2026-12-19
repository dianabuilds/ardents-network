//go:build join_limits

package channel

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func TestJoinLimitForwardingBoundaries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn := newLifecycleConn(false)
		s, l, err := PrepareJoined(t.Context(), conn, time.Now().Add(time.Minute), 32<<20, nil, NewBudget(4<<20))
		requireCover(t, err)
		defer s.Close()
		staging := make([]byte, 16400)
		first := bytes.Repeat([]byte{1}, 16278)
		next := bytes.Repeat([]byte{2}, 17)
		stream := bytes.NewReader(append(first, next...))
		l.credit = 16277
		done := make(chan error, 1)
		go func() {
			done <- l.RelayJoinBody(iotest.OneByteReader(stream), len(first), ardp.PurposeDataJoin, staging)
		}()
		synctest.Wait()
		if stream.Len() != 17 || len(conn.writes) != 0 || s.writing || s.used != 0 {
			t.Fatal("split, coalesced or claimed writer early")
		}
		s.mu.Lock()
		l.credit++
		l.signalLocked()
		s.mu.Unlock()
		requireCover(t, <-done)
		check := func(expected []byte) {
			t.Helper()
			if len(conn.writes) != 1 {
				t.Fatal("wrong output count", len(conn.writes))
			}
			frame, err := ardp.ReadFrame(bytes.NewReader(<-conn.writes))
			requireCover(t, err)
			if frame.Kind != ardp.KindBytes || frame.Lane != 1 || !bytes.Equal(frame.Body, expected) {
				t.Fatal("wrong boundary")
			}
		}
		check(first)
		l.credit = 65536
		requireCover(t, l.RelayJoinBody(stream, 17, ardp.PurposeDataJoin, staging))
		check(next)
		last := bytes.Repeat([]byte{3}, 16316)
		for _, split := range []int{15, 16, len(last)} {
			src := io.MultiReader(bytes.NewReader(last[:split]), bytes.NewReader(last[split:]))
			requireCover(t, l.RelayJoinBody(src, len(last), ardp.PurposeForwarding, staging))
			check(last)
		}
		before := s.used
		if err := l.RelayJoinBody(bytes.NewReader(next), 18, ardp.PurposeDataJoin, staging); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatal("truncated", err)
		}
		for _, purpose := range []ardp.Purpose{ardp.PurposeForwarding, ardp.PurposeDataJoin} {
			capBytes := 16316
			if purpose == ardp.PurposeDataJoin {
				capBytes = 16278
			}
			src := bytes.NewReader(last)
			if err := l.RelayJoinBody(src, capBytes+1, purpose, staging); err == nil || src.Len() != len(last) {
				t.Fatal("oversize")
			}
		}
		if len(conn.writes) != 0 || s.used != before || before != 16294+33+3*16332 {
			t.Fatal("wire charge", s.used)
		}
	})
}
