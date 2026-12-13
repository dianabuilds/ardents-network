//go:build linux && document_worker_installed

package endpoint

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"math/rand/v2"
	"net"
	"time"
)

// JourneyStream specifies deterministic binary input generated on a participant.
type JourneyStream struct {
	Bytes          int64
	Seed           uint64
	BytesPerSecond int64
}

func (input JourneyStream) Reader() *io.LimitedReader {
	var seed [32]byte
	binary.BigEndian.PutUint64(seed[:], input.Seed)
	return &io.LimitedReader{R: rand.NewChaCha8(seed), N: input.Bytes}
}

// PacedReader generates the same bytes while bounding its production rate.
func (input JourneyStream) PacedReader(ctx context.Context) io.Reader {
	source := input.Reader()
	if input.BytesPerSecond == 0 {
		return source
	}
	return &journeyPacedReader{ctx: ctx, source: source, rate: input.BytesPerSecond}
}

type journeyPacedReader struct {
	ctx    context.Context
	source *io.LimitedReader
	rate   int64
}

func (input *journeyPacedReader) Read(dst []byte) (int, error) {
	size := min(int64(len(dst)), input.source.N, 32<<10)
	if size == 0 {
		return input.source.Read(dst)
	}
	if err := waitJourneyBytes(input.ctx, size, input.rate); err != nil {
		return 0, err
	}
	return input.source.Read(dst[:size])
}

// The Service continuation fixture drains a prefix slowly, then leaves
// a full Forward grant of useful work to complete at normal speed.
const (
	ContinuationRate   = 52 << 10
	ContinuationPrefix = 32 << 20
)

// PacedJourneyOutput represents a consumer draining a real CLI at the specified rate.
func PacedJourneyOutput(ctx context.Context, out io.Writer, rate int64) io.Writer {
	return &journeyPacedOutput{ctx: ctx, out: out, rate: rate}
}

type journeyPacedOutput struct {
	ctx   context.Context
	out   io.Writer
	rate  int64
	paced int64
}

func (o *journeyPacedOutput) Write(p []byte) (int, error) {
	size := int64(len(p))
	if o.rate == ContinuationRate {
		size = min(size, ContinuationPrefix-o.paced)
		if size == 0 {
			return o.out.Write(p)
		}
		o.paced += size
	}
	if err := waitJourneyBytes(o.ctx, size, o.rate); err != nil {
		return 0, err
	}
	return o.out.Write(p)
}

func waitJourneyBytes(ctx context.Context, size, rate int64) error {
	timer := time.NewTimer(time.Duration(size) * time.Second / time.Duration(rate))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// JourneyStreamProof summarizes bytes received through the public CLI.
type JourneyStreamProof struct {
	Bytes  int64
	SHA256 [sha256.Size]byte
}

// JourneyStreamOutput records an output proof with constant storage.
type JourneyStreamOutput struct {
	bytes  int64
	digest hash.Hash
}

func NewJourneyStreamOutput() *JourneyStreamOutput {
	return &JourneyStreamOutput{digest: sha256.New()}
}

func (output *JourneyStreamOutput) Write(data []byte) (int, error) {
	size, err := output.digest.Write(data)
	output.bytes += int64(size)
	return size, err
}

func (output *JourneyStreamOutput) Proof() JourneyStreamProof {
	proof := JourneyStreamProof{Bytes: output.bytes}
	_ = output.digest.Sum(proof.SHA256[:0])
	return proof
}

// JourneyTiming measures delivered payload between the first and last nonempty
// write. The slowest window includes pauses between consecutive writes.
type JourneyTiming struct {
	FirstByte, Elapsed, LongestGap, AfterLast time.Duration
	BytesAfterFirst, LongestGapOffset         int64
	Windows                                   int
	SlowestMiBPerSecond                       float64
}

func (m JourneyTiming) MiBPerSecond() float64 {
	if m.Elapsed <= 0 {
		return 0
	}
	return float64(m.BytesAfterFirst) / (1 << 20) / m.Elapsed.Seconds()
}

type MeasuredJourneyOutput struct {
	*JourneyStreamOutput
	started, first, last, windowStart time.Time
	windowBytes                       int64
	Timing                            JourneyTiming
}

func NewMeasuredJourneyOutput() *MeasuredJourneyOutput {
	return &MeasuredJourneyOutput{JourneyStreamOutput: NewJourneyStreamOutput(), started: time.Now()}
}

func (output *MeasuredJourneyOutput) Write(data []byte) (int, error) {
	n, err := output.JourneyStreamOutput.Write(data)
	if n == 0 {
		return n, err
	}
	now := time.Now()
	if output.first.IsZero() {
		output.Timing.FirstByte = now.Sub(output.started)
		output.first, output.last, output.windowStart = now, now, now
		return n, err
	}
	output.Timing.Elapsed = now.Sub(output.first)
	gap := now.Sub(output.last)
	priorBytes := output.bytes - int64(n)
	if gap > output.Timing.LongestGap {
		output.Timing.LongestGap, output.Timing.LongestGapOffset = gap, priorBytes
	}
	output.last = now
	output.Timing.BytesAfterFirst += int64(n)
	output.windowBytes += int64(n)
	if output.windowBytes >= 1<<20 {
		d := now.Sub(output.windowStart)
		if d > 0 {
			rate := float64(output.windowBytes) / (1 << 20) / d.Seconds()
			if output.Timing.Windows == 0 || rate < output.Timing.SlowestMiBPerSecond {
				output.Timing.SlowestMiBPerSecond = rate
			}
			output.Timing.Windows++
			output.windowBytes, output.windowStart = 0, now
		}
	}
	return n, err
}

// Finish records when the actual CLI exits, after stdout has been joined.
func (output *MeasuredJourneyOutput) Finish() {
	if !output.last.IsZero() {
		output.Timing.AfterLast = time.Since(output.last)
	}
}

// ExchangeJourneyBaseline measures both directions of the same established
// direct socket concurrently. The sender reproduces the Application offer.
func ExchangeJourneyBaseline(ctx context.Context, conn net.Conn, send, receive JourneyStream) (*MeasuredJourneyOutput, error) {
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(interrupted)
		_ = conn.Close()
	})
	defer func() {
		if !stop() {
			<-interrupted
		}
	}()
	sent := make(chan error, 1)
	go func() {
		n, err := io.Copy(conn, send.PacedReader(ctx))
		if err == nil && n != send.Bytes {
			err = io.ErrShortWrite
		}
		if err != nil {
			_ = conn.Close()
		}
		sent <- err
	}()
	output := NewMeasuredJourneyOutput()
	_, err := io.CopyN(output, conn, receive.Bytes)
	if err != nil {
		_ = conn.Close()
	}
	return output, errors.Join(err, <-sent, ctx.Err())
}
