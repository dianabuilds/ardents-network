"""Conditional group settlement. A receipt is an oracle, never a device reading."""
from dataclasses import dataclass, replace
from itertools import product


@dataclass(frozen=True)
class Journal:
    epoch: int
    sealed: int
    pending: int
    returned: int = 0
    measured: int = 0


@dataclass(frozen=True)
class Receipt:
    epoch: int
    certified: int
    measured: int


def commit(state, receipt, fault):
    # certified counts disjoint, fully covered closed units exactly once,
    # never a public offset, a peer response or a raw interface byte count.
    if (receipt.epoch != state.epoch or receipt.certified <= state.returned
            or receipt.certified > state.sealed or receipt.measured < state.measured):
        return state
    delta = receipt.certified - state.returned
    if delta > state.pending or fault == 'before':
        return state
    # One atomic durable replacement. Simulated reopen returns the committed
    # state even when the caller never received the reply.
    return replace(state, pending=state.pending-delta,
                   returned=receipt.certified, measured=receipt.measured)


def verify():
    cases = unsafe = 0
    # A and B have each sealed and physically joined a different portion.
    # Assume all remaining possible traffic is bounded by that portion.
    for a, b, foreign in product(range(1, 9), range(1, 9), range(9)):
        for seen_a, seen_b in product(range(a+1), range(b+1)):
            measured = seen_a + seen_b + foreign
            late = a + b - seen_a - seen_b
            unsafe += min(a+b, measured) > a+b-late
            original = Journal(1, a+b, a+b)
            # B may settle first. One prefix cannot pass a hole in A.
            through = seen_a if seen_a < a else a+seen_b
            for certified in (through, seen_a+seen_b):
                receipt = Receipt(1, certified, measured)
                for fault in ('before', 'after', 'success'):
                    reopened = commit(original, receipt, fault)
                    assert reopened.pending >= late
                    assert reopened == (original if fault == 'before' else
                                        Journal(1, a+b, a+b-certified, certified,
                                                measured if certified else 0))
                    state = commit(reopened, receipt, 'success')
                    assert state.pending + state.returned == a+b
                    for stale in (receipt, Receipt(0, a+b, measured),
                                  Receipt(1, a+b+1, measured), Receipt(1, 0, measured)):
                        assert commit(state, stale, 'success') == state
                    # Fresh measurement on admission also counts unrelated traffic.
                    work, terminal, watermark, limit = 3, 2, 1, 64
                    free = limit - measured - state.pending - work - terminal - watermark
                    assert free >= 0
                    assert measured + late + free + work + terminal + watermark <= limit
                    final = commit(state, Receipt(1, a+b, measured+late), 'success')
                    assert final.pending == 0 and final.returned == a+b
                    cases += 1
    print('reopen paths', cases, 'unsafe aggregate observations', unsafe)
    assert unsafe > 0


def stalled(width):
    # One 32 MiB portion per participant per round. One delayed first
    # confirmation, all others certified. No paid volume is pooled.
    size = 32
    count = width * 64
    aggregate = Journal(1, count*size, count*size)
    assert commit(aggregate, Receipt(1, 0, (count-1)*size), 'success') == aggregate
    # Under the same total pending cap (width portions), compare progress
    # with the first confirmation missing. The entire prefix is stalled.
    shared = Journal(1, 0, 0)
    shared_issued = 0
    for _ in range(count):
        if shared.pending + size > width * size:
            break
        shared_issued += 1
        shared = replace(shared, sealed=shared.sealed+size, pending=shared.pending+size)
        shared = commit(shared, Receipt(1, 0, shared.sealed-size), 'success')
    assert shared_issued == width
    # A local meter can instead count each completed, confirmed unit
    # exactly once in *completion* order. Withhold the same first item.
    # The delayed participant still has a private pending limit.
    pool = Journal(1, 0, 0)
    other = 0
    for turn in range(64):
        for i in range(width):
            if i == 0 and turn:
                continue
            assert pool.pending + size <= width * size
            pool = replace(pool, sealed=pool.sealed+size, pending=pool.pending+size)
            if i:
                other += 1
                receipt = Receipt(1, other*size, other*size)
                pool = commit(pool, receipt, 'success')
                assert commit(pool, receipt, 'success') == pool
    assert pool.pending == size
    assert commit(pool, Receipt(1, pool.sealed, pool.sealed), 'success').pending == 0
    # Each original owner has an independent cumulative receipt floor.
    # Bound unconfirmed work to one portion per owner by stopping only
    # the affected owner. This is a sensitivity probe, not a chosen size.
    active = [Journal(i+1, 0, 0) for i in range(width)]
    issued = 0
    for _ in range(64):
        for i, s in enumerate(active):
            if s.pending:
                continue
            issued += 1
            s = replace(s, sealed=s.sealed+size, pending=size)
            if i:
                s = commit(s, Receipt(s.epoch, s.sealed, s.sealed), 'success')
            active[i] = s
    assert issued == 1 + 64*(width-1) == other + 1
    assert sum(s.pending for s in active) == size
    print(width, 'uncapped shared prefix pending MiB', aggregate.pending,
          'capped shared other turns', shared_issued-1, 'completion order and isolated other turns', other, 'isolated pending MiB', size)


if __name__ == '__main__':
    if not __debug__:
        raise SystemExit('assertions required')
    verify()
    for width in (1, 16, 64):
        stalled(width)
