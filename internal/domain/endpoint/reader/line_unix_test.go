//go:build linux || darwin

package reader

import (
	"context"
	"testing"
)

type readerLine struct{ ctx context.Context }

func (l readerLine) Context() context.Context                   { return l.ctx }
func (readerLine) PrepareTerminalContext(context.Context) error { return nil }

func TestLineAllowsExactlyOneReader(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	owner := New(Config{Line: readerLine{ctx}, Finish: func(error) {}})
	start := make(chan struct{})
	claims := make(chan bool, 64)
	for range 64 {
		go func() { <-start; claims <- owner.claimLine() }()
	}
	close(start)
	accepted := 0
	for range 64 {
		if <-claims {
			accepted++
		}
	}
	if accepted != 1 || owner.claimLine() {
		t.Fatal("reused line", accepted)
	}
	cancel()
	if New(Config{Line: readerLine{ctx}, Finish: func(error) {}}).claimLine() {
		t.Fatal("retired line")
	}
}
