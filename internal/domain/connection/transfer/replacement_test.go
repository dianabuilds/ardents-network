package transfer

import (
	"errors"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestReplacementAfterOnlyOnePeerInstalledAnAttachment(t *testing.T) {
	for _, firstCommit := range []string{"Publisher", "Reader"} {
		t.Run(firstCommit, func(t *testing.T) {
			publisher, err := New(1, 64, 64)
			if err != nil {
				t.Fatal(err)
			}
			reader, err := New(1, 64, 64)
			if err != nil {
				t.Fatal(err)
			}
			const data = "first-and-tail"
			const prefix = 5
			if err := publisher.Write([]byte(data)); err != nil {
				t.Fatal(err)
			}
			record, write, err := publisher.BeginRecordWrite(prefix)
			if err != nil || write == nil || record.Data == nil {
				t.Fatal("original write did not retain a prefix", err)
			}
			if err := reader.AcceptRecord(record); err != nil {
				t.Fatal(err)
			}
			if err := publisher.FinishRecordWrite(write, nil); err != nil {
				t.Fatal(err)
			}
			var output [len(data)]byte
			if n, err := reader.Read(output[:prefix]); n != prefix || err != nil {
				t.Fatal("original application prefix", n, err)
			}

			readerEpisode, started := recoveryFixture(t)
			publisherEpisode, _ := recoveryFixture(t)
			install := func(episode *RecoveryEpisode, ticket *RecoveryTicket, state *State, peer ReplayOffsets, at time.Time) {
				t.Helper()
				change, err := state.PrepareReplacement(ticket.Generation(), wire.Continuity{
					SendBase: peer.SendBase, SendEnd: peer.SendEnd, ReceiveNext: peer.ReceiveNext,
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := episode.Commit(ticket, at); err != nil {
					t.Fatal(err)
				}
				change.Commit()
			}
			first := started.Add(time.Second)
			request, err := readerEpisode.Begin(reader.Generation(), first)
			if err != nil {
				t.Fatal(err)
			}
			reply, err := publisherEpisode.BeginOffered(publisher.Generation(), request.Generation(), first)
			if err != nil {
				t.Fatal(err)
			}
			interrupted := errors.New("replacement interrupted between the two commits")
			if firstCommit == "Publisher" {
				install(publisherEpisode, reply, publisher, reader.ReplayOffsets(), first)
				if err := readerEpisode.Reject(request, interrupted); err != interrupted {
					t.Fatal(err)
				}
			} else {
				install(readerEpisode, request, reader, publisher.ReplayOffsets(), first)
				if err := publisherEpisode.Reject(reply, interrupted); err != interrupted {
					t.Fatal(err)
				}
			}
			if reader.Generation() == publisher.Generation() {
				t.Fatal("fault did not leave independent generations")
			}

			second := started.Add(2 * time.Second)
			if _, err := publisherEpisode.BeginOffered(publisher.Generation(), 2, second); !errors.Is(err, ErrIntegrity) {
				t.Fatal("reused proposal was accepted", err)
			}
			if _, err := publisherEpisode.BeginOffered(publisher.Generation(), 5, second); !errors.Is(err, ErrIntegrity) {
				t.Fatal("proposal outside the original allowance was accepted", err)
			}
			nextRequest, err := readerEpisode.Begin(reader.Generation(), second)
			if err != nil || nextRequest.Generation() != 3 || !nextRequest.Deadline().Equal(request.Deadline()) {
				t.Fatal("Reader did not retain the original recovery bound", nextRequest, err)
			}
			nextReply, err := publisherEpisode.BeginOffered(publisher.Generation(), nextRequest.Generation(), second)
			if err != nil || nextReply.Generation() != nextRequest.Generation() || !nextReply.Deadline().Equal(reply.Deadline()) {
				t.Fatal("Publisher did not admit the exact proposal within the original bound", nextReply, err)
			}
			readerOffsets, publisherOffsets := reader.ReplayOffsets(), publisher.ReplayOffsets()
			install(readerEpisode, nextRequest, reader, publisherOffsets, second)
			install(publisherEpisode, nextReply, publisher, readerOffsets, second)
			if publisher.Generation() != 3 || reader.Generation() != publisher.Generation() {
				t.Fatal("resume did not converge", publisher.Generation(), reader.Generation())
			}
			replay, pending, err := publisher.BeginRecordWrite(wire.MaximumDataBytes)
			if err != nil || pending == nil || replay.Data == nil || replay.Data.Offset != prefix || string(replay.Data.Payload) != data[prefix:] {
				t.Fatal("resume did not replay the exact missing suffix", replay, err)
			}
			if err := publisher.FinishRecordWrite(pending, nil); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := reader.AcceptRecord(replay); err != nil {
					t.Fatal(err)
				}
			}
			if n, err := reader.Read(output[prefix:]); n != len(data)-prefix || err != nil || string(output[:]) != data {
				t.Fatal("application did not receive the original bytes", n, err, string(output[:]))
			}
			if n, err := reader.Read(output[:]); n != 0 || err != nil {
				t.Fatal("replay delivered duplicate application bytes", n, err)
			}
		})
	}
}

func TestRejectedReplacementKeepsBothDirectionsAndGeneration(t *testing.T) {
	state, err := New(1, 64, 64)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Write([]byte("request")); err != nil {
		t.Fatal(err)
	}
	record, ticket, err := state.BeginRecordWrite(wire.MaximumDataBytes)
	if err != nil || ticket == nil || record.Data == nil {
		t.Fatal("missing original replayable write", err)
	}
	if candidate, err := state.PrepareReplacement(2, wire.Continuity{}); candidate != nil || !errors.Is(err, ErrIntegrity) {
		t.Fatal("replacement prepared before the original writer joined", err)
	}
	if err := state.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
	if err := state.AcceptRecord(wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Payload: []byte("reply")}}); err != nil {
		t.Fatal(err)
	}

	before := state.Progress()
	sendStorage := &state.send.data[0]
	receiveStorage := &state.receive.data[0]
	if candidate, err := state.PrepareReplacement(2, wire.Continuity{ReceiveNext: 2, SendBase: 6, SendEnd: 6}); candidate != nil || !errors.Is(err, ErrIntegrity) {
		t.Fatal("inconsistent peer receive range allowed partial replacement", err)
	}
	candidate, err := state.PrepareReplacement(2, wire.Continuity{ReceiveNext: 2, SendEnd: 5})
	if err != nil {
		t.Fatal(err)
	}
	candidate.Discard()
	if state.Generation() != 1 || state.Progress() != before {
		t.Fatal("a rejected candidate changed the original generation or ranges")
	}

	candidate, err = state.PrepareReplacement(2, wire.Continuity{ReceiveNext: 2, SendEnd: 5})
	if err != nil {
		t.Fatal(err)
	}
	candidate.Commit()
	if &state.send.data[0] != sendStorage || &state.receive.data[0] != receiveStorage {
		t.Fatal("replacement allocated a new replay or receive window")
	}
	replay, pending, err := state.BeginRecordWrite(wire.MaximumDataBytes)
	if err != nil || pending == nil || replay.Data == nil || replay.Data.AttachmentGeneration != 2 ||
		replay.Data.Offset != 2 || string(replay.Data.Payload) != "quest" {
		t.Fatal("replacement lost the unchanged original replay suffix", err, replay)
	}
	unread := make([]byte, 5)
	if n, err := state.Read(unread); n != 5 || err != nil || string(unread) != "reply" {
		t.Fatal("replacement lost unread original bytes", n, err, string(unread))
	}
}
