package filetransfer

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"sync"
)

var (
	errWorkerRelayProtocol = errors.New("byte-stream worker framing did not complete")
	errWorkerRelayClosed   = errors.New("byte-stream worker attachment closed before completion")
	errWorkerRelayRead     = errors.New("byte-stream source read failed")
	errWorkerRelayWrite    = errors.New("byte-stream destination write failed")
)

type byteStreamFirstFailure struct{ workerAttachmentFailure }

const originalByteStreamFailure = "original byte-stream exchange failed"

// ByteStreamCause returns the original exchange failure, before errors from
// interrupting the remaining borrowers. Setup failures are returned as given.
func ByteStreamCause(err error) error {
	if first, ok := errors.AsType[byteStreamFirstFailure](err); ok {
		return first.cause
	}
	return err
}

// ByteStreamFailure projects fixed categories without exposing peer, path or bytes.
func ByteStreamFailure(err error) string {
	err = ByteStreamCause(err)
	switch {
	case errors.Is(err, errWorkerRelayClosed):
		return errWorkerRelayClosed.Error()
	case errors.Is(err, errWorkerRelayProtocol):
		return errWorkerRelayProtocol.Error()
	case errors.Is(err, errWorkerRelayRead):
		return errWorkerRelayRead.Error()
	case errors.Is(err, errWorkerRelayWrite):
		return errWorkerRelayWrite.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "byte-stream exchange exceeded its deadline"
	default:
		return "byte-stream worker handoff or exchange failed"
	}
}

// ByteStreamPort is a local or authenticated byte attachment with directional EOF.
// Its Close interrupts both pending reads and writes.
type ByteStreamPort interface {
	io.ReadWriteCloser
	CloseInput() error
}

const workerRelayFrames = workerCredit / workerFrameLimit

// workerRelayCredit keeps the ordered sizes already exposed to the fixed
// worker. The sole reader can validate credit while the sender reads its port.
type workerRelayCredit struct {
	mu        sync.Mutex
	pending   [workerRelayFrames]uint32
	count     int
	forwarded int
	consumed  int
	changed   chan struct{}
}

func (credit *workerRelayCredit) expose(size uint32) bool {
	credit.mu.Lock()
	defer credit.mu.Unlock()
	if credit.count == len(credit.pending) {
		return false
	}
	credit.pending[credit.count] = size
	credit.count++
	return true
}

func (credit *workerRelayCredit) observeForwarded(size uint32) bool {
	credit.mu.Lock()
	defer credit.mu.Unlock()
	if credit.forwarded == credit.count || credit.pending[credit.forwarded] != size {
		return false
	}
	credit.forwarded++
	return true
}

func (credit *workerRelayCredit) consume(size uint32) bool {
	credit.mu.Lock()
	defer credit.mu.Unlock()
	if credit.consumed == credit.forwarded || credit.pending[credit.consumed] != size {
		return false
	}
	credit.consumed++
	return true
}

func (credit *workerRelayCredit) acknowledge(size uint32) bool {
	credit.mu.Lock()
	defer credit.mu.Unlock()
	if credit.consumed == 0 || credit.pending[0] != size {
		return false
	}
	credit.count--
	credit.forwarded--
	credit.consumed--
	copy(credit.pending[:], credit.pending[1:credit.count+1])
	select {
	case credit.changed <- struct{}{}:
	default:
	}
	return true
}

func (credit *workerRelayCredit) waitForSlots(ctx context.Context, limit int) (int, error) {
	for {
		credit.mu.Lock()
		available := limit - credit.count
		credit.mu.Unlock()
		if available > 0 {
			return available, ctx.Err()
		}
		select {
		case <-credit.changed:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

// BridgeByteStreamWorker runs the fixed two-port exchange after verified worker
// initialization. Both ports and the worker attachment are borrowed for the
// exchange. The caller still owns authentication and terminal policy.
func BridgeByteStreamWorker(ctx context.Context, attachment io.ReadWriteCloser, first, second ByteStreamPort) (result error) {
	if ctx == nil || attachment == nil || first == nil || second == nil {
		return errors.New("byte-stream worker attachments are unavailable")
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	retired := make(chan struct{})
	stop := context.AfterFunc(child, func() {
		defer close(retired)
		_ = attachment.Close()
		_ = first.Close()
		_ = second.Close()
	})
	defer func() {
		if result == nil && stop() {
			result = attachment.Close()
			return
		}
		cancel()
		<-retired
	}()
	for _, id := range []uint32{1, 3} {
		if err := writeWorkerFrame(attachment, workerFrame{kind: 1, id: id}); err != nil {
			return err
		}
	}
	ports := [2]ByteStreamPort{first, second}
	incoming := [2]chan workerFrame{make(chan workerFrame, workerRelayFrames+1), make(chan workerFrame, workerRelayFrames+1)}
	credits := [2]workerRelayCredit{{changed: make(chan struct{}, 1)}, {changed: make(chan struct{}, 1)}}
	// Tokens are destination-specific. A nil token allocates on first use.
	var buffers [2]chan []byte
	for i := range buffers {
		buffers[i] = make(chan []byte, workerRelayFrames)
		for range workerRelayFrames {
			buffers[i] <- nil
		}
	}
	var writeMu sync.Mutex
	write := func(kind byte, id uint32, packet []byte) error {
		body := packet[workerHeaderSize:]
		putWorkerHeader(packet, kind, id, len(body))
		writeMu.Lock()
		defer writeMu.Unlock()
		if err := child.Err(); err != nil {
			return err
		}
		index := (id - 1) / 2
		if kind == 2 && !credits[index].expose(uint32(len(body))) {
			return errWorkerRelayProtocol
		}
		if kind == 3 && !credits[1-index].consume(binary.BigEndian.Uint32(body)) {
			return errWorkerRelayProtocol
		}
		if err := writeWorkerBytes(attachment, packet); err != nil {
			return errors.Join(errWorkerRelayProtocol, err)
		}
		return nil
	}
	var firstFailure error
	var retainFailure sync.Once
	fail := func(err error) {
		if err != nil {
			retainFailure.Do(func() { firstFailure = err })
			cancel()
		}
	}
	results := make(chan error, 4)
	receiveDone := make(chan error, 1)
	finishing := make(chan struct{})
	go func() {
		for {
			frame, err := readWorkerRelayFrame(attachment, buffers)
			if err != nil {
				if !errors.Is(err, io.EOF) {
					err = errors.Join(errWorkerRelayProtocol, err)
				} else {
					err = errors.Join(errWorkerRelayClosed, err)
				}
				fail(err)
				receiveDone <- err
				return
			}
			if frame.kind == 5 {
				select {
				case <-finishing:
					if frame.id == 1 && frame.body[0] == 0 {
						receiveDone <- nil
						return
					}
				default:
				}
				fail(errWorkerRelayProtocol)
				receiveDone <- errWorkerRelayProtocol
				return
			}
			if frame.id != 1 && frame.id != 3 {
				fail(errWorkerRelayProtocol)
				receiveDone <- errWorkerRelayProtocol
				return
			}
			index := (frame.id - 1) / 2
			switch frame.kind {
			case 2, 4:
				if frame.kind == 2 && !credits[1-index].observeForwarded(uint32(len(frame.body))) {
					break
				}
				select {
				case incoming[index] <- frame:
					continue
				default:
				}
			case 3:
				if credits[index].acknowledge(binary.BigEndian.Uint32(frame.body)) {
					continue
				}
			}
			fail(errWorkerRelayProtocol)
			receiveDone <- errWorkerRelayProtocol
			return
		}
	}()
	for index, port := range ports {
		id := uint32(2*index + 1)
		go func() {
			err := sendWorkerBytes(child, port, id, &credits[index], write)
			fail(err)
			results <- err
		}()
		go func() {
			err := receiveWorkerBytes(child, port, incoming[index], buffers[index], write)
			fail(err)
			results <- err
		}()
	}
	for range 4 {
		result = errors.Join(result, <-results)
	}
	if result == nil && child.Err() == nil {
		close(finishing)
		result = write(5, 1, make([]byte, workerHeaderSize+1))
		if result != nil {
			cancel()
		}
		// Join the authenticated worker receipt before closing its socket.
		return errors.Join(result, <-receiveDone, ctx.Err())
	}
	cancel()
	result = errors.Join(result, <-receiveDone, ctx.Err())
	if firstFailure != nil {
		return errors.Join(byteStreamFirstFailure{workerAttachmentFailure{message: originalByteStreamFailure, cause: firstFailure}}, result)
	}
	return result
}

// Callers own packet until the synchronous write completes and leave
// workerHeaderSize bytes free at its front for the frame header.
type relayWrite func(kind byte, id uint32, packet []byte) error

func sendWorkerBytes(ctx context.Context, port io.Reader, id uint32, credit *workerRelayCredit, write relayWrite) error {
	var buffer [workerHeaderSize + workerCredit]byte
	defer clear(buffer[:])
	for {
		available, err := credit.waitForSlots(ctx, workerRelayFrames)
		if err != nil {
			return err
		}
		// This sender alone can expose new frames. While it reads, the
		// receiver can only return slots, so the batch fits the original credit.
		offer := buffer[workerHeaderSize : workerHeaderSize+available*workerFrameLimit]
		n, err := port.Read(offer)
		if n < 0 || n > len(offer) {
			return errWorkerRelayRead
		}
		if err != nil && err != io.EOF {
			// A failed read cannot wait for additional output or credit.
			return errors.Join(errWorkerRelayRead, err)
		}
		// The next header reuses the tail of the preceding completed
		// frame. No unsent byte is overwritten, even on short writes.
		for offset := 0; offset < n; {
			end := min(offset+workerFrameLimit, n)
			if writeErr := write(2, id, buffer[offset:workerHeaderSize+end]); writeErr != nil {
				return writeErr
			}
			offset = end
		}
		if err == io.EOF {
			if _, drainErr := credit.waitForSlots(ctx, 1); drainErr != nil {
				return drainErr
			}
			return write(4, id, buffer[:workerHeaderSize])
		}
	}
}

// Each outstanding DATA occupies one slot until the destination finishes Write.
func readWorkerRelayFrame(input io.Reader, buffers [2]chan []byte) (workerFrame, error) {
	frame, size, err := readWorkerFrameHeader(input)
	if err != nil {
		return workerFrame{}, err
	}
	var exhausted bool
	if frame.kind == 2 && (frame.id == 1 || frame.id == 3) {
		select {
		case body := <-buffers[(frame.id-1)/2]:
			if body == nil {
				body = make([]byte, workerFrameLimit)
			}
			frame.body = body[:size]
		default:
			exhausted = true
		}
	}
	if frame.body == nil {
		frame.body = make([]byte, size)
	}
	if _, err := io.ReadFull(input, frame.body); err != nil {
		return workerFrame{}, err
	}
	// Preserve a truncated body's read error even on excess DATA.
	if exhausted {
		return workerFrame{}, errWorkerRelayProtocol
	}
	return frame, nil
}

func receiveWorkerBytes(ctx context.Context, port ByteStreamPort, incoming <-chan workerFrame, buffers chan<- []byte, write relayWrite) error {
	var credit [workerHeaderSize + 4]byte
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case frame := <-incoming:
			if frame.kind == 4 {
				return port.CloseInput()
			}
			if err := writeWorkerBytes(port, frame.body); err != nil {
				return errors.Join(errWorkerRelayWrite, err)
			}
			size := uint32(len(frame.body))
			buffers <- frame.body[:cap(frame.body)]
			binary.BigEndian.PutUint32(credit[workerHeaderSize:], size)
			if err := write(3, frame.id, credit[:]); err != nil {
				return err
			}
		}
	}
}
