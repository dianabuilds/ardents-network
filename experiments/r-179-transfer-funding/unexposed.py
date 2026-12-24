"""R-179: explore interleavings of one staged addition and one competitor."""
from collections import deque
from typing import NamedTuple


class State(NamedTuple):
    stage: str = "pending"
    held: int = 1
    exposed: bool = False
    competing: int = 0
    measured: int = 0
    joined: bool = False


def edges(s, broken):
    # One unit is the new right. All old exposure, termination, and the
    # watermark have already been deducted. Only one more unit can fit.
    if s.measured == 0:
        yield "external", s._replace(measured=1)
    if s.stage != "lost":
        yield "restart", s._replace(stage="lost")
    if not s.competing and s.measured + s.held == 0:
        yield "acquire", s._replace(competing=1)
    if s.stage == "pending":
        yield "select", s._replace(stage="active", exposed=True)
        yield "cancel", s._replace(stage="stopping")
        if broken == "early":
            yield "premature return", s._replace(held=0)
    if s.stage == "stopping":
        # A delayed cancellation may still lose the race to selection.
        yield "late selection", s._replace(stage="active", exposed=True)
        yield "join", s._replace(stage="unused", joined=True)
    if s.stage == "active":
        yield "lost response", s._replace(stage="retained", joined=True)
        if broken == "lost":
            yield "refund", s._replace(stage="returned", held=0, joined=True)
    if s.stage == "unused":
        yield "failure before mutation", s._replace(stage="retained")
        yield "commit", s._replace(stage="returned", held=s.held-1)
        yield "lost commit reply", s._replace(stage="lost", held=s.held-1)
    if s.stage == "returned" and broken == "repeat":
        yield "return twice", s._replace(held=s.held-1)


def explore(broken):
    paths = {State(): ()}
    queue = deque(paths)
    while queue:
        s = queue.popleft()
        if s.held < int(s.exposed) or s.held + s.competing > 1:
            return paths[s]
        if not broken and s.held == 0 and not s.joined:
            raise ValueError("unjoined")
        for name, nxt in edges(s, broken):
            if nxt.measured < s.measured:
                raise ValueError("measurement decreased")
            if nxt not in paths:
                paths[nxt] = paths[s] + (name,)
                queue.append(nxt)
    if broken or not any(s.stage == "returned" and s.competing for s in paths):
        raise ValueError("missing control")
    print("reachable", len(paths))
    return ()


if __name__ == "__main__":
    explore("")
    for fault in ("early", "lost", "repeat"):
        print(fault, explore(fault))
