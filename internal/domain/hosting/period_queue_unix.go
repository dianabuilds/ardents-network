//go:build linux || darwin

package hosting

import (
	"container/list"
	"context"
	"os"
	"sync"

	"time"
)

// Each handle keeps its own gate until the caller receives its result.
// A queue only schedules contenders. Only flock grants journal access.
type periodKey struct{ device, inode uint64 }
type periodQueue struct{ pending list.List }
type periodWaiter struct {
	turn    chan struct{}
	request *periodRequest
}

var periodQueues = struct {
	sync.Mutex
	active map[periodKey]*periodQueue
}{active: make(map[periodKey]*periodQueue)}

func acquireTransactionLease(ctx context.Context, root *os.Root) (*hostingLease, error) {
	return queuePeriod(ctx, root, nil)
}

func queuePeriod(ctx context.Context, root *os.Root, request *periodRequest) (*hostingLease, error) {
	wait, cancel := context.WithTimeoutCause(ctx, time.Second, errLeaseWait)
	defer cancel()
	key, err := leaseDirectory(root)
	if err != nil {
		return nil, err
	}
	w := &periodWaiter{turn: make(chan struct{}), request: request}
	if request != nil {
		request.wait = wait
	}
	periodQueues.Lock()
	q := periodQueues.active[key]
	if q == nil {
		q = &periodQueue{}
		periodQueues.active[key] = q
		close(w.turn)
	}
	entry := q.pending.PushBack(w)
	periodQueues.Unlock()

	// The head keeps its place until the kernel lock is closed. Followers
	// claimed under the same mutex must join the write even on cancellation.
	leave := func() {
		periodQueues.Lock()
		q.pending.Remove(entry)
		if next := q.pending.Front(); next != nil {
			close(next.Value.(*periodWaiter).turn)
		} else {
			delete(periodQueues.active, key)
		}
		periodQueues.Unlock()
	}
	var done <-chan struct{}
	if request != nil {
		done = request.done
	}
	select {
	case <-done:
		return nil, nil
	case <-w.turn:
	case <-wait.Done():
		periodQueues.Lock()
		claimed := request != nil && request.claimed
		head := entry == q.pending.Front()
		if !claimed && !head {
			q.pending.Remove(entry)
		}
		periodQueues.Unlock()
		if claimed {
			<-done
			return nil, nil
		}
		if head {
			leave()
		}
		if context.Cause(wait) == errLeaseWait {
			return nil, errLeaseWait
		}
		return nil, wait.Err()
	}
	lease, err := acquireHostingLease(wait, root)
	if err != nil {
		leave()
		return nil, err
	}
	lease.leave = leave
	if request != nil {
		periodQueues.Lock()
		for len(request.followers) < maxPeriodGroup-1 && entry.Next() != nil {
			next := entry.Next()
			other := next.Value.(*periodWaiter).request
			if other == nil || other.wait.Err() != nil {
				break
			}
			other.claimed = true
			q.pending.Remove(next)
			request.followers = append(request.followers, other)
		}
		periodQueues.Unlock()
	}
	return lease, nil
}
