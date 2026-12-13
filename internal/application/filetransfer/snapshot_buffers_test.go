package filetransfer

import (
	"bytes"
	"io"
	"testing"
)

func TestSnapshotBuffersBoundClearAndReuse(t *testing.T) {
	buffers := snapshotBuffers{free: make(chan []byte, 1)}
	full := bytes.Repeat([]byte{0xa5}, workerFrameLimit)
	block, err := buffers.read(bytes.NewReader(full), workerFrameLimit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buffers.read(bytes.NewReader(full), 1); err == nil || !bytes.Equal(block, full) {
		t.Fatal("reused an outstanding block or exceeded capacity")
	}
	buffers.release(block)
	if _, err := buffers.read(bytes.NewReader(full[:7]), workerFrameLimit); err != io.ErrUnexpectedEOF {
		t.Fatal(err)
	}
	if bytes.Count(block, []byte{0}) != len(block) {
		t.Fatal("partial read retained snapshot bytes")
	}
	short, err := buffers.read(bytes.NewReader(full), 3)
	if err != nil || len(short) != 3 || &short[0] != &block[0] {
		t.Fatalf("short block did not reuse storage: %v", err)
	}
	buffers.release(short)
}

func TestSnapshotEchoHeldThroughWrite(t *testing.T) {
	blocks := &snapshotBuffers{free: make(chan []byte, 1)}
	stream := &publisherStream{id: 1, queue: bytes.Repeat([]byte{9}, publisherSnapshotWriteLimit), writePending: true, writeSize: publisherSnapshotWriteLimit, receiveCredit: workerFrameLimit}
	owner := &publisherConnections{echoes: blocks, source: bytes.NewReader(nil), byID: map[uint32]*publisherStream{1: stream}}
	for _, v := range []byte{2, 1} {
		stream.sourcePending = []byte{1}
		echo, err := blocks.read(bytes.NewReader([]byte{v}), 1)
		if err != nil {
			t.Fatal(err)
		}
		err = owner.fromWorker(workerFrame{kind: 2, id: 1, body: echo})
		if v == 2 {
			if err == nil || len(blocks.free) != 1 || echo[0] != 0 || stream.receiveCredit != workerFrameLimit {
				t.Fatal("mismatch escaped verification or retained its block")
			}
			continue
		}
		if err != nil || len(blocks.free) != 0 || echo[0] != 1 || stream.queued != 1 || stream.receiveCredit != workerFrameLimit-1 || bytes.Count(stream.queue, []byte{9}) != publisherSnapshotWriteLimit {
			t.Fatalf("verified tail overwrote or released a borrow: %v", err)
		}
		if owner.finishWrite(stream) != publisherSnapshotWriteLimit || stream.queue[0] != 1 || stream.tail != nil || echo[0] != 0 || len(blocks.free) != 1 {
			t.Fatal("tail lost or not released after copying")
		}
	}
}
