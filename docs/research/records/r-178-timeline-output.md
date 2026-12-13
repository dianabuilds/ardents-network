---
id: R-178
title: Can Timeline keep one output helper across events?
status: rejected
owner: Codex
started: 2026-12-13
reviewed: 2026-12-13
---

# R-178 — Can Timeline keep one output helper across events?

## Decision this unlocks

Decide whether to pursue reuse on one blocking stdout pipe during one
`ardents-next diagnostics timeline` invocation.

## Current contract

[Synthetic local diagnostics](../../development/local-diagnostics.md) exercise
the [local diagnostics boundary](../../security/threat-model.md#local-diagnostics)
within [current scope](../../product/scope.md). Only projected rows go to the
selected sink. A slow or closed reader must not leave an unowned writer.
The [domain map](../../development/domain-map.md) and
[package map](../../development/package-map.md) give commandoutput physical
termination and leave the sink with its caller. No other command, release
claim or [platform commitment](../../adr/0129-require-platform-portability.md)
changes here.

## Hypotheses

- **H1** — A single child reduces repeated startup and preserves every
  observable write and termination boundary.
- **H2** — Acknowledging each frame and joining at Close saves work but
  changes which failures the next event can observe.
- **H0** — Reuse offers no useful repeated-event saving.

## Evaluation criteria

Reject the performance case unless median complete command wall and total
CPU both fall for 16 events versus the same blocking pipe. Report one event
separately and price idle retention. Reject equivalence on any byte, order,
error, cancellation, lease or join difference. In particular a success before
verified child exit fails even if Close later detects failure. Require the
first row before sending more input, a fresh write budget after an idle gap,
no replay or further admission on known uncertainty, and physical retirement
on cancellation or owner loss. No batching or shared pool.

## Evidence plan

### Primary sources

**Sourced fact** — Read 2026-12-13 at
[038d7d986](https://github.com/dianabuilds/ardents-network/commit/038d7d9865f94be5f16cc0ae501a942f72dc8f5c).
[T37](https://github.com/dianabuilds/ardents-network/issues/1331#issuecomment-7673638272)
counted 16 launches for 16 pipe writes (381.78 ms). Its Custody coalescing
changed cancellation and partial output. Here each event keeps its own call.

- [Timeline](../../../cmd/ardents-next/diagnostic_timeline.go) passes a Writer to
  [Project](../../../internal/diagnostics/timeline/project.go). The scanner can
  read ahead but the next record is processed only after Write succeeds.
  One measurement record can yield several rows in that call.
- [Writer](../../../internal/host/commandoutput/writer.go) reports zero on error
  even when bytes escaped. A canceled Final has one 100 ms grace period.
  [Unix](../../../internal/host/commandoutput/write_unix.go) gives each write
  one second within the parent deadline. Regular CLI files go direct. Sockets
  and nonblocking pipes avoid the child. A blocking pipe uses a duplicate
  without changing borrowed flags. [Windows](../../../internal/host/commandoutput/process_windows.go)
  has different handle placement.
- [Exchange](../../../internal/host/commandoutput/process.go) requires exactly
  four little-endian errno bytes, EOF and successful Wait before accepting the
  result. A fifth byte fails. After the declared payload, the child's stdin
  watcher treats a byte or EOF as lease loss. It cannot also read another frame.
  [Unix startup](../../../internal/host/commandoutput/process_unix.go) isolates
  the signal group and uses fd 3 for output.
- [T34 exchange tests](../../../internal/host/commandoutput/exchange_test.go)
  cover canceled launch, blocked feed, cancellation after status, lengths
  0–5, failed exit after zero status, errno, terminal read, pipe closure and
  original process retirement. [Budgets](../../../internal/host/commandoutput/write_budget_test.go)
  include cancellation and timeout after progress. The
  [command test](../../../tests/e2e/service/command_output_test.go) exercises
  both binaries, malformed sizes, short bodies, slow and broken sinks,
  broken status and owner loss before, during and after feed.

### Experiment

macOS arm64, Go 1.27.5, Python 3.12.13, one host. Reproduce the decisive
control without implementing reuse by running the following from the revision
above with the registered toolchain.

```sh
go test -count=1 ./internal/host/commandoutput ./internal/diagnostics/timeline
go test -count=1 ./tests/e2e/service -run '^TestCommandOutputHelper$'
go test -count=1 ./internal/host/commandoutput -run '^TestOutputExchangeJoinsOriginalProcess$/^failed-exit$'
```

Reconstruction recipe for the disposable model. Build the command twice
with `go build -trimpath -buildvcs=false -ldflags=-w -o "$binary" ./cmd/ardents-next`.
For the second build add `-overlay="$overlay"` mapping only process.go and
diagnostic_timeline.go to external copies. Use only a blocking stdout pipe.

1. Construct one serial writer before Project. Start the same executable on
   first Write after checking context. Use the Unix launch attributes with
   stdout of the parent as target and append a third pipe's read end as fd 4.
   Its watcher exits 2 on owner loss independently of stdin. Keep the write
   end through Wait. Use a separate experimental child argument.
2. Under a fresh one-second context send two little-endian uint32 values
   (sequence starting at 1, body length), then the exact bytes. Have the
   child check sequence, read the declared payload and use outputHelperFiles.
   Reply with sequence and errno in the same widths. Read exactly eight
   bytes before returning. Never pipeline. A failed exchange poisons the
   writer. Kill on cancellation, join the exchange, Wait and close pipes.
3. Always Close after Project, before Final. Use the next sequence with zero
   length to request exit, check reply EOF and Wait under normal completion.
   Keep the first error. This models a different success boundary and leaves
   the existing child entry point untouched.

For each size run one warm-up per variant then 12 pairs alternating order.
Time Python subprocess.run through exit and capture with monotonic time,
empty environment, input and both outputs piped. Take user plus system
deltas of RUSAGE_CHILDREN around that call in a serial driver. Send a blank
line, `{"schema":"unknown"}`, then LF-terminated records like
`{"schema":"ardents-source-event-v1","kind":"source-ready","at":"2026-09-25T12:30:00Z"}`
with seconds 00 for one event or 00 through 15 for sixteen. Check exit 0, empty stderr and
every 58-byte row against the timestamp followed by tab-separated event,
source, three hyphen fields, source-ready, a hyphen and two double quotes,
then LF.

### Failure scenarios

Pre-cancel, block after progress, lose the owner, truncate status, fail
after positive status and try a subsequent request.

## Findings

**Measurement** — All three baseline test selections passed. Full CLI
medians in milliseconds, with wall range. CPU covers the command and waited
descendants as reported to the driver. No allocation or peak-memory claim.

| Events | Writer | Wall | Wall range | CPU |
|---:|---|---:|---:|---:|
| 1 | Current | 44.36 | 41.62–210.02 | 14.16 |
| 1 | Model | 44.69 | 42.08–47.46 | 13.95 |
| 16 | Current | 387.33 | 365.63–540.39 | 123.35 |
| 16 | Model | 47.03 | 42.58–100.02 | 15.15 |

**Measurement** — Five interactive invocations each, unbuffered pipes.
Send one event, read its exact row with stdin open, wait 120 ms, sample
children with pgrep, RSS and CPU time with ps and numeric FDs with lsof.
Repeat resource samples after 1.2 s, then send the next event, read its row
and close input. All exited 0. Median write-to-row times including startup
for the first row were 45.28 and 52.89 ms respectively. The next row took
26.62 and 0.24 ms. No displayed CPU time changed across idle samples
(0.01 s resolution). The gap exceeded one write budget.

| Idle process | Median RSS KiB | Numeric FDs |
|---|---:|---:|
| Current parent, no child | 17904 | 6 |
| Model parent | 17824 | 9 |
| Model child | 17456 | 6 |

RSS includes shared pages. These samples cannot price unique physical memory
or prove zero idle CPU.

**Measurement** — Faults in a disposable overlaid commandoutput test using
the package TestMain and blocking pipe. Attempt another Write after each
terminal path and require io.ErrClosedPipe. Check Kill returns os.ErrProcessDone
after retirement of every started child.

- Pre-cancel yielded context.Canceled without spawning. Closing the reader
  yielded broken pipe. Returning six status bytes or a wrong sequence after
  writing one byte failed with exactly that byte visible. No replay or later
  marker appeared.
- For 4 MiB of repeated bytes, read one byte and stall. Cancel immediately
  or let the one-second deadline expire. Both left 65,537 bytes including the marker and
  returned cancellation or deadline respectively. These are synthetic writer
  probes, outside normal row sizes.
- After a valid reply, sleep 150 ms in the child and exit 2. Write succeeded
  while signal 0 still found the child. Close detected failure. Normal Close
  succeeded. In separate CLI probes kill the parent after one byte and an
  80 ms pause, either idle or with the child substituting 4 MiB to block.
  The observed child PID disappeared within the two-second polling window
  before draining stdout (58 or 65,537 bytes total). This checks disappearance,
  distinct from a surviving parent's Wait.
- In the complete command, follow one valid event with a line containing
  only an opening brace. For the one-shot control change only RunHelper's
  successful return for a 58-byte payload to exit 2 after sending status.
  Compare with the delayed failure above. In five runs each, both emitted the
  first row and exited 1. The control reported unconfirmed native output.
  The model reported invalid JSON because Project advanced before Close.
  An earlier exploratory delayed-failure run exited 1 with both streams
  empty, unexplained. A repeat produced the JSON error. The paired result
  describes the observed schedule only.

**Inference** — H2 fits. Even perfect frame numbering cannot provide EOF
and successful exit of a still reusable process. Acknowledging before Wait
admits a following record while the preceding result remains uncertain.
Moving error precedence into Close cannot undo that admission.

**Assumption** — The controlled pipe remains stable and exclusively used.
The model lacks general sink dispatch, hardened framing, sequence exhaustion
handling, full cleanup error accounting and supervision of unexpected death
while waiting for input. No Linux, Windows, terminal, descriptor replacement,
race or long-duration qualification of this model was attempted.

## Options

- Keep one-shot output. It pays repeated startup but retains the existing
  cancellation, lease and exit evidence with no idle process.
- Retain one child per Timeline pipe. It saves repeated startup and preserves
  streaming in these samples, but retains a destination alias and needs a
  second lease channel, portable handle design and a different success rule.

Both use the same local binary with no added runtime dependency, licensing,
operator or governance change. Only the current path has the existing
cross-command checks.

## Recommendation

**Recommendation** — Keep one-shot output. Confidence is high in the
incompatibility. The strongest counterargument is the large repeated-event
saving on this host. Reconsider only after an explicit decision on whether
a frame acknowledgement may authorize processing the next event before exit,
including how later failure affects earlier success and diagnostic precedence.
No such change is proposed for other writers or accepted here.

## Disposition

Research complete. Reuse with acknowledgement per write and Wait at Close
is rejected under the current contract. Timing and idle costs apply only to
the measured macOS pipe. The rejection follows from the missing per-write
exit evidence, independent of the size of the speedup.
Only this record and the question index change. No ADR, product change or
follow-up implementation selected. Discard the temporary overlays after review.
