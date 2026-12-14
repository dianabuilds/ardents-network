---
id: R-179
title: How should a live transfer pay for work and bound physical resources?
status: review
owner: Codex
started: 2026-12-14
reviewed: 2026-12-14
---

# R-179 — Financing a live transfer

## Decision this unlocks

Should we keep the current replacement allowance, change what renewal buys,
or replace it with separate local accounting? One design question. No
implementation selection, entitlement to a rate or change to the release.

## Current contract

[Scope](../../product/scope.md), [threat model](../../security/threat-model.md),
[terms](../../../CONTEXT.md), [ADR-0140](../../adr/0140-renew-admission-on-live-connections.md)
and its [approved settings](r-177-closed-admission-authorization-and-capacity.md#contract-submitted-for-approval)
govern the continuing file journey. [Private Admission](../../technical/private-admission.md)
and [Hosting](../../technical/successor-hosting-budget.md) separate issuance,
redemption and actual capacity. Keep the original peer, ordered bytes,
withdrawal and earlier deadlines, the 16 KiB termination margin and each
independent authority. A time renewal cannot replenish bytes.

## Hypotheses

- H1. Earlier scheduling and batching alone can meet the comparison load.
- H2. Paying only the consumed delta can do so with the same work price.
- H3. Separating prepaid receiver budget from a short physical reserve
  reduces stranded work without increasing disclosure or unbounded state.
- H4. One finite renewable lease per receiving role and channel is simpler
  and sufficient without a persistent identifier across roles.
- H0. None is ready under the present contract.

## Evaluation criteria

Frozen before this experiment. Earlier 272/308 arithmetic informed the
selection of stress cases. It is not an independent prediction.

1. Reject a rate claim on any missed funding deadline, including at startup,
   or fewer than 3,000,000,000 useful bytes by 600 s at aggregate 40 Mbit/s.
   Compare 1, 16 and 64 equal streams on two shared parents and separate
   JOINs per side. Run empty and already paid starts. Require prefix feasibility
   and report longer-run rate separately. Stress simultaneous demand and
   a 120 s idle gap with catch-up. No general concurrency promise follows.
2. Keep the same price per receiver byte, 32 Forward burst and 0.4/s,
   32 Control burst and 0.5/s. New units must pay proportionately. Include
   a zero-Control upper bound and paid batches, original and replay costs.
   Reject a grant that borrows future credit, exceeds the Issuer ceiling
   or treats idle credit as uncapped. Separate signed maxima, blind issues,
   durable spends, delivered work, abandoned value and physical holds.
3. Reject duplicate effects, refunds after commitment, stale authority,
   extra lifetime, use after cancellation, recovery without proof or history,
   and encroachment on the last protected Control or termination margin.
   Fail closed on shortage. Release physical resources only after join.
4. Reject unbounded pending work, payload memory scaling with file size,
   or claims equating byte allowance with allocated RAM. Compare a common
   test queue cap of 4 MiB per side and 64 KiB per channel. Charge metadata
   separately. Flag any unresolved durable storage or verification bound.
5. Reject a design requiring identity at ordinary receivers, a shared
   cross-role key, a global online balance on each write, or disclosure of
   the file, Target or full path. Compare timing, volume granularity,
   collusion, compromised issuers, signer outage and local operator burden.
   Prefer the simplest survivor after safety, feasibility and exposure.
   No new service team, dependency, installation or user intervention.

## Evidence plan

### Primary sources

Read on 2026-12-14 at dev 2f8b65709. Use the current
[signer](../../../internal/domain/admission/authorization/enrollment.go),
[allowance](../../../internal/domain/admission/receiving/allowance.go),
[Funding](../../../internal/domain/endpoint/funding/preparation.go),
[JOIN](../../../internal/domain/route/prefix/join_channel.go) and
[physical holds](../../../internal/domain/endpoint/funding/traffic.go).

### Experiment

Use isolated Go probes of real owners and a deterministic discrete model
in [the experiment](../../../experiments/r-179-transfer-funding/README.md).
Vary lead, burst, batch and reserve independently. Record first refusal,
counts and residuals. Distinguish hypothetical mechanisms from code.
No packet, installed throughput, security or resident-memory qualification.

### Failure scenarios

Lose responses on both sides of commit, retry exactly and with a changed
request, expire the grant or cohort, pause, cancel, reopen and exhaust Control.
Check stalled peers, simultaneous requests, earlier revocation and local
retention after a failed acknowledgement.

## Findings

### Evidence and limits

**Sourced fact.** The approved initial envelope is one Reader, one
Publisher and one active transfer. The larger workloads are comparisons.
The signer charges full maxima before delivery. A short Permission lasts
at most 120 s. Forward costs one unit per 32 MiB of **receiver-accounted
ingress plus egress**, with a separate 1,800 s lifetime. The
[receiver](../../../internal/domain/admission/receiving/owner.go)
replenishes remaining work by replacement. [Route](../../../internal/domain/route/join/traffic_funding.go)
can begin funding before exhaustion. A half-hour key cohort has a 120 s
redemption tail. Permission, token, physical lease and work deadlines are
independent. Sources above and below were checked on 2026-12-14 at
[the research base](https://github.com/dianabuilds/ardents-network/tree/2f8b65709023193251868b5cfc7934fadd7002d8).

**Measurement.** On Darwin arm64, Go 1.27.5 and Python 3.9.6 the
[probes](../../../experiments/r-179-transfer-funding/probe.py) passed 14
top-level tests under the race detector. On each role, running the real
signer decision, verifying signatures and copying the journal through JSON
gave these results. Exact replay returned identical bytes and unchanged
credit. It failed at expiry. No physical network was used.

| Grant policy | Forward at 600 s inclusive | Control charged | Grants |
| --- | ---: | ---: | ---: |
| Up to 32, Forward alone | 272 | 0 | 10 |
| 1 at 3 Control | 110 | 330 | 110 |
| 2 at 3 Control | 220 | 330 | 110 |
| 3 at 3 Control | 270 | 270 | 90 |

**Measurement.** Only 271 whole Forward were available through second
599. The first row split the last 16 into 15 and 1 to check that endpoint.
At 16 MiB less 64 KiB remaining the actual allowance added 16,842,752 bytes,
abandoned 16,711,680 and retained its deadline. Route's threshold was 16 MiB.

**Assumption.** One useful byte costs exactly one byte at each of Entry,
Interior and one JOIN on one side. This optimistic normalization excludes
return traffic, framing, control traffic and processing delay. A 600 s run
starts with a full burst. The prepared case also has all opening allowances
already paid and live. It assumes prior preparation and enough idle recovery.
For example, replenishing 66 full Forward of credit from issuance over time
takes 165 s at 0.4/s, including recovery back to full. There is no grant
for 66 at once. A short Permission must be used while valid. Previously
minted rights still require valid cohorts, receivers and current authority.

**Inference.** At 40 Mbit/s the payload is 3,000,000,000 bytes. Even
perfect amortization needs 9,000,000,000 receiver bytes per side,
268.22 Forward equivalents. Ongoing earnings support at most
0.4 × 32 MiB × 8 / 3 = 35.79 Mbit/s. Losing half on replacement gives
about 17.90 Mbit/s. Idle credit can hide this difference temporarily.
No scheduler can guarantee continuous 40 under those assumptions.
Four other Forward alone raise the ideal cold cost above 272.
The earlier 308 estimate is 2 × ceil(2861.023 / 32) + 64 × ceil(2861.023 /
(64 × 32)). It assumes full use through exhaustion. It omits the live
threshold, setup, time expiry and the timing of the debit.

### Four comparable schedules

**Assumption.** A retains full replacement and plans earlier. B charges
only the delta restored at the same threshold. C buys independent 8 MiB
receiver budgets and draws short 1 MiB local reservations. D is a single
finite receiver-local 32 MiB permission per active channel, valid for
120 s, spent locally and renewed before exhaustion or expiry. The 120 s
term in D is a test setting independent of the signer's lifetime.
B and C use proportional prices unavailable in the current grammar.
D replaces the whole grant when buying a new term and volume together.
A separate time-only control preserves bytes. No common credential or
transfer identifier is assigned across roles.

**Inference from the model.** New Forward equivalents to finish, empty /
prepared. Extra work outside these channels is excluded. Conservation is
checked per channel. The [model and column definitions](../../../experiments/r-179-transfer-funding/README.md)
include every input. Figures are rounded. No row is a measured throughput.

| Rule | 1 | 16 | 64 |
| --- | ---: | ---: | ---: |
| A | 537 / 534 | 550 / 532 | 550 / 484 |
| B | 271.04 / 268.04 | 285.04 / 267.04 | 308.95 / 242.95 |
| C | 268.50 / 267.75 | 271 / 266.50 | 275 / 258.50 |
| D | 270 / 267 | 276 / 258 | 564 / 498 |

**Inference.** In A with one stream, crossing the threshold before the
last partial interval also triggers a purchase. This accounts for 537
rather than 534 from a model that spends the last allowance to exhaustion.
8,510.625 MiB are abandoned over the full hypothetical run. B avoids that
loss yet still requires 537 spend operations. C needs 1,074 smaller spends
and 8,586 local draws. D needs 270 spends. Fewer billed units need not
mean fewer signatures, journal writes or reservations.

**Assumption.** Compare an optimistic scheduler with 90 s of exact demand
knowledge, waiting for eight available items unless a deadline intervenes,
up to 32 per grant. Each batch costs three Control, one for Authorization,
one for the Control batch and one for the ordinary issue in steady state.
Real stock, the successor reserve, Bootstrap and class order alter this cost.
Grant and blind issuance are instantaneous here. Any signed maximum abandoned
before issuance is lost. The ordinary trace assumes every issued item
can be redeemed when due. A prediction for B is an upper bound unless a
privacy-preserving way exists to fund an unknown exact future delta.

**Inference.** First missed second, empty / prepared, with F for Forward,
C for Control. A check means every deadline in that pricing model was met.

| Rule | 1 | 16 | 64 |
| --- | --- | --- | --- |
| A | F60 / F67 | F53 / F84 | F0 / F168 |
| B | ✓ / ✓ | F323 / ✓ | F0 / ✓ |
| C | ✓ / ✓ | C563 / ✓ | C322 / ✓ |
| D | ✓ / ✓ | F321 / ✓ | F0 / F119 |

**Inference.** One empty B stream costs 66 grants and 198 Control with
waiting. Greedy prefetch fails at second 582 on Control and individual
issuance fails at 13. In C with 16 empty streams even zero Control misses
at 590. Aggregate counts conceal synchronized deadlines. With a 120 s pause
and 50 Mbit/s between pauses only prepared B64, C64 and D16 clear this
scheduler. Prepaid work explains the different ordering. None clears ten
300 MB simultaneous demands spaced a minute apart. Even zero Control fails
those bursts. With four extra Forward and seven Control none of the empty
steady cases clears the waiting schedule. These are sensitivity costs,
not a complete cold installation trace.

**Inference.** At 64 streams D buys 884, 564 or 308 full allowances for
60, 120 or 600 s terms. Carrying volume across live time-only extension
gives 308 in each case but adds 576, 256 or zero extension operations.
An expired channel cannot be silently revived. In C at 64 streams, cutting
the budget unit to 1 MiB costs 268.875 equivalents but 8,604 issues.
Even 32 per grant needs at least 269 grants and 807 Control at three each.
The contractual 65,536 rolling-hour duty ceiling is a separate check on actual
token count. Six such intervals for two sides would require 103,248
Forward issues alone. Smaller units can defeat both budgets. Even 8 MiB
units require repricing and reviewing the current role and duty partitions.

### Resource capture, interruption and disclosure

**Measurement.** With a test cap of 4 MiB, the real
[queue owner](../../../internal/domain/route/channel/queue_budget.go)
accepted 3, 18 and 64 simultaneous 64 KiB child holds, reserving 192 KiB,
1,152 KiB and 4,096 KiB. Two of 66 claims failed. Idempotent release
returned usage to zero. Reserving 66 actual 16 KiB queue Control holds
first left room for 47 payload claims, using 4,161,536 bytes in total.
These are instrumented reservations. No RSS,
heap or provider-bandwidth measurement was taken.

**Inference.** Under that test cap 64 streams cannot all hold a buffer
along with both parents simultaneously. Limit concurrency or use smaller
buffers with backpressure and separate termination headroom. Any rate pass
above remains conditional. With 66 channels, 32 MiB each means up to
2,112 MiB authorized work. C's local 1 MiB draws bound simultaneous work
windows to 66 MiB plus margins. These quantities do not allocate queues.
At 64 streams a 64 KiB, 1 MiB or 4 MiB draw needs 137,378, 8,604 or
2,200 local turns. With the 1 MiB draw, expiring unused physical holds
after five seconds increased turns from 8,604 to 13,596. One second
required 44,992. With the pause those counts were 8,604, 12,126 and
37,252. The payment trace stayed identical. This assumes join completed
before recycling and the underlying authority remained current. A hold per turn retained to final join could still grow
with file size. Require one recyclable claim per channel plus a bounded
successor, physical join before reuse, and a bounded queue per principal.
Keep the independent Hosting aggregate and provider accounting.

**Inference.** A successful prepared B64 schedule has up to 106 outstanding
items just before a tick's redemptions. C64 has 171. At the existing
354-byte token size those counts would be 37,524 and 60,534 bytes of raw
token data alone. Alternative formats are unknown. Additional stock keys,
in-flight blind state, spend records, retry responses and allocator overhead
need separate caps. Keep one pending issue and a local sequence floor plus
the last terminal result per active receiver. Preserve durable replay floors
through reopen. The model retains traces for analysis, which cannot serve
as a runtime storage design.

**Measurement.** The real Stock and ledger probes covered cancellation
before and after marking, a failed exchange, refusal of a new attempt
without its retained right, rejection at the original deadline, no refund
on discard, authority loss after spend, duplicate spend after reopen,
short grants crossing cohorts and stale spend history. At the cohort
boundary the previous token remained eligible at +119 s and failed at +120 s.

**Inference.** The common failure oracle retains signed maxima after loss,
rejects changed or late replay, never presents marked bytes again, leaves
an ambiguous spend burned and returns an installed result without resetting
subsequent use. Cancellation stops new effects and physical holds survive
until join. These are requirements exercised on a local state model.
A real lost acknowledgement needs exact retained proof and a fresh check
at every effect. If absent, stop. After process loss abandon volatile items.
If Control is exhausted, no paid issue can start. Eleven simultaneous
single issues fit ten grants at price three or eight at four. Preserve the
last protected issuer Control even when retrying. No recursive refill.
Signer outage eventually stalls new work. Withdrawal overrides unused stock
where required. A compromised signer cannot waive independent Issuer,
receiver, Work Safety or Hosting limits.

**Inference.** To keep enrollment, Target, file and path hidden from an
ordinary receiver, preserve independent blind issuance and channel-local
binding. The signer still sees role activity. The receiver sees its own
volume, timing and stops. Colluding roles can align synchronized bursts
and renewals even without a common ID. B's exact amount can disclose a
distinct progress fingerprint to the signer or Issuer. C local draws keep
that cadence local if no per-draw report leaves the receiver. D exposes
periodic activity and risks a stable handle if extended across channels.
Forbid that reuse. Here the proxies are grant counts, amount granularity
and renewal cadence only. No anonymity or resistance to correlation was
measured.

### Follow-up on the combined candidate, 2026-12-14

[Reproduction](../../../experiments/r-179-transfer-funding/README.md#candidate-and-window-comparison).
The separate source was c0f0a42d4, based on 2f8b65709. Neither source
contains this experiment. On macOS arm64, Go 1.27.5, 25 selected tests
ran under race with temporary overlays. Initial setup failed with Go
1.27.1, restricted cache and loopback access, and a probe passing a path
instead of an open root. Corrected those conditions before counting tests.

- Receiving replaced 16,711,680 bytes with 33,554,432. The net gain was
  16,842,752. The 16 MiB trigger and the remaining amount one 64 KiB
  block below it are separate controls. Actual frames and concurrent
  traffic affect the exact charged position. ADR-0085 mandates replacement.
- Node admission reserves the delta for a metered channel. With fixed
  counters, one original 32 MiB Work reserve and ten test termination bytes,
  Hosting retained 50,397,194 / 303,038,474 / 1,111,490,570 bytes after
  1 / 16 / 64 additions. It refused the next addition and early release.
  Transfer through the original kept the full debit until joined release
  returned it to zero. This measures provider capacity, not heap usage.
  Separately, after 1,024 refill requests Route retained 1,025 callbacks
  with metering versus one without. Every requested return ran once at join.
  Endpoint Prefix also keeps returns for its outer Entry traffic. Interior
  does not duplicate that local physical hold.
- Connection transfer states and the record codec exchanged and acknowledged
  36 MiB total over concurrent local TCP sockets at each width 1, 16, 64.
  Both directions of record processing ran, with payload in one direction.
  The sockets carried synthetic bytes without Service authentication or
  Route. Separate role TLS and JOIN failure tests cannot turn this into
  an installed or integrated transfer. The real 4 MiB Route queue fixture
  admitted only 47 child holds after 66 control holds. The 64-stream
  schedule assumes capacity elsewhere and confers no queue entitlement.

The executable alternative retains a separate balance on each original
receiver channel. One further face value fits only when at most one
remains. Time alone cannot add bytes. A local draw requires a valid term,
paid bytes above the termination floor and a physical window. The oracle
tests duplicate and changed sequences, spent-right rejection, simulated
journal reopen, saturation, cancellation and expiry. Its spent set assumes
already verified receiver-bound rights and fails closed at capacity.
It models neither durable transactions nor recovery of a live channel.
Production still requires mark before send, capacity before irreversible
spend, install before ACK, exact replay and physical join before return.

For each 600 s trace, two parents see the full volume and JOINs share it
evenly. All start together. The scheduler sees demand 90 s ahead, within
one cohort, with independent full signer buckets for this side and no
other load. Each purchase completes during a 120 s Permission. Already
issued rights have their own redemption interval. Time-only renewal and
permission issuance are different operations. No physical delays except
the indicated sensitivity. End-to-end throughput cannot be inferred.

| Prepared 64 at 40 Mbit/s | New rights at 0% extra | Wait for eight, 0% | Wait for eight, 5% | Wait for four, 5% |
| --- | ---: | --- | --- | --- |
| Replacement | 484 | Forward 168 s | Forward 144 s | Forward 144 s |
| Carry 32/32 | 242 | Forward 428 s | Forward 408 s | completes |
| Carry 8/8 | 1,034 | completes | Control 510 s | Control 510 s |
| Carry 32/8 | 498 | completes | Forward 408 s | Control 510 s |

Waiting for four is an exploratory scheduling choice after seeing the
miss at eight. It still allows larger batches. At 5% extra, 32/32 uses
250 new rights in 51 grants. The real signer accepted the schedule for
each role separately with four Control per grant, including exact replay
without another debit. This verifies grant decisions in memory only.
The first batch contains 28 requests. Real opening deficits, holder
eligibility, issuance and peer deadlines still constrain preparation.
Three Control is a sensitivity, not a fixed fee. Candidate cold renewal
for two or three missing issuer Controls costs four or six respectively.

The prepared 32/32 case starts with 66 prepaid rights (2,112 MiB) and
a recovered bucket. Rebuilding 66 units at 0.4/s takes 165 s. Cold
simultaneous demand exceeds the 32-unit burst immediately. With setup
cost the prepared 5% case misses at 409 s. With 10% it misses at 389 s
even without setup. At 5%, widths 1 and 16 miss at 466 and 511 s with
the four-request target. Larger initial inventory masks the deficit.
No schedule raises the ideal sustained ceiling of 35.79 Mbit/s.

A blind batch can mix recipients under one class and cohort key.
It carries a count, with 259 bytes per blinded request, and no separate
denomination. A signer cannot enforce a quarter price from a hidden
recipient. Separate denominations above use distinct batches and a
hypothetical volume tariff. Counting each as one instead makes 32/8
miss at 106 s even prepared at 0% extra. Different key classes would
reveal denomination to issuance and could distinguish JOIN activity.
Even fixed units expose counts and timing to the issuer. A fixed response
does not hide request cadence. No anonymity result follows.

In the separate FIFO pool oracle, a stalled cancelled writer holds its
slot until tick eight. With 64 channels, 8 MiB work capacity and five-tick
windows, 64 KiB / 1 MiB / 4 MiB windows complete by ticks 32 / 254 / 1012.
Completion and queued data allowances are separate. The model grants one
block per active lane each tick, so these times measure scheduling under
that rule only. Returning work early in production would require a joined
sub-operation and provider accounting that cannot forget measured or
in-flight traffic. A timeout alone cannot release capacity.

Prefer evaluating a single 32 MiB denomination with carry before adding
smaller rights. It avoids new size classes but can retain almost two units
per live channel and strands substantial stock on slow lanes. Keep physical
windows as a separate decision. This experiment authorizes neither change.

## Options

- **A** keeps the deployed grammar and trust roots. It is cheapest to
  maintain. Batching helps Control and limits excess prefetch. It cannot
  recover abandoned volume or solve the steady rate deficit.
- **B** improves work utilization with familiar refill ordering. A receiver
  knows consumption. An online signer does not. Reporting exact usage or
  trusting a holder claim would respectively add disclosure or weaken
  enforcement. Reconciliation, rounding and replay across failure are costly.
- **C** separates long-lived authority from short physical scheduling.
  Prepay disjoint bounded rights at each receiver and use local draws
  without a central per-write meter. This avoids per-draw metadata leaving
  the receiver. It requires safe local floors, loss handling, denomination
  choice, bounded state and independent enforcement. Fragmentation persists.
- **D** has a simple local counter and few operations on fast channels.
  Sparse lanes waste full renewals. Carry fixes part of this at the cost
  of retained renewal state. A single grant pooled across different
  receivers would require coordination or enable double use. Reject pooling.

All four assume existing operators and purpose-separated roots. No additional
operator, library, licensing change, user prompt or manual recovery is assumed.
Only A has the current implementation evidence. The alternatives lack
implementation, independent review and platform qualification. Users should
see bounded waiting and an honest stop when authority expires. Neither
manual token management nor changing peer is a recovery mechanism.

## Recommendation

**Choose none for immediate protocol adoption. Prefer C for a design
decision, with D's simple local counter and byte-preserving time renewal.**
Retire full-price replacement as the long-term accounting rule if the goal
is efficient continuing work. Keep the present implementation until a
successor has an approved contract. Confidence is high in the conservation
bound and moderate in this design direction. The strongest counterargument
is that a coarse D lease with carry may suffice for the accepted one-transfer
envelope at materially lower implementation and review cost. There is no
evidence here requiring a new protocol just to support that envelope.

Within the current contract, batch only known deficits, anticipate eligible
work while credit remains, keep the successor and termination reserves,
avoid issuing after cancellation, and apply backpressure using the earliest
bound. Keep original deadlines and independent durable charges. The scheduler
with perfect foresight is a comparison ceiling.

The decision for the PO is whether to authorize design of a disjoint
receiver budget with an explicit price per volume, a separate cap on
verification and state, and short renewable physical holds. Any fractional
price, altered threshold, changed right or lifecycle, wire proof, accounting
floor or disclosure needs separate approval. If continuous 40 Mbit/s is
required, even perfect use needs at least 0.4471 Forward equivalents/s per
side before overhead, versus 0.4 today. Choose a lower supported envelope
or separately review the aggregate allocation and exposure. No change is
implied by the stress target.

## Disposition

Review requested. One question, one record and isolated experiment source
retained for reproduction until disposition. The rejection criteria precede the runs in commit
23e07e093. The batch waiting rule, intermediate denominations, carry,
reserved queue headroom and local expiry sweeps are exploratory sensitivity
checks added after the first comparison. No ADR, protocol change,
product change or installed qualification. No implementation follow-up
is selected.

## Follow-up question about returning spent work

The Product Owner selected this follow-up on 2026-12-14 after the fixed
32 MiB carry decision in [the separate candidate](https://github.com/dianabuilds/ardents-network/pull/1391).
Can a provider safely reuse completed work capacity on an active channel
without reusing paid bytes, returning termination capacity or identifying
traffic across roles? The candidate retains 2,080 MiB of work after an initial
right and 64 refills. Its local balance never exceeds 64 MiB. Even with one
return handle, the work amount can exclude an unrelated borrower.

### Criteria before execution

Compare full retention, a return based on a joined write and the next
interface delta, and a return based on a certified upper bound on late work.
Reject any path that permits a new reservation to exceed the period after
including still possible delayed work, lowers measured usage, lends completion
capacity, uses one observation twice or returns before join. One pair of
indistinguishable histories with different safe results refutes the inference
from an interface delta. Include unrelated traffic, delayed visibility,
pauses, cancellation, duplicate completion, failed journal commits and reopen.
For a conditional positive result, require a conservation argument, a finite
state per active holder, and progress for a competing borrower when covered.
Check 1, 16 and 64 channels, all three direction policies, the watermark and
64 refills. Use the actual Hosting owner with controlled interface readings
on the exact product candidate and a separate finite model. Record any
missing production premise explicitly. No product change follows from a
model alone.

### Findings on physical return

**Sourced fact, inspected 2026-12-14.** In the [product candidate](https://github.com/dianabuilds/ardents-network/tree/452bd3af0afd28f4e21dc7cbfb51272e1cd285a3/internal/domain/hosting)
`counters/reading.go` retains boot and interface identities and directional
totals. There is no per-operation completion position. In `budget.go`,
`transact` observes before changing the period and commits measured usage
even on refusal. In `allowance.go`, free capacity subtracts both used and
reserved bytes. The new `ReserveRefill` groups returns on one borrower. It
does not put physical traffic into a channel-specific measurement stream.

**Measurement.** The [follow-up probe](../../../experiments/r-179-transfer-funding/README.md#staged-physical-return)
ran on macOS arm64 with Go 1.27.5 and the race detector on that clean
candidate. It uses actual Hosting transactions on a temporary durable
period with injected readings. The joined addition is an independent
sub-operation. Production does not split a live channel this way.

For each of tx, rx and tx+rx, take a 1,000-byte limit and a 10-byte
watermark. Both histories have 200 used and 210 held after sampling.
This covers 100 original work, 10 termination and 100 additional work.
A competitor needs 670 work plus 10 termination. It is refused, then
admitted after the fixture returns the additional 100 once, even with a
duplicate release. Reopen with a second owner preserves the following results.

| Origin of the first observed 100 beyond the initial 100 | Final used | Held | Remaining | Drain |
| --- | ---: | ---: | ---: | --- |
| Joined work already counted | 200 | 790 | 10 | No |
| Other traffic, joined work counted later | 300 | 790 | 0 | Yes |

The second history promises 1,090 against 1,000. Final joined returns
leave zero held and retain 200 or 300 used respectively. Both initial
observations are identical. The second outcome is a counterexample to
reusing the next aggregate delta as proof of settlement. The test controls
visibility explicitly. It measures no OS delay and establishes no actual
invoice overrun. Repeating an unchanged sample cannot distinguish the
histories without a proven maximum delay.

**Assumptions and conditional proof.** Work in one provider period and its
billed directions. Suppose each local holder has a conservative physical
envelope including lower-layer overhead, retransmissions and outstanding
input. Partition it into still possible work W and irrevocably closed work C.
Termination T stays independent. C may advance only after all borrowers of
that portion join and no admission can reuse it. C is cumulative across
non-overlapping portions of the same original holder. Assume an authenticated
local observation proves that at most B of C can still affect the period
after its durable reading. For a shared directional total, use a joint
bound. A payload ACK, elapsed time, interface delta and the opposite party's
observation supply no such guarantee.

Return only the positive increase of the cumulative floor
`max(previous return, C − B)`. Prior certified portions remain closed.
Thus the cumulative return never exceeds the amount of closed exposure
that can no longer arrive. Reserved capacity is at least
`W + T + outstanding closed exposure`. A fresh period transaction charges
measured use once, keeps this reserve and the watermark, then admits only
what fits. Summing these inequalities over disjoint local borrowers covers
all their remaining obligations. This bounds promised traffic under the
stated envelopes. Future unrelated traffic can still force drain.

A proposed implementation would seal the portion before join, serialize
its absolute sequence and return floor with the counter observation and
reservation decrease, and retain the original work and termination bounds.
A lost reply requires reading the durable result. Refuse gaps, stale periods,
counter ambiguity and inconclusive recovery. Never repeat a subtraction.
Keep one sequence and floor locally per live borrower and a durable fence
against retired owners. No new path identifier, peer message, paid balance
change or role linkage is needed. Durable crash fencing and lower-layer
bounds remain unimplemented prerequisites.

**Measurement in the model.** In 6,924 finite cases the conditional rule
kept coverage through cancellation, precommit loss, committed reply loss,
duplicate and skipped sequence. Direct use of the interface delta overcredited
204 of the 284 combinations of size, visibility and competing traffic.
This enumeration checks the arithmetic, not storage atomicity. With 64
refills, one right of available work after each step and simultaneous peaks,
the following are work MiB before and after settlement. Completion and
carrier overhead are excluded from this sensitivity calculation.

| Channels | Unknown tail | 32 MiB late bound | Zero late bound |
| ---: | ---: | ---: | ---: |
| 1 | 2080 / 2080 | 96 / 64 | 64 / 32 |
| 16 | 33280 / 33280 | 1536 / 1024 | 1024 / 512 |
| 64 | 133120 / 133120 | 6144 / 4096 | 4096 / 2048 |

**Recommendation.** Retain full coverage for now. Without a certified
bound, B can equal C and the safe incremental return is zero. Full retention
can block useful work. The next decision depends on demonstrating an
upper bound on still billable traffic in the actual host and Carrier
adapters, across cancellation, retransmission and restart, before spending
the space again. No choice of physical duration follows. This follow-up
retains the probes for reproduction and changes no ADR, tariff, quota or
runtime. The criteria were committed in 38ee84aee before execution.

### A provable special case before physical exposure

The PO authorized a return of proven unused work without relaxing provider
limits. The [criteria](https://github.com/dianabuilds/ardents-network/issues/1388#issuecomment-7698964621)
precede the experiment. Only the new increment is at issue.

**Sourced facts, 2026-12-14.** In [452bd3af0](https://github.com/dianabuilds/ardents-network/tree/452bd3af0afd28f4e21dc7cbfb51272e1cd285a3/internal/domain),
Route channel physical output marks the control exchange charged under
the session lock before write. Its only reader requires that same mark to
accept the increment. The receiving Admission owner returns an empty grant
on every refusal. Neither the receiving parent nor the paired relay can
install the increment before the successful handoff. ADMIT itself uses the
old allowance. Presentation and spend are independently irreversible.

**Proof.** Reserve one full increment P independently under the original
termination dependency. All previous liabilities, including unobserved
traffic, stay in H. Let U be the monotonic interface usage. Before the
attempt, a competitor can use only the margin above U + H and the watermark.
During it, deduct P too. On the holder, wait for the original writer and
interrupt path, detach the exchange under its lock and prove it was never
charged. On the receiver, wait for the original synchronous Admission call
and prove no grant was handed off. In either case the set of operations
able to spend P is empty and permanently closed. Thus both its future and
its delayed exposure are zero. Removing P once after a fresh observation
restores at most the original margin. All three billing directions have
the same argument because P is the original policy-priced debit. Pending
work cannot borrow P after detachment. If the observation is inconclusive,
retain coverage. Once charged or granted, transfer P to the joined channel
even on subsequent refusal. Never infer non-exposure from cancellation,
elapsed time, missing ACK or the aggregate delta.

Each attempt needs one irreversible choice. A commit with unknown outcome
cannot trigger a second subtraction. A crash loses the local handle and
leaves the durable amount or existing storage refusal in place. Recovery
cannot manufacture a return. Summation applies to disjoint attempts with
serialized journal transactions. This proof preserves the original coverage
of older work. It does not bound external usage or permit early return of
exposed bytes.

**Measurement.** The finite model explored 28 reachable states including
a competing reservation, late selection, external traffic, duplicate attempts
and loss of a commit response. The competitor can progress after a confirmed
unused return. Mutants fail on premature return followed by selection,
selection followed by refund, and a repeated subtraction after successful
return. The checked owner premises still require tests in the changed code.

**Disposition.** Implement only this zero-exposure case. Retain one active
return per channel plus one pending decision. No new durable identity or
confirmation from the peer. The general bound above still applies.

## Preparation versus the first blocked frame

The falsifiers were recorded in [#1388](https://github.com/dianabuilds/ardents-network/issues/1388#issuecomment-7699203284).
The separate readiness experiment preserves the old immediate-need trace.
For warm 40 Mbit/s over 600 s, with 5% extra bytes, target four and
four Control per grant, these are the first unsatisfied deadlines of the
look-ahead model. The second column asks for payment only at frame need.
The third treats a preparation request below 16 MiB as immediately due.

| Streams | Frame need | Early request | First quota wait in FIFO | First blocked frame in FIFO |
| --- | --- | --- | --- | --- |
| 1 | 466 s | 437 s | 226 s | 242 s |
| 16 | 511 s | 358 s | 162 s | 178 s |
| 64 | none | 205 s | 206 s | 210 s |

At 205 s the early oracle has 64 simultaneous requests and 128 cumulative
against at most 114 whole new rights. With zero extra bytes that early
failure moves to 215 s. Neither is a measured stall. The last two columns
use a separate policy without foreknowledge. Two parent accounts and
round-robin leaves pay every frame. Cold openings request all rights at
zero. Prepared openings assume existing rights and full buckets. A single
serial issuer selects up to 32 already requested rights each second when
idle and charges four Control per batch. Only replies one second later
increase paid volume. A blocked frame delays the entire workload without
catch-up. Integer-second ticks, 64 KiB chunks and the optional 120 s pause
are synthetic. For 64 warm streams this policy delivered 2,399,272,960
charged bytes, against 1,107,230,720 with single-right grants. Cold batched
delivery reached 1,778,319,360. A separate injected permanent refusal at
3 s allowed 33,488,896 bytes through the first shared account before the
next uncovered frame at 6 s. No new grant followed refusal.

The product at 8c4f82a97 serializes missing presentations in Endpoint
Funding. It can group the two opening parents, request a retained Reader
successor and issue only missing challenges. It has no common queue
collecting 64 future JOIN requests. Prepared Session JOIN consumes local
stock directly. Neither the initial stock nor the fixed four-Control cost
is a universal promise. A batch profile that improves this trace can still
delay a scarce recipient and reveal demand through size and timing.
No tariff, scheduling or mixed-denomination change follows.

**Physical control.** Against the same candidate the Hosting probe adds
32 MiB to synthetic Tx, resolves one unused attempt and exposes one refill
per step. With 4,128 MiB plus 210 bytes total, 100 initially used, a
100-byte watermark and 10 termination bytes, the one borrower retains
64, 544 and 2,080 MiB of work after 1, 16 and 64 steps. A second channel
fits at the first two observations and fails at the last until physical
return. All 64 unexposed attempts return separately. The aggregate interface
has no per-channel attribution. This is a measured owner limit under
controlled readings, without evidence of a 2 GiB physical transfer.

## Where a release can be proved

Criteria before the probe are recorded in
[#1388](https://github.com/dianabuilds/ardents-network/issues/1388#issuecomment-7700314898).
The provider limit applies to the full configured interface set and selected
directions. An installed file client has no such journal under
[ADR-0138](../../adr/0138-make-relay-provider-quotas-optional.md).
Counting only application payload would change the operator guarantee.

**Sources checked on 2026-12-14.** The Linux kernel's
[interface statistics](https://docs.kernel.org/networking/statistics.html)
allow asynchronously refreshed device statistics. The existing Linux reader
checks the interface identity around separate Tx and Rx reads. Darwin reads
the 64-bit interface totals. Neither supplies a per-operation inclusion
receipt. The [Nym peer handle](https://github.com/nymtech/nym/blob/develop/common/wireguard/src/peer_handle.rs)
charges deltas of a particular peer. Its
[balance manager](https://github.com/nymtech/nym/blob/develop/common/credential-verification/src/bandwidth_storage_manager.rs)
can defer persistence of consumption. The
[Lanemu limiter](https://gitlab.com/Monsterovich/lanemu/-/blob/main/src/org/p2pvpn/network/bandwidth/TokenBucket.java)
replenishes rate credit with elapsed time. Neither observation authorizes
returning a provider reservation by time, peer ACK or socket counter.

**Measured.** On macOS at 76a39aefa, two real authenticated role transports
shared loopback. A, B and A each delivered 33,554,432 verified bytes in that
order while both connections stayed open. Hosting sampled the whole interface
between portions. The following are Tx deltas in bytes. Rx matched Tx on
this loopback. The observations include unrelated local traffic.

| Transport | First A | B while A paused | A resumes |
| --- | ---: | ---: | ---: |
| TCP/TLS | 33,885,157 | 33,902,492 | 33,862,608 |
| QUIC | 35,524,167 | 35,490,533 | 35,527,026 |

A second run measured 33,906,340 and 35,498,690 during the pause.
This shows interference and the difference between payload and interface
totals. It cannot measure the maximum lag of a provider counter, assign
overhead to a borrower or prove any specific delayed charge. These are
carrier probes without Admission, Service identity or an installed run.

**Conditional design.** Keep work in flight, termination and closed but
unconfirmed liabilities separate. Once all borrowers of a portion have
physically joined, atomically move its original envelope to pending exactly
once. An ordinary close must never subtract that transferred portion again.
Keep independent pending limits on live producers. A local meter observing
both the billed traffic and the exact closed operations could count disjoint
settled portions in completion order. It must include all selected
directions, outstanding input, retransmissions and overhead, or bound the
unsettled tail conservatively. Each confirmation must bind the same period,
meter generation and durable observation. A later wire write cannot consume
a closed portion. No peer may issue this evidence.

Let S be cumulative closed envelopes, K the certified settled amount and R
the prior returned amount. Require R ≤ K ≤ S and late exposure ≤ S − K.
Move K − R out of pending and advance R to K in the same transaction as
the current interface observation. A crash leaves either original state
or the committed floor. Reopening before replay prevents a second return.
The remaining S − K covers late charges, independent of future work and
termination. Never sum multiple receipts for the same operation. One
absolute completion count requires a single original meter or independent
generation fences. It cannot be synthesized from simultaneous interface
growth. A stale proof, unknown outcome or unbounded tail cannot increase
free capacity.

**Falsification and progress.** The groups.py finite model starts after
the assumed custody transfer. It checks 104,544 paths under two settlement
orders and three persistence outcomes. Raw aggregate attribution failed
14,976 observations. In a separate sensitivity trace each of 64 borrowers
can attempt 64 portions, with one first confirmation withheld and room
for 64 pending portions. Waiting for a contiguous prefix of started work
blocks all returns behind that first gap. The other 63 participants finish
63 turns in total. Independent floors and a certified completion count
both allow 4,032 turns. This assumes sufficient period capacity, one
outstanding portion per participant and immediate proof for other work.
The 32 MiB test portion is not a physical window decision.

**Disposition.** Prefer independent local confirmation at the physical
owner. A completion count can bound durable state without a public channel
identifier, provided the meter proves disjointness and crash recovery.
The model assumes atomic persistence and trusted receipts. It does not
implement the meter, custody transfer or recovery in Hosting. Retain existing
coverage while neither platform exposes the necessary witness. No new
provider format, rate, trust root or weaker quota is selected.

## Local accounting with one independently joined portion

On 2026-12-14 the PO allowed this trust boundary conditional on proof
without reducing the provider guarantee. The local owner must account
the entire selected interface set, including unrelated work, under the
same immutable period and directions. The [preconditions and failure
cases](https://github.com/dianabuilds/ardents-network/issues/1388#issuecomment-7700902467)
apply to the [reproduction](../../../experiments/r-179-transfer-funding/README.md#can-a-local-accounting-owner-return-one-joined-portion)
against 76a39aefa1d48031f3222ca2457d5548879197f4.

### Conditional safety argument

Keep the provider debit equal to the measured floor plus all outstanding
reservations. A new portion must fit alongside original work, termination,
other reservations and the watermark. It can be exposed once. Its owner
must close all sources of future charge for that portion and prove that
all counted effects are included in the measurement used at return.
This includes late work and overhead in the provider's units. A partial
write or a payload acknowledgement cannot establish this condition.

Before return, the outstanding amount covers that portion. At return its
possible unmeasured liability is zero. Under the period lease Hosting
remeasures, checks continuity and subtracts only the exact reservation.
Every other liability keeps its cover and no measured byte is subtracted.
Induction over serialized returns permits any completion order. Each
receipt refers to the original live object and Budget. A second use
observes the recorded result. No caller-selected byte credit, durable
peer identity or cross-role balance is required. This argument assumes
coverage of the work before settlement. It cannot bound unrelated future
traffic or establish a worst-case retransmission cost.

### Evidence and scope

The controlled point owns both ends of a fresh Go pipe per delivery,
counts every read in its configured direction, waits for the writer and
reader, and observes the same Hosting period before issuing its private
receipt. No later traffic is possible on that pipe. The point includes
1,234 unrelated incoming bytes. With an initial floor of 100 bytes and
32 MiB sent each way, Tx, Rx and combined usage reached 33,554,532,
33,555,766 and 67,110,198 bytes respectively. Cancelling observation
after a further 123-byte delivery retained the whole addition and the
original reservation. A later aggregate observation did not recover it.

With controlled counters and a genuine shared period journal, withholding
one receipt at widths 1, 16 and 64 left exactly one additional 32 MiB
portion after each round. The other participants completed 0, 960 and
4,032 turns respectively. The caller bounded outstanding portions to one
per participant. The largest sampled period files were 513, 523 and 528
bytes. This measures file size, not peak memory or a production queue.
Each participant keeps its initial work and termination cover throughout.
Only the healthy participants continue while the first is paused.

Child process exits before return, after syncing the pending file and
after syncing the directory before replying gave respectively retained
coverage, refusal on uncertain storage and a single committed subtraction.
The first and last cases reopened twice at the observation boundary with
200 measured bytes and 210 or 110 reserved bytes respectively. The pending
case checked the journal reader directly. No lost handle can be recreated
from an aggregate counter. Process exit is not a power-loss test.

The long control delivered 64 portions of 32 MiB on each arm under
the same limit. The unchanged exposed ReserveRefill path held 2,080 MiB
plus ten termination bytes and refused a second 32 MiB borrower.
The independent ReserveAdditionalJoint prototype peaked at 64 MiB plus
ten bytes, returned to 32 MiB plus ten after each receipt and allowed
the competitor to transfer another 32 MiB before the first owner closed.
Both charged the full 2 GiB plus the original 100 bytes. Only the second
arm incurred the extra competitor traffic. Both finished with zero held.
The race run also refused a late proof, changed interface index, counter
rollback, missing proof, repeated exposure and a fabricated copy of a
receipt. The pointer check is process-local and assumes trusted code.

### Host control and decision

The first restricted host read failed with operation not permitted.
With local counter access, two real connections transmitted 32 MiB in
order A, B, A on macOS loopback. Combined Tx and Rx grew by 67,806,648,
67,812,992 and 67,809,248 bytes on TCP/TLS and by 71,066,050, 71,014,970
and 71,097,608 bytes on QUIC. The shared test budget kept 96, 192 and
288 MiB of additional coverage respectively until the child joined.
The 96 MiB fixture accounts for both directions and illustrative headroom.
It is neither a tariff nor a bound on network overhead.

Keep the existing exposed-work rule on real interfaces. Linux and macOS
readers supply totals without operation receipts. Neither an observed
delta nor closing an application write excludes delayed traffic. A real
source must demonstrate exclusive accounting of all selected directions,
coverage of unrelated traffic, a terminal boundary for retransmission
and queued work, and continuity with the journal on reset or lost contact.
The closed pipe only establishes these properties within the experiment.
No new host authority, wire identity, timeout refund or production window
is introduced. The provider-period limit, paid balance, expiry, rate and
queue admission remain separate.

## Physical accounting before queueing

On 2026-12-14 the PO selected an experiment with local custody before
enqueue, conditional on complete coverage. The [negative control with
actual role transports](https://github.com/dianabuilds/ardents-network/issues/1388#issuecomment-7702557044)
had exposed charges after process exit. In isolated Linux loopback with
10 ms delay a subsequent reservation initially left 1,048,576 bytes.
Later TLS and QUIC charges reduced this by 1,872 and 2,290 respectively.
This crossed the admission watermark without demonstrating exhaustion of
the total period. A socket join remains necessary for resource cleanup.

### What transfers

The [question and falsifiers](https://github.com/dianabuilds/ardents-network/issues/1388#issuecomment-7702892891)
concern physical liability alone. No private payment, peer identity,
authority, lane credit, speed credit or deadline transfers. The payment
stays on the original channel. The local meter must own the exact
period, interface set and directions, and see all chargeable effects
including other users. Never authorize a real adapter on the strength
of a matching test total.

For one period let U be measured usage including the starting floor,
F outstanding future work, T termination, and Q counted traffic submitted
but not yet visible, including uncertain submissions. The ledger includes
Q in Reserved. Before output the owner transfers an exact bounded portion
from F into Q under one journal lease, preserving U + F + T + Q.
A direct request for new physical capacity instead adds to Q only if
it fits alongside existing cover and the watermark. No output before
commit. A matching directional observation moves d from Q into U. The
sum stays constant. A missing response cannot recreate a send permit.
A cancelled portion without proof of non-exposure retains its cover.
An ambiguous transaction stops admission. No time-based refund applies.
The arithmetic applies independently to each counted direction.

The argument requires each actual charge to be covered before it can
happen, no opening backlog without cover, no duplication of an observation
and no accounting gaps on period or interface change. Induction over
serialized admissions and observations then accounts for every outstanding
byte, independent of delivery order. A failure to include even one sender
invalidates the premise. Detecting an excess later cannot undo a grant
made earlier. A measured total below Q cannot prove exclusivity.

### Implementation references

Reviewed on 2026-12-14. [Nym](https://github.com/nymtech/nym/blob/develop/common/credential-verification/src/bandwidth_storage_manager.rs)
checks expiry and available balance before consumption.
[Lanemu](https://gitlab.com/Monsterovich/lanemu/-/blob/main/src/org/p2pvpn/network/bandwidth/TokenBucket.java)
bounds rate credit by a burst size and can charge into a deficit. In
Ardents only pacing may depend on elapsed time. Neither deficit spending
nor a peer balance can authorize physical capacity.
[Linux dynamic queue limits](https://github.com/torvalds/linux/blob/master/include/linux/dynamic_queue_limits.h)
separate enqueue and completion totals. This is a useful accounting
pattern. It supplies no evidence of complete provider coverage.

### Measurements

The [experiment](../../../experiments/r-179-transfer-funding/closed-link/README.md)
uses product 67f622c2a with disposable overlays. The shadow and ledger
snapshots were b3b012216 and 89163d5fa. Rebuilding reproduced the two
binary hashes and launch files. Simulated transaction cuts cover 75
before commit, 150 ambiguous and 75 lost replies. Across 8,192 request
combinations, bypass admitted too much in 1,496 cases, release before
debit in 2,176 and counting the measurement twice refused valid work
in 1,732. These counts are finite examples, not probabilities.

In the Linux shadow check, 954 unreported foreign bytes appeared before
962 bytes still in flight. Taking the greater of measured and submitted
instead of covering both overstated room by 954 bytes. In the positive
case the fixture controlled every sender, included a separate traffic
source and used unfragmented UDP4 with known costs on lo. The ledger
check used 1,200 payload bytes and 28 header bytes per counted direction.
No retransmission, segmentation, reply or unknown outside traffic is
covered by that cost assumption.

At widths 1, 16 and 64, one participant paused after one submission.
The others delivered 0, 960 and 4,032 datagrams over 64 rounds, with
another 64 independent deliveries. Tx and Rx each reached 5,031,116
bytes at width 64. Combined usage was 10,062,232 bytes. Ledger snapshots
at the end of the three directional tests were at most 558 bytes.
This measures serialized file size only. With a 250 ms delay, 2,456
bytes remained covered across close and reopen. The oversized successor
was refused. The exact fitting successor left 1,048,576 bytes free both
before and after delivery. Three child exit tests verified retained
coverage before handoff, refusal during pending write, and durable
directional cover after commit before reply.

At width 64 with 10 ms delay all four variants charged 10,062,232
bytes. These are individual elapsed observations including journal work
and receipt checks, not a network rate benchmark. Handoffs exclude
reservation and observation transactions. The last row directly admits
already prepared packets in one local transaction per round.

| Local scheduling rule | Handoffs or direct admissions | Largest sampled Q, bytes | Seconds |
| --- | ---: | ---: | ---: |
| One datagram | 4,097 | 49,120 | 3.139 |
| Four in advance per participant | 1,025 | 518,216 | 1.338 |
| Sixteen in advance per participant | 257 | 2,406,880 | 0.918 |
| Ready packets only | 64 | 159,640 | 0.794 |

After one delivery from a lost group of sixteen the remaining 36,840
bytes stayed covered on reopen. Ready-only grouping admitted one of two
requests when only one fit. The second progressed after the competing
reservation returned. Each original retained termination cover. The fixture
used no Admission rights. The fixture uses one serial owner and fixed input order. This
does not establish starvation freedom or concurrent multi-process
scheduling. Crash injection tested the handoff path, not every possible
direct-admission failure.

### Disposition

Prefer a bounded drain of already available work at an exclusive local
owner. No wait for a full batch and no speculative group. Real TCP/TLS
and QUIC need a source covering kernel-generated traffic, delayed effects,
retransmissions, incoming traffic and external writers before liability
can move. No such product adapter has been demonstrated. Keep existing
role limits and the normal interface accounting contract. Neither the
experimental schema nor the laboratory packet cost is a product choice.
