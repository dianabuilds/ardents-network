# R-179 transfer funding experiment

[Question, criteria, results and disposition](../../docs/research/records/r-179-transfer-funding.md).
Can scheduling alone cover the proposed load? Can a smaller debit or a
local finite lease avoid overpayment while preserving bounded physical work?

From the repository root on macOS or Linux with the selected Go toolchain,
race prerequisites and Python 3.9 or later, run

```sh
python3 experiments/r-179-transfer-funding/probe.py
python3 experiments/r-179-transfer-funding/model.py
```

No flags, additional packages, service, installed role or durable user data.
The first command uses temporary Go test overlays, fails if a selected
test is missing, and exercises the real signer decision, allowance, Stock,
spend, quota, queue and funding checks on the research base. The signer's
JSON round trip copies state in memory. The existing ledger tests own
actual durable reopen evidence. The latter command is deterministic and
prints numeric results only. Keep output outside the checkout.

## Interpret the model

One independent side per run. One channel trace at full volume models each
shared parent. Replicate an equal share for each JOIN. Each channel's next
64 KiB chunk is scheduled by its starting offset. Check before each chunk.
Ignore overhead and use a 16 KiB floor. A and B start at 32 MiB and renew
strictly below half. A resets to 32 for a full price. B replaces only
the consumed amount for a proportional price. C consumes an 8 MiB disjoint
prepayment with a rolling local 1 MiB work window, preserving the remaining
prepayment on top-up. D pays for a fresh 32 MiB lease on the next chunk
that would cross the floor or enters the final second of a 120 s term.
It abandons the old balance. Expired leases require fresh authorization.
The carry control extends only time for a still-live lease with room.
Each branch asserts work conservation including burned and final balances.

The 3 GB workload uses 5 MB/s, ten simultaneous 300 MB demands 60 s apart,
or 6.25 MB/s with a 120 s gap midway. Time is rounded down to seconds.
The burst is a deadline stress, with zero link time. Requesting all of it
in one tick does not simulate serial delivery. The model may pre-issue during
a pause. No channel or role shares a spend balance with another.

The first 72 rows print shape, option, streams, warm bit, required new
spend count, equivalent 32 MiB prices, abandoned MiB, remaining MiB and
local C window count. These requirements describe the full trace even on
failure. Warm starts exclude one prepaid opening per channel and assume
fully recovered signer buckets. Cold starts exclude unrelated setup.
Extra setup charges a further 4 Forward and 7 Control as a sensitivity.

Each schedule cell is outcome@second/issued/grants. F or C indicates the
first unsatisfied deadline and limiting bucket (F first on ties). Success
is ok@600. A failed schedule stops there. The planner issues in due order,
at most 32 items per batch, with both buckets capped at 32 equivalent units.
It issues immediately as credit appears. Waiting variants defer early batches
until the target fits or work is due. No optimization claim.

| Column | Lead (s) | Control per paid batch | Policy |
| --- | ---: | ---: | --- |
| JIT | 0 | 0 | Forward ceiling alone |
| free | 90 | 0 | optimistic prefunding |
| paid / replay | 90 | 3 / 4 | greedy, one extra Control on every lost grant reply |
| singles | 0 | 3 | one per grant |
| extraSetup | 90 | 3 | greedy plus setup |
| wait8 / waitReplay / waitSetup | 90 | 3 / 4 / 3 | wait for eight, last column adds setup |

Pipeline rows give option, streams, warm bit, issued, spent, peak issued
before that tick's spends, Control charged and last second for wait8.
C-unit rows give stream count, MiB unit, items, price, local windows,
free, paid, wait32 and wait32 with replay. D-life rows give streams, seconds,
full replacements including openings, volume purchases with carry,
time-only extensions and wait8 with carry. Extensions have zero assumed
Control cost here. C-window rows give streams, local reserve bytes and turns. C-expiry rows
give streams, traffic shape, maximum physical hold lifetime in seconds and
turns. Releasing an unused local hold after join leaves prepaid work intact.
The 600 s control bounds by volume for the run. The one and five second
variants also bound by time. SHA-256 of model.py stdout with LF line endings
on the recorded environment is
`a9bd266b4352d74fe3556142e392c79d5f2576c2be701e49c915b1064ff77e62`.

The failure oracle asserts invariants on one local operation. It does not
implement transport, disk, hostile scheduling, identity or cryptography.
Model time is synthetic. The scripts are disposable research evidence.
No alternative is selected for production.

## Candidate and window comparison

Run these from the research checkout. The third command needs the path
to a separate clean checkout of c0f0a42d4 and permission to use local
TCP and read loopback counters. The original no-argument probe remains
the research-base control.

```sh
python3 -B experiments/r-179-transfer-funding/windows.py
python3 -B experiments/r-179-transfer-funding/pool.py
python3 -B experiments/r-179-transfer-funding/probe.py /path/to/candidate
```

The candidate run adds Hosting and Route retention, the Control renewal
regression, frame accounting, Connection transfer over loopback, queue
pressure, recovery, Carrier checks and a synthetic grant schedule against
the actual signer. It uses temporary test overlays only. No installed
worker, external peer or user data is involved.

The window comparison runs 96 traces. Shape is steady or the same total
with a 120 s pause, with or without 5% extra work. The first nine columns
describe full demand, including failed schedules. Each following cell gives
outcome, purchased rights, batches and Control charged up to the first
miss. F and C mean Forward or Control, time means the serial service
delay already makes a deadline impossible. Seconds are zero-based.
Standard waits for at least eight known requests unless due and packs
as many as fit, at most 32 of a single denomination. Replay charges
four Control instead of three. Delay adds one second per batch. Count
charges full price for every item. Singles issues only one at a time
on demand. Greedy buys immediately within 90 s. Setup debits four Forward
and seven Control before scheduling. The final three repeat standard,
replay and setup with a waiting target of four. The target is not a cap.
SHA-256 of LF output on the recorded run is
`fd8ac8d22ea242fbeee1103a462f0dc27133e0fe555b0a6993a463890b5585bc`.

The separate pool test prints stream count, window bytes, lifetime in
ticks, peak reserved work bytes, completion and queue envelopes in bytes,
sum of waiting ticks and final tick. It grants at most one block per
active channel per tick. The three lifetimes and sizes are sensitivities.
The oracle has no link clock or provider samples. See the research record
for accounting and disclosure limits.

## Staged physical return

Can a joined sub-operation and a fresh aggregate sample alone fund a
competitor safely? The hypothesis fails if indistinguishable readings
support different delayed liabilities. Run from the research checkout.

```sh
python3 -B experiments/r-179-transfer-funding/settlement.py /path/to/clean-product-candidate
```

Use 452bd3af0 for the product checkout. Omitting it runs arithmetic only.
Python enumerates work sizes 1 through 8, every visible and unrelated
amount from zero through that size, every valid late bound through that
size, both join states and three commit outcomes. It also repeats 64
refills on 1, 16 and 64 synchronized holders. The Go overlay uses real
Hosting with injected readings on macOS or Linux. It requires no live
Route or installation. Expect 6,924 conditional states, 204 unsafe
aggregate cases, and six owner observations with 790 held and either
200 or 300 used. See the research record for the limits of the proof.
Keep as a negative control. These scripts implement no early return in
the product.

## Unused refill before exposure

Run `python3 -B experiments/r-179-transfer-funding/unexposed.py` with Python 3.
Can the original owner prove that a reserved addition was never usable?
The hypothesis requires zero reachable uncovered obligations and one path
to a competing admission. The model deducts earlier coverage and explores
the last unit of margin. It finds 28 states and three counterexamples when
selection, uncertainty or exact return is mishandled. Retain as a finite
regression. Actual writer ordering, durable admission and release faults
are separate product checks.

## Early preparation and competition

Can a preparation shortage precede an uncovered frame, and can a second
borrower still fit? From the research checkout run the following with
Python 3 and a clean product checkout of 8c4f82a97 on macOS or Linux.

```sh
python3 -B experiments/r-179-transfer-funding/readiness.py
python3 -B experiments/r-179-transfer-funding/settlement.py /path/to/product competition
```

The first compares both deadline oracles, then models queued, issued,
acknowledged, blocked and refused work separately. Expect 205 s for the
64-stream early deadline with overhead and 210 s for the first blocked
frame under the separate queued policy. The second uses a temporary Go
overlay. Expect one borrower, 2,080 MiB plus ten bytes held after 64
exposures and a competing admission only after final return at that
boundary. Retain both regressions. No machine installation or network
performance conclusion follows.

## Physical attribution and independent progress

Hypothesis: a single ordered confirmation can block unrelated work.
Can a local meter preserve one provider limit without ordering all borrowers
by their start times? A refund with a possible late charge, duplicate
subtraction or admission over the limit falsifies safety.

```sh
python3 -B experiments/r-179-transfer-funding/groups.py
python3 -B experiments/r-179-transfer-funding/meter.py /path/to/clean-product
```

Use Python 3.9+, Go from the project and clean product 76a39aefa on
macOS or Linux. The second command builds temporary tests for the existing
Hosting counters and both role transports. It uses local sockets only.
Each transport delivers three 32 MiB portions across two live connections.
The first pauses for the second portion. Expect positive interface growth
while the first is paused. No fixed overhead or delay is assumed.
The model explores 104,544 paths. With one withheld confirmation, 63 other
participants finish 4,032 turns under either independent settlement or an
exact cumulative completion count, versus 63 with a single ordered prefix.
Keep as a research regression. The certified count is a conditional input.
No actual meter supplies that count in this experiment.

## Can a local accounting owner return one joined portion?

Hypothesis. A trusted point that accounts every delivery on its entire
link can release each closed portion independently. Reject if a copied,
wrong or missing receipt frees work, a reboot of the counters goes
unnoticed, a crash creates credit, another borrower can oversubscribe,
or repeated successful settlement accumulates held work.

Use a clean product checkout at 76a39aefa, the project Go toolchain
with race support and Python 3.9+ on macOS or Linux. Permit loopback
sockets and interface counter reads. Run from the research checkout.

```sh
python3 -B experiments/r-179-transfer-funding/custody.py /path/to/clean-product
python3 -B experiments/r-179-transfer-funding/meter.py /path/to/clean-product custody
```

The first command uses temporary overlays, disposable local journals,
a closed in-memory link and child processes that intentionally exit 71.
For 64 consecutive 32 MiB deliveries expect peaks of 2,080 and 64 MiB
plus ten termination bytes. A withheld receipt leaves its own portion
held. The second command checks the opposite case with the actual host
counters and two live Carrier connections. Expect no early return.
Keep both controls. Only the closed link supplies attributed receipts.
Neither test installs a meter or qualifies a production interface.

[Closed Linux link](closed-link/README.md) compares custody before enqueue,
late charging, interruption and batching of already prepared work.
