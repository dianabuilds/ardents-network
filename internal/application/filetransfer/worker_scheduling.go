package filetransfer

import "encoding/binary"

// nextFrame schedules one available frame per stream in round-robin order.
// Snapshot/result slices are shared immutable data, never copied per Connection.
func (owner *workerMultiplexer) nextFrame() (int, workerFrame, bool) {
	if owner.readerResult && !owner.resultAnnounced {
		// Reader terminal processing replaces its sole stream (1) with RESULT (2).
		if result := owner.streams[2]; result != nil {
			return 0, workerFrame{kind: 6, id: 2, body: result.header, current: result}, true
		}
	}
	for offset := range len(owner.order) {
		index := (owner.cursor + offset) % len(owner.order)
		stream := owner.streams[owner.order[index]]
		if stream.rejected {
			if !stream.closeSent {
				return index, workerFrame{kind: 5, id: stream.id, body: []byte{1}, current: stream}, true
			}
			continue
		}
		if stream.id%2 == 1 && stream.receiveCredit < workerCredit && !stream.receivedEOF {
			body := make([]byte, 4)
			binary.BigEndian.PutUint32(body, workerCredit-stream.receiveCredit)
			return index, workerFrame{kind: 3, id: stream.id, body: body, current: stream}, true
		}
		if !stream.ready || stream.sentEOF {
			continue
		}
		if owner.initial.sourced && len(stream.output) == 0 && !stream.sourceEnded {
			if stream.sendCredit > 0 && !stream.sourceWaiting {
				return index, workerFrame{kind: sourceRequestFrame, id: stream.id, current: stream}, true
			}
			continue
		}
		if stream.offset == len(stream.header)+len(stream.output) {
			return index, workerFrame{kind: 4, id: stream.id, current: stream}, true
		}
		if stream.sendCredit == 0 {
			continue
		}
		var body []byte
		if stream.offset < len(stream.header) {
			body = stream.header[stream.offset:]
		} else {
			body = stream.output[stream.offset-len(stream.header):]
		}
		length := min(len(body), workerFrameLimit, int(stream.sendCredit))
		return index, workerFrame{kind: 2, id: stream.id, body: body[:length], current: stream}, true
	}
	return 0, workerFrame{}, false
}

// A source reply fits a single DATA frame by the receive credit check.
// Only the writer (or shutdown after its join) releases a committed frame.
func (owner *workerMultiplexer) releaseOutput(frame workerFrame) {
	if owner.initial.sourced && frame.kind == 2 {
		owner.blocks.release(frame.body)
	}
}

func (owner *workerMultiplexer) sent(frame workerFrame, index int) {
	stream := frame.current
	switch frame.kind {
	case 2:
		stream.offset += len(frame.body)
		stream.sendCredit -= uint32(len(frame.body))
		if owner.initial.sourced && stream.offset == len(stream.output) {
			// The frame writer may still own this block. Drop our reference.
			stream.output = nil
			stream.offset = 0
		}
	case 3:
		stream.receiveCredit += binary.BigEndian.Uint32(frame.body)
	case 4:
		stream.sentEOF = true
	case 5:
		stream.closeSent = true
	case sourceRequestFrame:
		stream.sourceWaiting = true
	case 6:
		owner.resultAnnounced = true
		stream.header = nil
	}
	owner.cursor = index + 1
}
