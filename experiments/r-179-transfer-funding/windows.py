"""R-179. One side, independent channels, deterministic integer time."""
from collections import deque
from dataclasses import dataclass, field
from itertools import product

import model as m

M, F, BLOCK, FLOOR = m.M, m.F, m.CHUNK, m.END


@dataclass
class Receiver:
    unit: int
    end: int
    paid: int = 0
    used: int = 0
    lost: int = 0
    held: int = 0
    until: int = 0
    turns: int = 0
    joined: bool = True
    closed: bool = False
    sequence: int = 0
    receipt: tuple = ()
    # Simulated finite, receiver-local replay journal. Kept across reopen.
    # Synthetic rights are already bound to this receiver, unit and cohort.
    spent: set = field(default_factory=set)
    maximum: int = 65536

    def install(self, now, sequence, right, replace=False):
        if self.closed or now >= min(self.end, 1920):
            return False
        if sequence == self.sequence:
            return self.receipt == (sequence, right, replace)
        if sequence != self.sequence + 1 or self.paid > self.unit:
            return False
        if right in self.spent or len(self.spent) >= self.maximum:
            return False
        self.spent.add(right)
        if replace:
            self.lost += self.paid
            self.paid = 0
        self.paid += self.unit
        self.sequence = sequence
        self.receipt = (sequence, right, replace)
        return True

    def renew_time(self, now, end, authority_end):
        if self.closed or not now < self.end < end <= authority_end:
            return False
        self.end = end
        return True

    def draw(self, now, amount, window, ttl):
        if (self.closed or not self.joined or now >= self.end or
                not 0 < amount <= min(BLOCK, window, self.paid - FLOOR)):
            return False
        if now >= self.until or amount > self.held:
            self.held = min(window, self.paid - FLOOR)
            self.until = min(now + ttl, self.end)
            self.turns += 1
        self.held -= amount
        self.joined = False
        self.used += amount
        self.paid -= amount
        return True

    def stop(self):
        self.closed = True
        if self.joined:
            self.held = 0
        return self.joined


def trace(size, streams, warm, policy, pause=False, window=M, ttl=5):
    events, lost, left, turns, opening = [], 0, 0, 0, 0
    assert size % streams == 0
    for index in range(streams + 2):
        width = 1 if index < 2 else streams
        unit = (8 if policy == '8/8' or policy == '32/8' and index >= 2 else 32) * M
        r = Receiver(unit, 1800)
        opening += unit
        for offset in range(0, size // width, BLOCK):
            now = offset * width * (480 if pause else 600) // size
            if pause and offset * width >= size // 2:
                now += 120
            amount = min(BLOCK, size // width - offset)
            need = r.paid < (F // 2 if policy == 'reset' else amount + FLOOR)
            if need:
                if not warm or r.sequence:
                    events.append((now, unit))
                seq = r.sequence + 1
                assert r.install(now, seq, seq, policy == 'reset')
            assert r.draw(now, amount, window, ttl)
            r.joined = True
        assert r.stop() and r.held == 0
        assert r.sequence * unit == r.used + r.paid + r.lost
        lost += r.lost
        left += r.paid
        turns += r.turns
    assert sum(x for _, x in events) + warm * opening == size * 3 + left + lost
    return sorted(events), lost, left, turns


def schedule(events, cost=3, delay=0, lead=90, counted=False, target=8, batch=32, setup=(0, 0), audit=None):
    # Separate queues for denominations. Reserve signer credit at request.
    # Serial paid grants, homogeneous batches, 120 s Permission. A token
    # issued on completion is presented by its deadline within this cohort.
    queues = {u: deque(e for e in events if e[1] == u) for u in (F, 8*M)}
    f, c, busy, issued, batches = 32*F*10, 320, 0, 0, 0
    f -= setup[0]*10*F
    c -= setup[1]*10
    assert 1 <= batch <= 32
    assert 0 <= lead <= 90 and 0 <= delay < 120
    for now in range(600):
        if now:
            f, c = min(320*F, f+4*F), min(320, c+5)
        while True:
            heads = [(q[0][0], u) for u, q in queues.items() if q]
            if not heads:
                return 'ok', issued, batches, batches*cost
            due, unit = min(heads)
            price = 10*(F if counted else unit)
            first = max(now, busy) + delay
            if first > due:
                return 'time@'+str(due), issued, batches, batches*cost
            if busy > now:
                break
            q = queues[unit]
            limit = min(batch, len(q), f//price)
            n = sum(q[i][0] <= now+lead for i in range(limit))
            if not n or c < 10*cost:
                if first == due:
                    return ('F' if not n else 'C')+'@'+str(due), issued, batches, batches*cost
                break
            if n < target and first < due:
                break
            if audit is not None:
                assert unit == F
                audit.append((now, cost, n))
            f -= n*price
            c -= 10*cost
            busy = first
            batches += 1
            issued += n
            for _ in range(n):
                deadline, denomination = q.popleft()
                assert denomination == unit and busy <= deadline < 1920
    assert not any(queues.values())
    return 'ok', issued, batches, batches*cost


def failures():
    r = Receiver(F, 120, maximum=2)
    assert r.install(0, 1, 70)
    assert r.draw(0, BLOCK, M, 5)
    assert not r.draw(1, BLOCK, M, 5)
    assert r.renew_time(119, 240, 240)
    assert not r.renew_time(120, 241, 240)
    assert r.paid == F-BLOCK and r.turns == 1
    r.joined = True
    assert r.draw(121, BLOCK, M, 5) and r.turns == 2
    r.joined = True
    assert not r.install(122, 2, 70)
    assert r.install(122, 2, 71)
    assert r.install(123, 2, 71) and r.paid == 2*F-2*BLOCK
    assert not r.install(123, 2, 72) and not r.install(123, 1, 70)
    assert not r.install(123, 3, 72)
    assert r.draw(239, BLOCK, M, 5)
    assert not r.stop() and r.held
    r.joined = True
    assert r.stop() and not r.held and not r.draw(239, BLOCK, M, 5)
    # Reopen a fresh channel, loss of volatile balances cannot revive spend.
    other = Receiver(F, 300, spent=r.spent.copy(), maximum=2)
    assert not other.install(240, 1, 70)
    assert not other.install(240, 1, 72) and other.paid == 0
    fresh = Receiver(F, 120)
    assert not fresh.install(120, 1, 1) and not fresh.spent
    assert not fresh.renew_time(120, 240, 240)
    assert not Receiver(F, 2000).install(1920, 1, 1)


def checks():
    if not __debug__:
        raise RuntimeError('assertions required')
    failures()
    assert schedule([(0, F)]*33)[0] == 'F@0'
    assert schedule([(0, F), (0, 8*M)])[2] == 2
    assert schedule([(0, 8*M)]*64, counted=True)[0] == 'F@0'
    assert schedule([(0, F)], delay=1)[0] == 'time@0'
    for n, warm, policy in product((1,16,64), (False,True), ('reset','32/32','8/8')):
        events, burnt, left, _ = trace(m.SIZE,n,warm,policy)
        seq, old, balance = m.trace('A' if policy == 'reset' else 'C',n,warm,
                                    unit=8*M if policy == '8/8' else F)[:3]
        assert (events,burnt,left) == (sorted(seq),old,balance)


def signer_plan():
    # Hypothetical warmed case. Grant acceptance is necessary but cannot
    # demonstrate the preparation, spending or delivery of this stock.
    plan = []
    e = trace(3150000000, 64, True, '32/32')[0]
    assert schedule(e, cost=4, target=4, audit=plan) == ('ok', 250, 51, 204)
    assert schedule(e, target=4, setup=(4, 7))[0] == 'F@409'
    assert schedule(e, target=8)[0] == 'F@408'
    assert schedule(trace(3300000000, 64, True, '32/32')[0], target=4)[0] == 'F@389'
    return plan


if __name__ == '__main__':
    checks()
    signer_plan()
    print('streams warm extra pause policy rights lostMiB finalMiB turns standard replay delay1 count singles greedy setup wait4 wait4Replay wait4Setup')
    for n,warm,extra,pause,policy in product((1,16,64),(0,1),(0,5),(0,1),
                                            ('reset','32/32','8/8','32/8')):
        events,burnt,left,turns = trace(m.SIZE*(100+extra)//100,n,warm,policy,pause)
        results = [schedule(events,**opts) for opts in
                   ({},{'cost':4},{'delay':1},{'counted':True},{'lead':0,'target':1,'batch':1},
                    {'target':1},{'setup':(4,7)},{'target':4},
                    {'target':4,'cost':4},{'target':4,'setup':(4,7)})]
        print(n,warm,extra,pause,policy,len(events),round(burnt/M,3),round(left/M,3),turns,
              *('/'.join(map(str,row)) for row in results))
