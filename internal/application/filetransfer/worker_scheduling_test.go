package filetransfer

import (
	"fmt"
	"testing"
)

func BenchmarkWorkerScheduling(b *testing.B) {
	for _, count := range []int{1, 64} {
		b.Run(fmt.Sprintf("streams=%d", count), func(b *testing.B) {
			owner := workerMultiplexer{streams: make(map[uint32]*workerStream)}
			block := make([]byte, workerFrameLimit)
			for i := range count {
				id := uint32(2*i + 1)
				owner.order = append(owner.order, id)
				owner.streams[id] = &workerStream{id: id, ready: true, receivedEOF: true, output: block, sendCredit: workerCredit}
			}
			b.ReportAllocs()
			for b.Loop() {
				frame, index, ok := owner.nextFrame()
				if !ok {
					b.Fatal("no ready frame")
				}
				owner.sent(frame, index)
				// Keep every stream ready without measuring transport or replenishment I/O.
				frame.current.offset = 0
				frame.current.sendCredit = workerCredit
			}
		})
	}
}

func TestWorkerSchedulingDiscardsSelectionOnInput(t *testing.T) {
	owner := workerMultiplexer{
		initial: workerInitialization{mode: PublisherWorker, snapshot: make([]byte, workerCredit)},
		streams: make(map[uint32]*workerStream),
	}
	for _, id := range []uint32{1, 3, 5, 7, 9} {
		if _, err := owner.receive(workerFrame{kind: 1, id: id}); err != nil {
			t.Fatal(err)
		}
		if id != 3 {
			if _, err := owner.receive(workerFrame{kind: 4, id: id}); err != nil {
				t.Fatal(err)
			}
		}
	}
	send := func(ids ...uint32) {
		t.Helper()
		for _, id := range ids {
			f, index, ok := owner.nextFrame()
			if !ok || f.kind != 2 || f.id != id || len(f.body) != workerFrameLimit {
				t.Fatalf("want DATA for %d, got kind %d id %d size %d", id, f.kind, f.id, len(f.body))
			}
			owner.sent(f, index)
		}
	}
	// ID 3 has no EOF. After wrapping, input retires the selected ID 5.
	send(1, 5, 7, 9, 1)
	pending, _, ok := owner.nextFrame()
	if !ok || pending.id != 5 {
		t.Fatal("expected pending stream 5")
	}
	if _, err := owner.receive(workerFrame{kind: 5, id: 5, body: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	if owner.cursor != 1 || !pending.current.closed.Load() || owner.streams[5] != nil ||
		pending.current.offset != workerFrameLimit || pending.current.sendCredit != workerCredit-workerFrameLimit {
		t.Fatal("retirement lost the stream or committed an unsent frame")
	}
	send(7, 9, 1, 7, 9, 1, 7, 9)
	for _, id := range []uint32{1, 7, 9} {
		f, index, ok := owner.nextFrame()
		if !ok || f.kind != 4 || f.id != id {
			t.Fatalf("want EOF for %d, got kind %d id %d", id, f.kind, f.id)
		}
		owner.sent(f, index)
	}
	if _, _, ok := owner.nextFrame(); ok {
		t.Fatal("scheduled an unready or finished stream")
	}
}

func TestWorkerSchedulingResultAfterTerminal(t *testing.T) {
	owner := workerMultiplexer{initial: workerInitialization{mode: ReaderWorker}, streams: make(map[uint32]*workerStream)}
	if _, err := owner.receive(workerFrame{kind: 1, id: 1}); err != nil {
		t.Fatal(err)
	}
	eof, index, ok := owner.nextFrame()
	if !ok || eof.kind != 4 || eof.id != 1 {
		t.Fatal("missing reader EOF")
	}
	owner.sent(eof, index)
	for _, frame := range []workerFrame{{kind: 4, id: 1}, {kind: 5, id: 1, body: []byte{0}}} {
		if _, err := owner.receive(frame); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []byte{6, 4} {
		frame, index, ok := owner.nextFrame()
		if !ok || frame.kind != kind || frame.id != 2 || index != 0 || len(owner.order) != 1 || owner.order[0] != 2 {
			t.Fatalf("want kind %d on sole result stream, got kind %d id %d index %d order %v", kind, frame.kind, frame.id, index, owner.order)
		}
		owner.sent(frame, index)
	}
}
