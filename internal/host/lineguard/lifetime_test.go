package lineguard

import (
	"context"
	"errors"
	"io"
	"testing"
)

type closer struct{ calls int }

func (c *closer) Close() error { c.calls++; return nil }

func TestHoldRequiresCancelableProcess(t *testing.T) {
	if Hold(context.Background(), io.Discard) == nil {
		t.Fatal("unbounded lifetime")
	}
	ctx, cancel := context.WithCancel(t.Context())
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	defer cancel()
	c := new(closer)
	done := make(chan error, 1)
	go func() { done <- hold(ctx, writer, c) }()
	var reply [5]byte
	if _, e := io.ReadFull(reader, reply[:]); e != nil || string(reply[:]) != "LIVE\n" {
		t.Fatal(e)
	}
	cancel()
	if e := <-done; !errors.Is(e, context.Canceled) || c.calls != 1 {
		t.Fatal(e, c.calls)
	}
}
func TestLostReadyClosesControl(t *testing.T) {
	c := new(closer)
	r, w := io.Pipe()
	_ = r.Close()
	defer w.Close()
	if hold(t.Context(), w, c) == nil || c.calls != 1 {
		t.Fatal("control retained")
	}
}
