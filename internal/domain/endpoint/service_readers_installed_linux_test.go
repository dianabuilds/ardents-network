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
	root                                                  string
	used, held                                            uint64
	capacity                                              uint64
	refused, admitted, denied                             atomic.Int32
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

func runReaderGroup(t *testing.T, capacity uint64, provider bool, exchange func(*testing.T, *readerGroup)) {
	g := &readerGroup{capacity: capacity, abort: make(chan struct{}), slots: make(chan struct{}, 4), ready: make(chan struct{}), start: make(chan struct{}), connected: make(chan struct{})}
	if provider {
		g.root = g.guestBudget(t)
	}
	t.Cleanup(func() {
		if provider {
			g.inspectProvider(t)
			fmt.Printf("SERVICE used=%d held=%d\n", g.used, g.held)
		}
		fmt.Printf("SERVICE capacity=%d refused=%d admitted=%d denied=%d\n", g.capacity, g.refused.Load(), g.admitted.Load(), g.denied.Load())
		fmt.Printf("SERVICE bounded=%d\n", g.bounded.Load())
		fmt.Printf("SERVICE prepared=%d published=%d authenticated=%d delivered=%d joined=%d\n", g.prepared.Load(), g.published.Load(), g.authenticated.Load(), g.delivered.Load(), g.joined.Load())
		if g.joined.Load() != readerCount || g.admitted.Load() != 2*readerCount || g.denied.Load() != 0 || g.refused.Load() != 0 {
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
