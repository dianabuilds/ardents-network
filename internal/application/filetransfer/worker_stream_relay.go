package filetransfer

import (
	"encoding/binary"
	"errors"
	"io"
)

type relayDirection struct {
	credit   uint32
	finished bool
	opened   bool
}

// The fixed worker moves one stream between two local attachments selected by
// Endpoint. It sees no address, pathname, command, key or remote metadata.
// Explicit credit from the receiver is propagated back to the original sender.
func relayWorkerStreams(attachment io.ReadWriter) error {
	directions := [2]relayDirection{{credit: workerCredit}, {credit: workerCredit}}
	var buffer [workerHeaderSize + workerFrameLimit]byte
	defer clear(buffer[:])
	for {
		// Retain one complete frame through the final partial write. Only
		// the destination ID changes on the way back to the Endpoint.
		frame, size, err := readWorkerHeaderInto(attachment, buffer[:workerHeaderSize])
		if err != nil {
			return err
		}
		packet := buffer[:workerHeaderSize+size]
		frame.body = packet[workerHeaderSize:]
		if _, err := io.ReadFull(attachment, frame.body); err != nil {
			return err
		}
		var index int
		switch frame.id {
		case 1:
			index = 0
		case 3:
			index = 1
		default:
			return errors.New("byte-stream worker attachment is invalid")
		}
		source, target := &directions[index], &directions[1-index]
		if frame.kind == 1 {
			if source.opened {
				return errors.New("byte-stream worker attachment was already opened")
			}
			source.opened = true
			continue
		}
		if !source.opened || !target.opened {
			return errors.New("byte-stream worker requires both attachments")
		}
		switch frame.kind {
		case 2:
			size := uint32(len(frame.body))
			if source.finished || size > source.credit {
				return errors.New("byte-stream worker input exceeds its credit")
			}
			source.credit -= size
		case 3:
			credit := binary.BigEndian.Uint32(frame.body)
			if credit == 0 || credit > workerCredit-target.credit {
				return errors.New("byte-stream worker credit is invalid")
			}
			target.credit += credit
		case 4:
			if source.finished {
				return errors.New("byte-stream worker input already ended")
			}
			source.finished = true
		case 5:
			if frame.body[0] != 0 || !source.finished || !target.finished {
				return errors.New("byte-stream worker exchange was interrupted")
			}
			// The host authenticates this receipt on the worker attachment.
			// Socket EOF alone carries no authenticated completion.
			return writeWorkerBytes(attachment, packet)
		}
		binary.BigEndian.PutUint32(packet[1:5], 4-frame.id)
		if err := writeWorkerBytes(attachment, packet); err != nil {
			return err
		}
	}
}
