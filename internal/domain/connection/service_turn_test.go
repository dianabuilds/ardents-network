package connection

import (
	"bytes"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestServiceTurnCommonEndAndReceiptLoss(t *testing.T) {
	for _, limits := range [][3]int64{{900, 750, 750}, {750, 900, 750}, {900, 601, 601}, {900, 600, 600}} {
		pub := wire.Continuation{Sender: wire.RolePublisher, Generation: 1, Revision: 9, Until: 600, Recovery: 595, Logical: [32]byte{1}, Attachment: [32]byte{2}, Publication: [32]byte{3}}
		reader := pub
		reader.Sender = wire.RoleInitiator
		var a, b serviceTurn
		if err := a.propose(pub, 10, limits[0], 300); err != nil {
			t.Fatal(err)
		}
		send := func(turn *serviceTurn) wire.Record {
			t.Helper()
			r := turn.output
			turn.output = wire.Record{}
			var buf bytes.Buffer
			if err := wire.WriteContinuousRecord(&buf, r); err != nil {
				t.Fatal(err)
			}
			got, err := wire.ReadContinuousStream(&buf)
			if err != nil {
				t.Fatal(err)
			}
			turn.written(r)
			return wire.Record{Offer: got.Offer, Receipt: got.Receipt}
		}
		offer := send(&a)
		if err := b.consume(reader, offer, limits[1], 301); err != nil {
			t.Fatal(err)
		}
		if limits[1] == 600 {
			if b.output.Receipt != nil || b.last.Sequence != 0 {
				t.Fatal("no coverage")
			}
			continue
		}
		// Drop the Reader receipt. An exact duplicate must return the same decision.
		lost := send(&b)
		if a.last.Sequence != 0 || b.last.Sequence != 0 {
			t.Fatal("receipt lost before Publisher")
		}
		if err := b.consume(reader, offer, limits[1], 302); err != nil {
			t.Fatal(err)
		}
		retry := send(&b)
		if *retry.Receipt != *lost.Receipt || retry.Receipt.Until != limits[2] {
			t.Fatal("retry changed effect")
		}
		if err := a.consume(pub, retry, limits[0], 303); err != nil {
			t.Fatal(err)
		}
		if a.last.Sequence != 0 {
			t.Fatal("confirmed before final write")
		}
		final := send(&a)
		if b.last.Sequence != 0 {
			t.Fatal("lost final receipt reached Reader")
		}
		if err := a.consume(pub, retry, limits[0], 304); err != nil {
			t.Fatal(err)
		}
		again := send(&a)
		if *again.Receipt != *final.Receipt {
			t.Fatal("lost final receipt replay differed")
		}
		if err := b.consume(reader, again, limits[1], 305); err != nil || a.last != b.last || b.last.Until != limits[2] || b.last.Recovery != 595 {
			t.Fatal("different bounds", err)
		}
		if err := b.consume(reader, final, limits[1], 306); err != nil {
			t.Fatal("exact duplicate", err)
		}
		if err := a.propose(pub, 11, limits[2]+1, limits[2]); err == nil {
			t.Fatal("expired predecessor")
		}
		if err := a.propose(pub, 11, limits[2]+1, 307); err != nil {
			t.Fatal(err)
		}
		prior, err := b.last.ReceiptCommitment()
		if err != nil || a.offer.Previous != prior || a.offer.Sequence != 2 {
			t.Fatal("wrong predecessor")
		}
	}
}

func TestServiceTurnRejectsMismatchBeforeDecision(t *testing.T) {
	pub := wire.Continuation{Sender: wire.RolePublisher, Generation: 1, Revision: 9, Until: 600, Recovery: 595, Logical: [32]byte{1}, Attachment: [32]byte{2}, Publication: [32]byte{3}}
	reader := pub
	reader.Sender = wire.RoleInitiator
	var a, b serviceTurn
	if err := a.propose(pub, 10, 900, 300); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*wire.Continuation){
		func(v *wire.Continuation) { v.Sequence++ }, func(v *wire.Continuation) { v.Generation++ }, func(v *wire.Continuation) { v.Previous[0]++ }, func(v *wire.Continuation) { v.Logical[0]++ }, func(v *wire.Continuation) { v.Sender = wire.RoleInitiator }, func(v *wire.Continuation) { v.Recovery++ }, func(v *wire.Continuation) { v.Publication[0]++ }, func(v *wire.Continuation) { v.Attachment[0]++ }, func(v *wire.Continuation) { v.Revision-- },
	} {
		v := a.offer
		change(&v)
		if b.consume(reader, wire.Record{Offer: &v}, 750, 301) == nil || b != (serviceTurn{}) {
			t.Fatal("accepted invalid offer")
		}
	}
	if b.consume(reader, wire.Record{Receipt: &a.offer}, 900, 301) == nil {
		t.Fatal("unsolicited receipt")
	}
	if err := b.consume(reader, a.output, 750, 301); err != nil {
		t.Fatal(err)
	}
	altered := a.offer
	altered.Until--
	if b.consume(reader, wire.Record{Offer: &altered}, 750, 302) == nil {
		t.Fatal("changed duplicate")
	}
	if b.consume(reader, a.output, 750, 600) == nil {
		t.Fatal("late replay")
	}
}

func TestServiceTurnDeclinedBeforeWrite(t *testing.T) {
	pub := wire.Continuation{Sender: wire.RolePublisher, Generation: 1, Revision: 9, Until: 600, Recovery: 595, Logical: [32]byte{1}, Attachment: [32]byte{2}, Publication: [32]byte{3}}
	reader := pub
	reader.Sender = wire.RoleInitiator
	var a, b serviceTurn
	if err := a.propose(pub, 10, 900, 300); err != nil {
		t.Fatal(err)
	}
	offer := a.output
	a.output = wire.Record{}
	if err := b.consume(reader, offer, 750, 301); err != nil {
		t.Fatal(err)
	}
	ack := b.output
	if err := a.consume(pub, ack, 900, 302); err != nil {
		t.Fatal(err)
	}
	final := a.output
	for _, test := range []struct {
		base      wire.Continuation
		turn      serviceTurn
		duplicate wire.Record
	}{{reader, b, offer}, {pub, a, ack}} {
		turn := test.turn
		pending := *turn.output.Receipt
		turn.output = wire.Record{}
		before := turn
		wrong := pending
		wrong.Generation++
		if turn.decline(wrong) == nil || turn != before {
			t.Fatal("accepted another generation")
		}
		// A duplicate arriving during funding must not survive the decision.
		if err := turn.consume(test.base, test.duplicate, 900, 303); err != nil || turn.output.Receipt == nil {
			t.Fatal("missing concurrent copy", err)
		}
		if err := turn.decline(pending); err != nil {
			t.Fatal(err)
		}
		if !turn.refused || turn.output != (wire.Record{}) || turn.last.Sequence != 0 || turn.covered != 0 || !turn.retryAt.IsZero() {
			t.Fatal("unwritten receipt had an effect")
		}
		decided := turn
		for _, now := range []int64{304, 599} {
			if err := turn.consume(test.base, test.duplicate, 900, now); err != nil || turn != decided {
				t.Fatal("retry restarted payment", err)
			}
		}
		if turn.decline(pending) == nil || turn.consume(test.base, test.duplicate, 900, 600) == nil || turn != decided {
			t.Fatal("reapplied or extended refusal")
		}
		if test.base == reader && turn.consume(reader, final, 900, 305) == nil {
			t.Fatal("accepted confirmation without local payment")
		}
		if test.base == pub && turn.propose(pub, 11, 950, 305) == nil {
			t.Fatal("restarted declined turn")
		}
	}
}
