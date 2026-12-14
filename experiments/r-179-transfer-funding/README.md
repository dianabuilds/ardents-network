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
