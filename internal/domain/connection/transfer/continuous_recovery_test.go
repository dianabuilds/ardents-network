package transfer

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestContinuousRecoveryAfterShortPublisherWrite(t *testing.T) {
	synctest.Test(t, continuousRecoveryAfterShortPublisherWrite)
}

func continuousRecoveryAfterShortPublisherWrite(t *testing.T) {
	start := time.Now()
	cutoff := start.Add(16 * time.Second)
	newStream := func() (*State, *RecoveryEpisode) {
		t.Helper()
		state, err := NewContinuous(1, 1<<20, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		episode, err := NewRecoveryEpisode(1, start, cutoff)
		if err != nil {
			t.Fatal(err)
		}
		return state, episode
	}
	reader, readerEpisode := newStream()
	publisher, publisherEpisode := newStream()
	propose := func(generation uint64) (*RecoveryTicket, *RecoveryTicket) {
		t.Helper()
		request, err := readerEpisode.Begin(reader.Generation(), time.Now())
		if err != nil || request.Generation() != generation {
			t.Fatalf("Reader proposal %d: %v, %v", generation, request, err)
		}
		response, err := publisherEpisode.BeginOffered(publisher.Generation(), generation, time.Now())
		if err != nil {
			t.Fatalf("Publisher refused proposal %d: %v", generation, err)
		}
		return request, response
	}
	continuity := func(state *State, generation uint64, role wire.Role) wire.Continuity {
		offsets := state.ReplayOffsets()
		return wire.Continuity{Role: role, AttachmentGeneration: generation,
			SendBase: offsets.SendBase, SendEnd: offsets.SendEnd, ReceiveNext: offsets.ReceiveNext}
	}
	installationACK := func(state *State) wire.Record {
		t.Helper()
		record, ticket, err := state.BeginRecordWrite(wire.MaximumContinuousDataBytes)
		if err != nil || record.Acknowledgement == nil {
			t.Fatal("missing installation acknowledgement", record, err)
		}
		if err := state.FinishRecordWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
		return record
	}
	install := func(request, response *RecoveryTicket) {
		t.Helper()
		fromReader := continuity(reader, request.Generation(), wire.RoleInitiator)
		fromPublisher := continuity(publisher, response.Generation(), wire.RolePublisher)
		if err := reader.InstallReplacement(readerEpisode, request, fromPublisher, nil); err != nil {
			t.Fatal(err)
		}
		readerACK := installationACK(reader)
		if request.Generation() == 4 {
			// Losing either confirmation must keep the Reader inside the
			// exhausted first episode. A local ACK write proves no delivery.
			if _, err := readerEpisode.Begin(4, time.Now()); !errors.Is(err, ErrRecoveryExhausted) {
				t.Fatal("Reader renewed before the Publisher confirmed installation", err)
			}
			for _, invalid := range []*wire.Acknowledgement{nil, {AttachmentGeneration: 3}, {AttachmentGeneration: 4, Offset: 1}, {AttachmentGeneration: 4, Terminal: true}} {
				if err := publisher.InstallReplacement(publisherEpisode, response, fromReader, invalid); !errors.Is(err, ErrIntegrity) ||
					publisher.Generation() != 1 || !publisherEpisode.Owns(response) {
					t.Fatal("invalid installation ACK changed the Publisher", invalid, err)
				}
			}
		}
		if err := publisher.InstallReplacement(publisherEpisode, response, fromReader, readerACK.Acknowledgement); err != nil {
			t.Fatal(err)
		}
		publisherACK := installationACK(publisher)
		if request.Generation() == 4 {
			// A lost Publisher ACK leaves the Reader on its original allowance
			// even after the Publisher has installed the generation.
			if _, err := readerEpisode.Begin(4, time.Now()); !errors.Is(err, ErrRecoveryExhausted) {
				t.Fatal("undelivered Publisher ACK renewed the Reader's allowance", err)
			}
		}
		if err := reader.AcceptRecord(publisherACK); err != nil {
			t.Fatal(err)
		}
	}

	time.Sleep(time.Second)
	loss := errors.New("replacement line lost")
	for _, generation := range []uint64{2, 3} {
		request, response := propose(generation)
		if readerEpisode.Reject(request, loss) != loss || publisherEpisode.Reject(response, loss) != loss {
			t.Fatal("failed proposal did not retain the loss")
		}
	}
	request, response := propose(4)
	install(request, response)

	const block = "short block"
	time.Sleep(time.Second)
	if err := publisher.Write([]byte(block)); err != nil {
		t.Fatal(err)
	}
	record, write, err := publisher.BeginRecordWrite(wire.MaximumContinuousDataBytes)
	if err != nil || record.Data == nil || string(record.Data.Payload) != block {
		t.Fatal("missing short Data record", record, err)
	}
	before := reader.Progress()
	if err := reader.AcceptRecord(record); err != nil {
		t.Fatal(err)
	}
	if reader.Progress() == before {
		t.Fatal("Reader did not record the received block")
	}
	readerEpisode.Progress(time.Now())
	before = publisher.Progress()
	if err := publisher.FinishRecordWrite(write, nil); err != nil {
		t.Fatal(err)
	}
	if publisher.Progress() == before {
		t.Fatal("Publisher did not record the completed write")
	}
	publisherEpisode.Progress(time.Now())
	if reader.RecordWritePending() || publisher.ReplayOffsets().SendBase != 0 {
		t.Fatal("short block was already acknowledged")
	}

	time.Sleep(time.Second)
	request, response = propose(5)
	if request.IsRetry() || response.IsRetry() || !request.Deadline().Equal(cutoff) || !response.Deadline().Equal(cutoff) {
		t.Fatal("second loss did not start a fresh allowance inside the original cutoff", request, response)
	}
	install(request, response)
	if reader.Generation() != 5 || publisher.Generation() != 5 || publisher.ReplayOffsets().SendBase != uint64(len(block)) || publisher.RecordWritePending() {
		t.Fatal("replacement did not reconcile the received block", reader.ReplayOffsets(), publisher.ReplayOffsets())
	}
	var output [len(block)]byte
	if n, err := reader.Read(output[:]); n != len(block) || err != nil || string(output[:]) != block {
		t.Fatal("second replacement lost the unread block", n, err)
	}
	if n, err := reader.Read(output[:]); n != 0 || err != nil {
		t.Fatal("second replacement duplicated the block", n, err)
	}
}
