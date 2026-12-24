"""R-179. Deterministic counterfactuals, one side only. No network or product imports."""
from collections import namedtuple
from dataclasses import dataclass

M = 1 << 20
F = 32 * M
END = 16 << 10
CHUNK = 64 << 10
SIZE = 3_000_000_000
Event = namedtuple('Event', 'due amount')


def clock(offset, shape):
    # Integer seconds immediately before the first byte of this chunk.
    if shape == 'pause':
        return offset // 6_250_000 + (120 if offset >= SIZE // 2 else 0)
    if shape == 'burst':
        return 60 * (offset // 300_000_000)
    return offset // 5_000_000


def channel(kind, width, warm, shape, unit, lease, reserve, ttl):
    # Homogeneous JOIN traces are replicated later. The two parents each
    # see the full payload. Time-only extension never adds bytes.
    cap = unit if kind == 'C' else F
    events = [] if warm else [Event(0, cap)]
    left, lost, expires = cap, 0, lease
    physical, windows, extensions, until = 0, 0, 0, 0
    for offset in range(0, SIZE, width * CHUNK):
        now = clock(offset, shape)
        amount = min(CHUNK, (SIZE - offset) // width)
        if kind == 'carry' and now >= expires - 1 and now < expires and left >= amount + END:
            extensions += 1
            expires = now + lease
        if kind in 'AB' and left < F // 2:
            debit = F if kind == 'A' else F - left
        elif kind in ('D', 'carry') and now >= expires - 1:
            debit = cap
        elif left < amount + END:
            debit = cap
        else:
            debit = 0
        if debit:
            if kind in ('A', 'D', 'carry'):
                lost += left
                left = 0
            events.append(Event(now, debit))
            left += debit
            expires = now + lease
        assert left >= amount + END
        if kind == 'C':
            if physical < amount or now >= until:
                # A joined, unused hold expires without changing paid volume.
                until = now + ttl
                physical = min(reserve, left - END)
                windows += 1
            assert amount <= physical <= left - END
            physical -= amount
        left -= amount
    assert sum(e.amount for e in events) + warm * cap == SIZE // width + lost + left
    return events, lost, left, windows, extensions


def trace(kind, n, warm, shape='steady', unit=8*M, lease=120, reserve=M, ttl=600):
    parent, join = [channel(kind, width, warm, shape, unit, lease, reserve, ttl)
                    for width in (1, n)]
    events = sorted(parent[0]*2 + join[0]*n, key=lambda e: e.due)
    return events, *(parent[i]*2 + join[i]*n for i in (1, 2, 3, 4))


def schedule(events, lead, price, batch=32, setup=(0, 0), target=1, audit=None):
    # Credit in sixtieths. Debit whole new rights at issue, even on loss.
    # Earlier issue first, packing only known demand in the lead horizon.
    f = (32 - setup[0]) * F * 60
    c = (32 - setup[1]) * 60
    i = grants = spent = peak = 0
    for now in range(600):
        if now:
            f = min(32*F*60, f + 24*F)
            c = min(32*60, c + 30)
        while i < len(events) and events[i].due <= now + lead:
            if c < price*60 or f < events[i].amount*60:
                break
            # Wait to amortize Control unless an event is due now.
            if target > 1 and events[i].due > now:
                group = events[i:i+target]
                if (len(group) < target or group[-1].due > now + lead or
                        sum(e.amount for e in group)*60 > f):
                    break
            c -= price*60
            grants += 1
            for _ in range(batch):
                if i == len(events) or events[i].due > now + lead or f < events[i].amount*60:
                    break
                f -= events[i].amount*60
                i += 1
        peak = max(peak, i - spent)
        while spent < i and events[spent].due <= now:
            spent += 1
        if audit is not None:
            audit[:] = [i, spent, peak, grants*price, now]
        if i < len(events) and events[i].due <= now:
            return now, i, grants, 'F' if f < events[i].amount*60 else 'C'
    assert i == len(events)
    return 600, i, grants, 'ok'


def report(events, lead, price, batch=32, setup=(0, 0), target=1):
    t, issued, grants, reason = schedule(events, lead, price, batch, setup, target)
    return f'{reason}@{t}/{issued}/{grants}'


@dataclass
class Local:
    # Only an oracle for proposed sequencing. One receiver and original
    # operation, no identifier sent to another role.
    signed: int = 0
    issued: int = 0
    marked: int = 0
    spent: int = 0
    installed: int = 0
    used: int = 0
    held: bool = False
    retired: bool = False

    def step(self, key, cost, cut, now=0):
        if self.retired or key != 1 or now >= 120:
            return False
        if self.marked:
            # Never send a marked token again. Only an installed local
            # result may answer a repeat of this exact renewal.
            return self.installed == cost
        for phase in ('signed', 'issued', 'marked', 'spent', 'installed'):
            if phase == 'spent':
                self.held = True
            old = getattr(self, phase)
            if old and old != cost:
                return False
            setattr(self, phase, cost)
            if phase == cut:
                return False
        return True

    def cancel(self):
        self.retired = True

    def join(self):
        assert self.retired
        self.held = False


def controls():
    for cost in (F, F//2 + CHUNK, 8*M):
        for phase in ('signed', 'issued', 'marked', 'spent', 'installed'):
            r = Local()
            assert not r.step(1, cost, phase)
            before = vars(r).copy()
            assert not r.step(1, cost+1, None) and not r.step(2, cost, None)
            assert vars(r) == before
            if phase == 'installed':
                r.used = CHUNK
            accepted = r.step(1, cost, None)
            if phase in ('marked', 'spent'):
                assert not accepted and vars(r) == before
            else:
                assert accepted
                assert r.installed == r.spent == r.marked == r.issued == r.signed == cost
            assert not r.step(1, cost, None, now=120)
            assert r.used == (CHUNK if phase == 'installed' else 0)
            for cancel_at in (None, phase):
                r = Local()
                if cancel_at:
                    r.step(1, cost, phase)
                before = vars(r).copy()
                r.cancel()
                assert not r.step(1, cost, None)
                assert vars(r) == dict(before, retired=True)
                r.join()
                assert not r.held and r.spent == before['spent']
    assert schedule([Event(0, F)], 0, 3, setup=(0, 32))[3] == 'C'
    assert schedule([Event(0, F)]*33, 0, 0)[1] == 32
    assert schedule([Event(0, F)]*11, 0, 3, batch=1)[1] == 10
    assert schedule([Event(0, F)]*11, 0, 4, batch=1)[1] == 8


if __name__ == '__main__':
    if not __debug__:
        raise SystemExit('assertions required')
    controls()
    print('shape option N warm spends F lostMiB leftMiB windows JIT free paid replay singles extraSetup wait8 waitReplay waitSetup')
    for shape in ('steady', 'burst', 'pause'):
        for kind in 'ABCD':
            for n in (1, 16, 64):
                for warm in (False, True):
                    events, lost, left, windows, _ = trace(kind, n, warm, shape)
                    print(shape, kind, n, int(warm), len(events),
                          round(sum(e.amount for e in events)/F, 4),
                          round(lost/M, 3), round(left/M, 3), windows,
                          report(events, 0, 0), report(events, 90, 0),
                          report(events, 90, 3), report(events, 90, 4),
                          report(events, 0, 3, 1), report(events, 90, 3, setup=(4, 7)),
                          report(events, 90, 3, target=8),
                          report(events, 90, 4, target=8),
                          report(events, 90, 3, setup=(4, 7), target=8))
    for n in (1, 16, 64):
        for kind in 'ABCD':
            for warm in (False, True):
                audit = []
                events = trace(kind, n, warm)[0]
                schedule(events, 90, 3, target=8, audit=audit)
                print('pipeline', kind, n, int(warm), *audit)
        for unit in (1, 2, 3, 4, 8, 32):
            events, _, _, windows, _ = trace('C', n, False, unit=unit*M)
            print('C-unit', n, unit, len(events), sum(e.amount for e in events)/F,
                  windows, report(events, 90, 0), report(events, 90, 3),
                  report(events, 90, 3, target=32), report(events, 90, 4, target=32))
        for life in (60, 120, 600):
            events = trace('D', n, False, lease=life)[0]
            carry = trace('carry', n, False, lease=life)
            print('D-life', n, life, len(events), len(carry[0]), carry[4],
                  report(carry[0], 90, 3, target=8))
        for reserve in (CHUNK, M, 4*M):
            print('C-window', n, reserve, trace('C', n, False, reserve=reserve)[3])
        for shape in ('steady', 'pause'):
            for ttl in (1, 5, 600):
                result = trace('C', n, False, shape, ttl=ttl)
                assert result[0] == trace('C', n, False, shape)[0]
                print('C-expiry', n, shape, ttl, result[3])
