"""Align only the disposable peer before either Endpoint exists."""
import os
import subprocess
import time

peer = """import time, sys
for line in sys.stdin:
    correction = int(line)
    if correction:
        time.clock_settime_ns(time.CLOCK_REALTIME, time.time_ns() + correction)
    print(time.time_ns(), flush=True)
"""
with subprocess.Popen(["ssh", "-i", "access", "-o", "BatchMode=yes",
                       os.environ["ARDENTS_XH_PUBLISHER_SSH"], "python3 -u -c '" + peer + "'"],
                      stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as channel:
    def sample(correction=0):
        start = time.time_ns()
        print(correction, file=channel.stdin, flush=True)
        observed = int(channel.stdout.readline())
        end = time.time_ns()
        return end - start, observed - (start + end) // 2

    _, delta = min(sample() for _ in range(16))
    sample(-delta)
    delay, delta = min(sample() for _ in range(16))
    channel.stdin.close()
    if channel.wait(timeout=10) or abs(delta) + delay >= 50_000_000:
        raise RuntimeError("guest clocks not aligned")
