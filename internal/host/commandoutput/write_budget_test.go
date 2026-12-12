//go:build linux || darwin || windows

package commandoutput

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type delayedOutput struct {
	delay  time.Duration
	writes int
}

func (out *delayedOutput) Write(raw []byte) (int, error) {
	out.writes++
	time.Sleep(out.delay)
	return len(raw), nil
}

func TestOutputWriteBudgets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		sink := &delayedOutput{delay: time.Second - time.Nanosecond}
		if _, err := Writer(ctx, sink).Write([]byte("a")); err != nil {
			t.Fatal(err)
		}
		sink.delay = time.Second + time.Nanosecond
		if _, err := Writer(ctx, sink).Write([]byte("b")); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ordinary budget: %v", err)
		}
		short, stop := context.WithTimeout(ctx, 10*time.Millisecond)
		defer stop()
		live, finish := Final(short, sink)
		defer finish()
		sink.delay = 11 * time.Millisecond
		if _, err := live.Write([]byte("c")); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("earlier parent deadline: %v", err)
		}
		cancel()
		if _, err := Writer(ctx, sink).Write([]byte("d")); !errors.Is(err, context.Canceled) || sink.writes != 3 {
			t.Fatalf("canceled output reached sink: writes %d, error %v", sink.writes, err)
		}
		final, closeReport := Final(ctx, sink)
		defer closeReport()
		sink.delay = 100*time.Millisecond - time.Nanosecond
		if _, err := final.Write([]byte("e")); err != nil {
			t.Fatal(err)
		}
		sink.delay = 2 * time.Nanosecond
		if _, err := final.Write([]byte("f")); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("second write renewed the final budget: %v", err)
		}
	})
}

func TestBlockingOutputBeforeStartAndAfterProgress(t *testing.T) {
	reader, target := outputPipe(t)
	_ = target.Fd()
	canceled, stop := context.WithCancel(t.Context())
	stop()
	// A closed descriptor would fail at Stat or spawn if cancellation lost.
	invalid, err := os.CreateTemp(t.TempDir(), "closed")
	if err != nil {
		t.Fatal(err)
	}
	if err := invalid.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Writer(canceled, invalid).Write([]byte("ignored")); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled write: %v", err)
	}
	if n, err := Writer(t.Context(), invalid).Write(nil); n != 0 || err != nil {
		t.Fatalf("empty write = %d, %v", n, err)
	}
	// The body exceeds a native pipe. After one observed byte leave the
	// reader idle through the absolute write deadline and physical join.
	body := bytes.Repeat([]byte("data"), 1<<20)
	ctx, cancel := context.WithCancel(t.Context())
	var work sync.WaitGroup
	result := make(chan error, 1)
	started := make(chan error, 1)
	var first [1]byte
	work.Go(func() {
		_, err := Writer(ctx, target).Write(body)
		result <- err
	})
	work.Go(func() {
		_, err := io.ReadFull(reader, first[:])
		started <- err
	})
	timer := time.NewTimer(10 * time.Second)
	defer func() {
		timer.Stop()
		cancel()
		if err := reader.Close(); err != nil {
			t.Error(err)
		}
		work.Wait()
	}()
	select {
	case err := <-started:
		if err != nil {
			t.Fatal(err)
		}
	case err := <-result:
		t.Fatalf("write ended before progress: %v", err)
	case <-timer.C:
		t.Fatal("no native progress")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("blocked write: %v", err)
		}
	case <-timer.C:
		t.Fatal("deadline did not retire the blocked write")
	}
	if err := target.Close(); err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(reader)
	got := append(first[:], rest...)
	if err != nil || len(got) >= len(body) || !bytes.HasPrefix(body, got) {
		t.Fatalf("partial output = %d bytes, error %v", len(got), err)
	}
}
