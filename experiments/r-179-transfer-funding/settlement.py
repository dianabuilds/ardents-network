"""R-179 conditional upper bound, no product imports or live traffic."""
from itertools import product
from pathlib import Path
import json
import subprocess
import sys
import tempfile

RIGHT = 32 << 20


def check(condition):
    if not condition:
        raise ValueError("coverage invariant failed")


def commit(previous, seq, closed, tail, joined, result):
    # One ordered local stream of absolute cumulative values per holder.
    # previous is the durable state as read on open, no blind retry.
    seen, returned = previous
    if not joined or seq != seen + 1 or result == "before":
        return previous
    check(0 <= tail <= closed)
    return seq, max(returned, closed - tail)


def finite():
    count = unsafe = 0
    for size in range(1, 9):
        for visible, foreign in product(range(size + 1), repeat=2):
            late = size - visible
            apparent = visible + foreign
            unsafe += min(size, apparent) > visible
            for bound in range(late, size + 1):
                for joined, result in product((False, True), ("before", "after", "ack")):
                    count += 1
                    state = commit((0, 0), 1, size, bound, joined, result)
                    # A missing ACK forces durable reopen before another action.
                    if result == "before" or not joined:
                        check(state == (0, 0))
                    else:
                        check(commit(state, 1, size, 0, True, "ack") == state)
                        check(commit(state, 3, size, 0, True, "ack") == state)
                    returned = state[1]
                    check(returned <= visible)
                    unused = 3
                    terminal = 2
                    held = size + unused + terminal - returned
                    check(held >= late + unused + terminal)
                    # Admit a competitor exactly to a one-unit watermark.
                    limit = 4 * size + unused + terminal + 1
                    competitor = limit - apparent - held - 1
                    check(competitor >= 0)
                    check(apparent + competitor + late + unused + terminal + 1 <= limit)
    print("conditional states", count, "unsafe aggregate cases", unsafe)


def repeated():
    for width in (1, 16, 64):
        for tail in (None, RIGHT, 0):
            state = (0, 0)
            peak = 0
            for seq in range(1, 65):
                closed = seq * RIGHT
                # Exactly one right remains available after each step.
                held = closed + RIGHT - state[1]
                peak = max(peak, held)
                check(commit(state, seq, closed, 0, False, "ack") == state)
                state = commit(state, seq, closed, closed if tail is None else tail, True, "ack")
                check(closed + RIGHT - state[1] >= RIGHT)
            end = 65 * RIGHT - state[1]
            print(width, "late bound", tail, "peak MiB", (width * peak) >> 20,
                  "end MiB", (width * end) >> 20)


def owner(root, competition=False):
    probe, test = ("competition", "TestFundingHolds") if competition else ("settlement", "TestSettlementAmbiguity")
    root = Path(root).resolve()
    if subprocess.check_output(["git", "status", "--porcelain"], cwd=root):
        raise ValueError("use a clean candidate checkout")
    print(subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip(), flush=True)
    with tempfile.TemporaryDirectory() as temp:
        overlay = Path(temp) / "overlay.json"
        name = root / "internal/domain/hosting/settlement_probe_test.go"
        src = Path(__file__).resolve().with_name(probe + "_test.go.in")
        overlay.write_text(json.dumps({"Replace": {str(name): str(src)}}))
        result = subprocess.run(["go", "test", "-race", "-count=1", "-v", "-overlay=" + str(overlay),
                                 "-run", "^" + test + "$", "./internal/domain/hosting"],
                                cwd=root, stdout=subprocess.PIPE, text=True)
        print(result.stdout)
        result.check_returncode()
        check("--- PASS: " + test + " (" in result.stdout)


if __name__ == "__main__":
    finite()
    repeated()
    if len(sys.argv) == 3 and sys.argv[2] == "competition":
        owner(sys.argv[1], True)
    elif len(sys.argv) == 2:
        owner(sys.argv[1])
