//go:build linux && document_worker_installed

package endpoint_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

const readerCount = 64

type readerGroup struct {
	bounded                                               atomic.Int32
	abort                                                 chan struct{}
	once                                                  sync.Once
	setup                                                 sync.Mutex
	slots                                                 chan struct{}
	ready, start, connected                               chan struct{}
	prepared, published, authenticated, delivered, joined atomic.Int32
}

func (g *readerGroup) await(t *testing.T, ctx context.Context, count *atomic.Int32, done chan struct{}) {
	t.Helper()
	if count.Add(1) == readerCount {
		close(done)
	}
	select {
	case <-done:
	case <-g.abort:
		t.Fatal("Service cohort aborted")
	case <-ctx.Done():
		t.Fatal("incomplete Service cohort", count.Load(), ctx.Err())
	}
}

func runReaderGroup(t *testing.T, exchange func(*testing.T, *readerGroup)) {
	g := &readerGroup{abort: make(chan struct{}), slots: make(chan struct{}, 4), ready: make(chan struct{}), start: make(chan struct{}), connected: make(chan struct{})}
	t.Cleanup(func() {
		fmt.Printf("SERVICE bounded=%d\n", g.bounded.Load())
		fmt.Printf("SERVICE prepared=%d published=%d authenticated=%d delivered=%d joined=%d\n", g.prepared.Load(), g.published.Load(), g.authenticated.Load(), g.delivered.Load(), g.joined.Load())
		if g.joined.Load() != readerCount {
			t.Error("incomplete Service group")
		}
	})
	for i := range readerCount {
		t.Run(fmt.Sprintf("pair%d", i), func(t *testing.T) {
			t.Parallel()
			t.Cleanup(func() {
				if !t.Failed() {
					g.joined.Add(1)
				}
			})
			defer func() {
				if t.Failed() && g.published.Load() < readerCount {
					g.once.Do(func() { close(g.abort) })
				}
			}()
			exchange(t, g)
		})
	}
}
