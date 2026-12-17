"""Finite shadow model of a single owner with exclusive pre-queue accounting."""
from dataclasses import dataclass, replace
from itertools import product
from collections import deque, Counter

# Two independent channels and unrelated traffic. Integer units deliberately
# differ. Only the oracle knows which deliveries have reached the meter.
COST = (3, 5, 2)
LIMIT, WATERMARK = 16, 2
END = 2  # independent termination reserve, never borrowed in this model
FUTURE, OWNED, SENT, COUNTED, UNUSED = range(5)

@dataclass(frozen=True)
class State:
    stages: tuple = (FUTURE,) * 3
    reserved: int = END + sum(COST[:2])
    submitted: int = 0
    seen: int = 0

    def free(self):
        if self.seen > self.submitted:
            raise ValueError('lost whole-interface coverage')
        return max(0, LIMIT - WATERMARK - self.reserved - self.submitted)

    def move(self, i, target, **changes):
        stages = list(self.stages)
        stages[i] = target
        return replace(self, stages=tuple(stages), **changes)

    def handoff(self, i):
        # One critical section. An exact duplicate has no send permission.
        if self.stages[i] != FUTURE:
            return self, False
        cost = COST[i]
        if i == 2 and cost > self.free():
            return self, False
        return self.move(i, OWNED, submitted=self.submitted + cost,
                         reserved=self.reserved - (cost if i != 2 else 0)), True

def check(s):
    # Oracle deliberately uses the independent stage history.
    future = sum(c for i,c in enumerate(COST[:2]) if s.stages[i] == FUTURE)
    measured = sum(c for i,c in enumerate(COST) if s.stages[i] == COUNTED)
    liability = sum(c for i,c in enumerate(COST) if s.stages[i] in (OWNED,SENT))
    assert s.seen == measured and s.reserved == END + future
    assert s.submitted == measured + liability
    assert s.free() == LIMIT - WATERMARK - END - future - measured - liability
    assert s.free() >= 0

def search():
    work = deque([State()])
    states = set()
    cuts = Counter()
    while work:
        s = work.popleft()
        if s in states:
            continue
        check(s)
        states.add(s)
        for i,stage in enumerate(s.stages):
            after, ok = s.handoff(i)
            if stage != FUTURE:
                assert not ok and after == s
            if stage == FUTURE:
                # Only before exposure, with the borrower already joined.
                work.append(s.move(i, UNUSED, reserved=s.reserved-(COST[i] if i != 2 else 0)))
                if not ok:
                    continue
                assert after.handoff(i) == (after,False)
                # Before commit no send can start. Ambiguity stops new work.
                # After commit a lost reply strands the debit. Reopen never
                # restores permission to send from a lost handle.
                for cut, durable, usable in [('before',s,True),('ambiguous',s,False),
                        ('ambiguous',after,False),('reply-lost',after,True)]:
                    check(durable)
                    grant = durable.free() if usable else 0
                    assert grant <= s.free()
                    if durable is after:
                        assert not durable.handoff(i)[1]
                    cuts[cut] += 1
                work.append(after)
            elif stage == OWNED:
                work.append(s.move(i,SENT))
            elif stage == SENT:
                nxt = s.move(i,COUNTED,seen=s.seen+COST[i])
                assert nxt.free() == s.free()
                work.append(nxt)
    assert len(states) == 125
    assert any(s.stages == (OWNED,COUNTED,COUNTED) for s in states)
    print('states', len(states), 'cuts', dict(cuts))

def falsify():
    # Failures of omitted custody, release-before-charge and double debit.
    violations = Counter()
    for a,b,request in product(range(1,17),range(1,17),range(1,33)):
        # A is covered by an advance debit. B bypasses it and appears
        # in the meter first. A may still arrive in full.
        budget = 32
        admissible = request + a + b <= budget
        if request + max(a,b) <= budget and not admissible:
            violations['uncovered external traffic'] += 1
        # Losing A at the gap between a refund and the next commit.
        if request + b <= budget and not admissible:
            violations['return then crash before debit'] += 1
        # If both had been charged in advance, B's arrival does not
        # reduce room again. Rejecting a safe request loses progress.
        if request + a + b + b > budget and admissible:
            violations['count measured again'] += 1
    assert len(violations) == 3 and min(violations.values()) > 0
    print('unsafe controls',dict(violations))

if __name__ == '__main__':
    search()
    falsify()
