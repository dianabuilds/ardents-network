package filetransfer

import "encoding/binary"

// nextFrame schedules one available frame per stream in round-robin order.
// Snapshot/result slices are shared immutable data, never copied per Connection.
func (owner *workerMultiplexer) nextFrame() (workerFrame, int, bool) {
	if owner.readerResult && !owner.resultAnnounced {
		// Reader terminal processing replaces its sole stream (1) with RESULT (2).
		if result := owner.streams[2]; result != nil {
			return workerFrame{kind: 6, id: 2, body: result.header, current: result}, 0, true
		}
	}
	for offset := range len(owner.order) {
		index := (owner.cursor + offset) % len(owner.order)
		stream := owner.streams[owner.order[index]]
		if stream.rejected {
			if !stream.closeSent {
				return workerFrame{kind: 5, id: stream.id, body: []byte{1}, current: stream}, index, true
			}
			continue
		}
		if stream.id%2 == 1 && stream.receiveCredit < workerCredit && !stream.receivedEOF {
			body := make([]byte, 4)
			binary.BigEndian.PutUint32(body, workerCredit-stream.receiveCredit)
			return workerFrame{kind: 3, id: stream.id, body: body, current: stream}, index, true
		}
		if !stream.ready || stream.sentEOF {
			continue
		}
		if owner.initial.sourced && len(stream.output) == 0 && !stream.sourceEnded {
			if stream.sendCredit > 0 && !stream.sourceWaiting {
				return workerFrame{kind: sourceRequestFrame, id: stream.id, current: stream}, index, true
			}
			continue
		}
		if stream.offset == len(stream.header)+len(stream.output) {
			return workerFrame{kind: 4, id: stream.id, current: stream}, index, true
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
		return workerFrame{kind: 2, id: stream.id, body: body[:length], current: stream}, index, true
	}
	return workerFrame{}, 0, false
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
