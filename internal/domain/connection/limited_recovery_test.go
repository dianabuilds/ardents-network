//go:build connection_limits

package connection

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestLimitedReplacement(t *testing.T) {
	for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
		s := startLimited(t, new(LimitedOwner), role)
		p := bytes.Repeat([]byte("abcd"), 65536)
		limitedOK(t, s.Write(t.Context(), []byte("abcdef")))
		w := nextLimited(t, s, 1)
		limitedOK(t, s.Finish(w, nil))
		limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 1, 262145)))
		for _, bad := range []transfer.LimitedRecord{
			limitedPair(2, 2, 262146), limitedPair(1, 7, 262146), limitedPair(1, 2, 262144),
			limitedPair(1, 0, 262146), limitedPair(1, 3, 2), limitedPair(1, 3, 4194308),
			{Report: limitedPair(1, 3, 262146).Report, Data: limitedBytes(1, 0, p[:1]).Data},
		} {
			limitedRefusal(t, receiveLimited(t, s, 1, bad))
		}
		limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 0, 262144)))
		fillLimited(t, s, p)
		readLimited(t, s, p[:1])
		w = nextLimited(t, s, 1)
		expectPair(t, w, 1, 262144, 4194305)
		r, err := s.BeginRecord(1)
		limitedOK(t, err)
		limitedOK(t, s.Detach(1))
		offered := uint64(0)
		peer := wire.Continuity{AttachmentGeneration: 2, Role: wire.RolePublisher, SendBase: 1, SendEnd: 5000000, ReceiveNext: 3}
		var reader *transfer.LimitReport
		if role == wire.RolePublisher {
			offered = 2
			peer.Role = wire.RoleInitiator
			reader = limitedPair(2, 3, 262146).Report
		}
		_, _, err = s.BeginReplacement(offered)
		limitedRefusal(t, err)
		if !errors.Is(s.Finish(w, io.ErrUnexpectedEOF), io.ErrUnexpectedEOF) {
			t.Fatal("ambiguous write")
		}
		_, _, err = s.BeginReplacement(offered)
		limitedRefusal(t, err)
		limitedRefusal(t, s.EndRecord(r, limitedBytes(1, 262144, []byte{0}), nil))
		ticket, offsets, err := s.BeginReplacement(offered)
		limitedOK(t, err)
		if offsets != (transfer.ReplayOffsets{SendBase: 1, SendEnd: 6, ReceiveNext: 262144}) {
			t.Fatal(offsets)
		}
		limitedOK(t, s.CheckReplacement(ticket, peer))
		wrong := peer
		wrong.SendBase = 262145
		limitedRefusal(t, s.InstallReplacement(ticket, wrong, reader))
		wrong = peer
		wrong.Role = role
		limitedRefusal(t, s.CheckReplacement(ticket, wrong))
		if reader != nil {
			limitedRefusal(t, s.InstallReplacement(ticket, peer, limitedPair(2, 3, 262144).Report))
			limitedRefusal(t, s.InstallReplacement(ticket, peer, limitedPair(2, 2, 262146).Report))
		}
		if offsets != s.flow.Offsets() {
			t.Fatal("failed proposal advanced replay")
		}
		limitedOK(t, s.InstallReplacement(ticket, peer, reader))
		limitedRefusal(t, s.InstallReplacement(ticket, peer, reader))
		_, err = s.BeginRecord(1)
		limitedRefusal(t, err)
		limitedRefusal(t, s.Detach(1))
		limitedRefusal(t, receiveLimited(t, s, 2, limitedPair(1, 3, 262146)))
		if role == wire.RoleInitiator {
			limitedRefusal(t, receiveLimited(t, s, 2, limitedPair(2, 3, 262146)))
		}
		w = nextLimited(t, s, 2)
		expectPair(t, w, 2, 262144, 4194305)
		if role == wire.RoleInitiator {
			limitedRefusal(t, receiveLimited(t, s, 2, limitedBytes(2, 262144, []byte{5})))
			limitedRefusal(t, receiveLimited(t, s, 2, limitedPair(2, 3, 262144)))
			limitedOK(t, receiveLimited(t, s, 2, limitedPair(2, 3, 262146)))
		}
		limitedOK(t, s.Finish(w, nil))
		checkLimitedMemory(t, 1, 0, 1)
		w = nextLimited(t, s, 2)
		if d := w.Record.Data; d == nil || d.AttachmentGeneration != 2 || d.Offset != 3 || string(d.Payload) != "def" {
			t.Fatal("replacement suffix")
		}
		limitedOK(t, s.Finish(w, nil))
		limitedRefusal(t, receiveLimited(t, s, 2, limitedBytes(2, 0, []byte{'?'})))
		limitedOK(t, receiveLimited(t, s, 2, limitedBytes(2, 0, []byte{'a'})))
		limitedOK(t, receiveLimited(t, s, 2, limitedBytes(2, 262144, []byte{5})))
		readLimited(t, s, p[1:])
		readLimited(t, s, []byte{5})
		if !s.Retire() || s.Retire() {
			t.Fatal("replacement charge returned twice")
		}
		checkLimitedMemory(t, 0, 0, 0)
	}
}

func TestLimitedShortRecordAndDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
		r, err := s.BeginRecord(1)
		limitedOK(t, err)
		if s.EndRecord(r, limitedBytes(1, 0, []byte{1}), io.ErrUnexpectedEOF) != io.ErrUnexpectedEOF {
			t.Fatal("short read")
		}
		ticket, off, err := s.BeginReplacement(0)
		limitedOK(t, err)
		if off.ReceiveNext != 0 {
			t.Fatal("partial read retained")
		}
		time.Sleep(15 * time.Second)
		limitedRefusal(t, s.InstallReplacement(ticket, wire.Continuity{AttachmentGeneration: 2, Role: wire.RolePublisher}, nil))
		if s.Retire() {
			t.Fatal("physical proposal retained")
		}
		if s.Reject(ticket, io.EOF) != io.EOF || !s.Retire() {
			t.Fatal("joined rejection")
		}
	})
}
