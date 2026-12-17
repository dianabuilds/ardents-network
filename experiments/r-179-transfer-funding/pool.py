"""R-179 discrete-event check of competing local physical work."""
from collections import deque

from windows import BLOCK, F, FLOOR, M, Receiver


def compete(width, window, ttl):
    # Eight MiB of work, independent completion reserves and one queued
    # frame per channel. All lanes pay up front. No shared spend balance.
    capacity = 8*M
    receivers = [Receiver(F, 1800) for _ in range(width)]
    ready = deque(range(width))
    active = {}
    peak = waits = 0
    for r in receivers:
        assert r.install(0, 1, 1)
    for now in range(1800):
        # Retire only physically joined borrowers. Lane zero stalls while
        # holding the original write. Cancellation cannot free it early.
        for i in list(active):
            r = receivers[i]
            if i == 0 and now < 8:
                assert not r.stop() and not r.joined
                continue
            r.joined = True
            if r.closed or now >= r.until or r.used == 2*M or r.held < BLOCK:
                del active[i]
                r.held = 0
                if r.closed or r.used == 2*M:
                    assert r.stop()
                else:
                    ready.append(i)
        while ready and (len(active)+1)*window <= capacity:
            i = ready.popleft()
            active[i] = receivers[i]
        waits += len(ready)
        assert len(active)*window <= capacity
        assert len(set(ready)) == len(ready) and not set(ready).intersection(active)
        peak = max(peak, len(active)*window)
        for r in active.values():
            if not r.closed:
                assert r.draw(now, BLOCK, window, ttl)
        if not active and not ready:
            break
    assert now < 1799
    for i,r in enumerate(receivers):
        assert r.used == (2*M if i else BLOCK)
        assert r.joined and r.closed and r.held == 0 and r.paid+r.used == F
    # The protected completion reserve is independent of the work pool.
    print(width, window, ttl, peak, width*FLOOR, width*BLOCK, waits, now)


if __name__ == '__main__':
    if not __debug__:
        raise RuntimeError('assertions required')
    for width in (1,16,64):
        for window in (BLOCK,M,4*M):
            for ttl in (1,5,600):
                compete(width,window,ttl)
