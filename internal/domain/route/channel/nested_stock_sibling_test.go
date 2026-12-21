//go:build join_limits

package channel

import (
	"bytes"
	"io"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// TestJoinLimitNestedStockSibling carries an ordinary Stock terminal beside
// the exclusive JOIN reservation on the one issuing Source. Its enclosing
// Entry records must use ordinary accounting in both directions while the
// JOIN stream keeps its own accounts and the Interior reader classifies every
// enclosing record in wire order.
func TestJoinLimitNestedStockSibling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := targetFixture(t)
		r, err := p.target(t.Context(), 2, true)
		requireCover(t, err)
		t.Cleanup(r.ReleaseJoined)
		joinLane, err := r.OpenTarget()
		requireCover(t, err)
		joinPeer := <-p.accepted
		secured, peerJoin := framingTLS(t, joinLane, joinPeer, p.interior.end)
		requireCover(t, joinLane.BeginRole())
		requireCover(t, r.BindNested(secured))
		if m := r.entry.joins.dispatch; m == nil || !m.single || r.entry.joins.second != nil {
			t.Fatal("single issuing dispatch absent")
		}

		sib, err := p.interior.Open(t.Context(), t.Context(), ardp.EncodeOpen(ardp.Open{
			RecipientNodeID: [32]byte{7}, RecipientDutyGeneration: 1,
			Purpose: uint8(ardp.PurposeIssuer), Deadline: p.interior.end}, false))
		requireCover(t, err)
		t.Cleanup(func() { sib.FinishDiscardInput() })
		sibPeer := <-p.accepted

		up := bytes.Repeat([]byte{0x51}, 40000)
		down := bytes.Repeat([]byte{0x72}, 17000)
		localJoin := bytes.Repeat([]byte{0x33}, 40000)
		peerJoinBody := bytes.Repeat([]byte{0x44}, 17000)

		// Both directions interleave JOIN ciphertext records with the Stock
		// sibling's enclosing records through the same outer TLS and Entry
		// child.
		written := make(chan error, 1)
		go func() { written <- r.WriteNested(up) }()
		gotSibling := []byte("sibling-up")
		if _, err := sibPeer.Write(gotSibling); err != nil {
			t.Fatal("sibling upload", err)
		}
		siblingUp := make(chan error, 1)
		go func() { _, err := sibPeer.Write(down); siblingUp <- err }()
		if _, err := io.ReadFull(peerJoin, make([]byte, ardp.HeaderSize+len(up))); err != nil {
			t.Fatal("JOIN upload", err)
		}
		requireCover(t, <-written)
		gotUp := make([]byte, len(gotSibling))
		if _, err := io.ReadFull(sib, gotUp); err != nil || !bytes.Equal(gotUp, gotSibling) {
			t.Fatal("sibling upload read", err)
		}
		readSibling := make([]byte, len(down))
		if _, err := io.ReadFull(sib, readSibling); err != nil || !bytes.Equal(readSibling, down) {
			t.Fatal("sibling download", err)
		}
		requireCover(t, <-siblingUp)

		peerFrame, err := ardp.EncodeJoinFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: peerJoinBody})
		requireCover(t, err)
		// The peer side of a JOIN uses the same bounded role TLS writer.
		peerWire, err := transport.RetainBoundedTLS(peerJoin, joinPiece)
		requireCover(t, err)
		peerWrite := make(chan error, 1)
		go func() {
			_, err := peerWire.Write(peerFrame)
			peerWrite <- err
		}()
		siblingDown := make(chan error, 1)
		go func() { _, err := sib.Write(localJoin[:1]); siblingDown <- err }()
		localRead := make([]byte, ardp.MaximumJoinBytes)
		got, err := r.ReadNested(localRead)
		if err != nil || got != len(peerJoinBody) || !bytes.Equal(localRead[:got], peerJoinBody) {
			t.Fatal("JOIN download", got, err)
		}
		requireCover(t, <-peerWrite)
		requireCover(t, <-siblingDown)
		var get [1]byte
		if _, err := io.ReadFull(sibPeer, get[:]); err != nil || get[0] != localJoin[0] {
			t.Fatal("sibling download one", err)
		}

		synctest.Wait()
		m := r.entry.joins.dispatch
		if m == nil || m.data != 0 || m.enclosed != 0 || m.failed || m.retiredID != 0 {
			t.Fatalf("unclassified enclosing records remain: %+v", m)
		}
	})
}
