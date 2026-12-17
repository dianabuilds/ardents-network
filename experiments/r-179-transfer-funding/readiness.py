"""R-179. One side, 32 MiB. Compare request times, obligations and delivery."""
from collections import deque
from dataclasses import dataclass
from windows import BLOCK, F, FLOOR, m, schedule, trace


def tick(offset, size, pause):
    return offset * (480 if pause else 600) // size + 120 * (pause and offset >= size // 2)


def early(size, streams):
    events = []
    for i in range(streams + 2):
        width = 1 if i < 2 else streams
        paid = F
        for offset in range(0, size // width, BLOCK):
            if paid < F // 2:
                events.append((tick(offset * width, size, False), F))
                paid += F  # Request oracle only, instantaneous success.
            paid -= min(BLOCK, size // width - offset)
            assert paid >= FLOOR
    return sorted(events)


@dataclass
class Account:
    paid: int
    pending: bool = False
    grants: int = 0


def simulate(n, warm, pause=False, batch=32, delay=1, refuse=False):
    # Two shared parents and n leaves. Round-robin frame order, no bypass
    # of a blocked frame or catch-up bursts. Time continues for the issuer.
    size = m.SIZE * 105 // 100
    accounts = [Account(F * warm) for _ in range(n + 2)]
    queue = deque()
    if not warm:
        queue.extend(range(n + 2))
        for a in accounts:
            a.pending = True
    busy = []
    forward = control = 320  # tenths
    first = {} if warm else {"request": 0}
    issued = batches = offset = stalls = 0
    for now in range(600):
        if now:
            forward, control = min(320, forward + 4), min(320, control + 5)
        if busy and busy[0] == now:
            for i in busy[1]:
                a = accounts[i]
                assert a.pending and a.paid < F // 2
                a.paid += F
                a.pending = False
                a.grants += 1
            first.setdefault('reply', now)
            busy = []
        while offset < size and tick(offset, size, pause) + stalls <= now:
            lane = offset // BLOCK % n
            path = [accounts[i] for i in (0, 1, 2 + lane)]
            for i in (0, 1, 2 + lane):
                a = accounts[i]
                if a.paid < F // 2 and not a.pending:
                    first.setdefault('request', now)
                    a.pending = True
                    queue.append(i)
            amount = min(BLOCK, size - offset)
            if any(a.paid < amount + FLOOR for a in path):
                first.setdefault('blocked', now)
                if refuse:
                    first['refusal_observed'] = now
                stalls += 1
                break
            for a in path:
                a.paid -= amount
            offset += amount
        if queue and not busy:
            if refuse:
                first.setdefault('denied', now)
            elif forward >= 10 and control >= 40:
                count = min(len(queue), batch, forward // 10)
                busy = [now + delay, [queue.popleft() for _ in range(count)]]
                first.setdefault('issue', now)
                issued += count
                batches += 1
                forward -= count * 10
                control -= 40
            else:
                first.setdefault('quota_wait', now)
        assert len(queue) + (len(busy[1]) if busy else 0) == sum(a.pending for a in accounts)
        assert sum(a.paid for a in accounts) + 3 * offset == F * sum(warm + a.grants for a in accounts)
        assert issued <= 32 + now * 4 // 10 and batches * 4 <= 32 + now // 2
        if offset == size or 'refusal_observed' in first:
            break
    print(n, int(warm), int(pause), batch, first, 'delivered', offset,
          'issued', issued, 'Control', batches * 4, 'blocked_ticks', stalls)
    return offset, first


if __name__ == '__main__':
    if not __debug__:
        raise SystemExit('enable assertions')
    for n, expected in [(1, ('F@466', 'F@437')), (16, ('F@511', 'F@358')), (64, ('ok', 'F@205'))]:
        for overhead in (0, 5):
            size = m.SIZE * (100 + overhead) // 100
            needs = trace(size, n, True, '32/32')[0]
            requests = early(size, n)
            pair = tuple(schedule(x, cost=4, target=4)[0] for x in (needs, requests))
            print(n, overhead, len(needs), len(requests), pair)
            if overhead:
                assert pair == expected
            if n == 64:
                t = 205 if overhead else 215
                assert pair == ('ok', 'F@' + str(t))
                assert sum(s == t for s, _ in requests) == 64
                if overhead:
                    assert sum(s <= t for s, _ in requests) == 128 > 32 + t * 4 // 10 == 114
        for warm in (False, True):
            for batch in (1, 32):
                _, events = simulate(n, warm, batch=batch)
                assert events['request'] == events['issue'] < events['reply']
                if not warm:
                    assert events['blocked'] == 0
            simulate(n, warm, pause=True)
        delivered, events = simulate(n, True, refuse=True)
        assert events['denied'] < events['refusal_observed'] and delivered == F - BLOCK
