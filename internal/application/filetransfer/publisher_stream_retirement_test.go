package filetransfer

import (
	"slices"
	"testing"
)

func activePublisherConnections(t *testing.T, count int) *publisherConnections {
	t.Helper()
	owner := &publisherConnections{ctx: t.Context(), attachment: &relayPort{}, byID: make(map[uint32]*publisherStream)}
	for range count {
		stream := &publisherStream{requestReady: true}
		owner.streams = append(owner.streams, stream)
		if err := owner.advance(stream); err != nil {
			t.Fatal(err)
		}
	}
	if owner.active != count || len(owner.byID) != count {
		t.Fatalf("activated %d streams with %d indexed, want %d", owner.active, len(owner.byID), count)
	}
	return owner
}

func retirePublisherStream(t *testing.T, owner *publisherConnections, index int) {
	t.Helper()
	before := owner.streams
	stream := before[index]
	stream.workerClosed = true
	if err := owner.fromService(publisherEvent{kind: 4, stream: stream}); err != nil {
		t.Fatal(err)
	}
	if err := owner.advance(stream); err != nil {
		t.Fatal(err)
	}
	remaining := len(before) - 1
	if len(owner.streams) != remaining || owner.active != remaining || len(owner.byID) != remaining || owner.byID[stream.id] != nil {
		t.Fatalf("after retiring %d: streams=%d active=%d indexed=%d", stream.id, len(owner.streams), owner.active, len(owner.byID))
	}
	if retained := before[remaining]; retained != nil {
		t.Fatalf("after retiring %d, backing slot %d still holds stream %d", stream.id, remaining, retained.id)
	}
}

func TestPublisherRetiresActiveStreamsInReverseOrder(t *testing.T) {
	owner := activePublisherConnections(t, publisherActiveLimit)
	for i := publisherActiveLimit - 1; i >= 0; i-- {
		retirePublisherStream(t, owner, i)
	}
}

func TestPublisherRetiresMiddleStreamInOrder(t *testing.T) {
	owner := activePublisherConnections(t, 5)
	want := []*publisherStream{owner.streams[0], owner.streams[1], owner.streams[3], owner.streams[4]}
	retirePublisherStream(t, owner, 2)
	if !slices.Equal(owner.streams, want) {
		t.Fatal("retiring the middle stream changed its neighbors or their order")
	}
	for _, stream := range want {
		if owner.byID[stream.id] != stream {
			t.Fatalf("lost index for remaining stream %d", stream.id)
		}
	}
}

func TestPublisherProgressLeavesOtherStreamsAlone(t *testing.T) {
	owner := activePublisherConnections(t, 2)
	changed, other := owner.streams[0], owner.streams[1]
	// Stage output on both streams to make any unrelated write observable.
	for _, stream := range owner.streams {
		stream.io = &publisherStreamIO{writes: make(chan publisherWrite, 1)}
		if err := owner.fromWorker(workerFrame{kind: 2, id: stream.id, body: []byte{byte(stream.id)}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := owner.advance(changed); err != nil {
		t.Fatal(err)
	}
	select {
	case write := <-changed.io.writes:
		if !slices.Equal(write.body, []byte{byte(changed.id)}) {
			t.Fatal("changed stream wrote the wrong DATA")
		}
	default:
		t.Fatal("changed stream did not progress")
	}
	if other.writePending || other.queued != 1 || len(other.io.writes) != 0 {
		t.Fatal("progress on one stream scheduled an unrelated write")
	}
}
