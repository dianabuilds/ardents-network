---
id: R-179
title: Does a larger funded JOIN horizon reduce duplex stalls?
status: review
owner: Route
started: 2026-12-22
reviewed: 2026-12-22
---

# R-179 — Does a larger funded JOIN horizon reduce duplex stalls?

## Decision this unlocks

Determine whether to propose a change to the funded horizon of a paid
JOIN. [Selection](https://github.com/dianabuilds/ardents-network/issues/1397#issuecomment-7964735790)
and [prior design, authorization and criteria](https://github.com/dianabuilds/ardents-network/issues/1397#issuecomment-7964786835)
cover one isolated engineering comparison only.

## Current contract

[Scope](../../product/scope.md), [threat model](../../security/threat-model.md),
[JOIN](../../technical/successor-route-join.md) and
[ADR-0143](../../adr/0143-separate-receive-limits-replay-and-paid-join.md)
retain the exact initial pair of 256 KiB ends. An offer requires payment on
the local JOIN and both parents. Rendezvous grants the minimum including
both local accounts. Each control and each BYTES header still costs money.
Connection receive space, replay capacity and an ACK cannot fund a grant.

## Hypotheses

- H1. A fixed 384 KiB of funded work with renewal at half leaves enough
  additional bytes during the feedback cycle to reduce sender stalls.
- H2. Writer pressure, Connection or other constraints dominate even
  when the paid horizon increases.
- H0. Neither transport shows a sufficient benefit within the resource bounds.

## Evaluation criteria

Require three usable duplex transfers per revision and transport, with
no more than six attempts per cell. Before and after each transfer the
direct TCP reference must satisfy max/min ≤ 1.10 in both directions
before rounding. Exclude instrumented transfers. Compare medians and
ranges separately per transport. Require both directions and the common
rate to improve, with the slower direction gaining more than its baseline
range and spending less time blocked for GRANT. Reject a clean performance
claim if the median worst gap, Endpoint CPU seconds per MiB or peak RSS
exceeds the corresponding baseline maximum. Report the cost in the
separate Route driver and workers too. Reject lost bytes, overcommitment,
early release or any bypass of spend, authority or termination checks.

## Evidence plan

### Primary sources

Consulted on 2026-12-22.

- [Tor FlowCtrl=2](https://spec.torproject.org/tor-spec/congestion-control.html)
  times a data trigger through the returning SENDME. A JOIN grant can
  also wait on a second independent offer and local funding.
- [Yamux v0.1.2](https://github.com/hashicorp/yamux/blob/v0.1.2/spec.md#flow-control)
  uses per-stream increments with an initial 256 KiB. JOIN has cumulative
  ends and a shared paid hierarchy.
- [quic-go v0.66.0](../../../third_party/quic-go/flow_controller_base.go)
  can enlarge its receive window subject to consumption over time,
  smoothed RTT, a cap and owner approval. The carrier cannot infer what
  the two paid parents can afford.

### Experiment

Run the same synthetic 33 MiB each way over installed endpoints with
real UTC, the same isolated pair and fixed placement. Alternate TCP/TLS
and QUIC. Control the five executable hashes on both machines. Keep
Connection v4, DATA sizes, Worker, transport settings, lane framing,
parent windows and reservation limits fixed. Compare against the first
stage's exact candidate. Repeat once separately per cell with only
bounded local timing aggregates. Measure from selection of an advancing
send offer until a grant reaches its target, account for outstanding
targets, and count actual stalls separately. These times overlap
physical writes. Never sum them as CPU or interpret them as pure RTT.

### Failure scenarios

A mixed peer must fail the inner protocol check. Refuse an incorrect
initial end even if one side is correct. Validate a one-byte body,
outstanding commitments in both directions, low water, a saturated
credit ring, shared parents and recovery on the original owners. Never
supply a new path identifier. Retain no payload or per-event trace in
the report. Use the operator exception only for the admitted series.

## Options

- Keep 256 KiB. This is the only maintained profile and has the lowest
  reservation cost of the options considered.
- Test 384 KiB with renewal at 192 KiB. A single compile-time choice
  separates the amount in flight from the renewal fraction. Separate
  inner protocol selection prevents silently reinterpreting an old end.
- At 512 KiB three paid sides on Entry need 19,572,120 bytes before
  extras, already above the 16 MiB admission limit.
- Earlier renewal at the same horizon would require a new bound on
  simultaneous control obligations. Adaptive growth additionally needs
  independent authorization of each maximum, evidence of benefit and
  a review of peer-visible behavior under manipulated timing. Neither
  is selected for this comparison. No new dependencies or user controls.

## Findings

- **Sourced fact.** The [budget derivation](../../adr/0143-separate-receive-limits-replay-and-paid-join.md#complete-admission-budget)
  charges at least 17 bytes per BYTES frame. For 393216 bytes the two
  parent bounds per direction are 1272170 and 2151123. The return ceilings
  are 91 and 118. Maximum side claims are 851968, 2613516 and 4383058.
  With floors and shared work, admission requires 868352, 4727052 and
  6496594 for a single side. Entry with three needs 15262710 before
  extras. Passing the money test alone never authorizes a third side.
- **Measurement.** In the [exported checks](../../../experiments/r-179-join-window/README.md)
  the full reservation for two sides with Stock fails before OPEN.
  The length records grow from 61836 to 92702 bytes, putting that
  combination 19246 bytes over the queue cap. Two Responder sides fit,
  as does one issuing side with Stock. Queue claims and process RSS
  measure different costs.
- **Measurement.** The [fresh baseline](https://github.com/dianabuilds/ardents-network/issues/1397#issuecomment-7966275751)
  yielded three usable runs per transport. The measured grant turnaround
  includes work on both sides and at Rendezvous.
- **Measurement.** The [measured export](https://github.com/dianabuilds/ardents-network/commit/055d9fd6fdddbb740529de419b8d8b6c69ccc8cd)
  and the base each yielded three usable transfers per transport.
  [All observations](https://github.com/dianabuilds/ardents-network/issues/1397#issuecomment-7967747733)
  include the four diagnostic transfers, an excluded QUIC transfer
  (10.1% direct reference drift), a baseline timeout and a preflight
  failure. Each of 17 complete transfers delivered the expected content
  both ways, with two initial JOIN admissions, four accepted refills
  and zero retained reserve. Both leases were released after each run.

[Comparable medians](https://github.com/dianabuilds/ardents-network/issues/1397#issuecomment-7967752020)
are measurements from 256 to 384 KiB. Speeds are MiB/s by recipient.
Common rate divides 66 MiB by the timed connection and exchange phase.
Each direction's rate uses its own first and last payload bytes.

| Carrier | Reader | Publisher | Common | Endpoint groups, CPU s/MiB | Peak Endpoint RSS, Reader / Publisher MiB |
|---|---:|---:|---:|---:|---:|
| TCP/TLS | 3.28 → 3.56 | 3.65 → 5.19 | 5.395 → 5.558 | 0.1459 → 0.1427 | 161.84 / 167.34 → 162.26 / 167.47 |
| QUIC | 2.66 → 2.39 | 2.77 → 2.83 | 4.576 → 4.177 | 0.1781 → 0.1753 | 163.44 / 167.52 → 163.08 / 165.36 |

- **Measurement.** TCP/TLS gained 0.28 MiB/s to Reader against a baseline
  range of 0.56. Publisher rates ranged from 3.40 to 5.21. The median
  time from Publisher's last received byte to CLI exit went from 1.64 to
  3.41 s. The median maximum Publisher gap reached 112.2 ms against a
  baseline maximum of 106.4 ms. Both RSS medians exceeded their previous
  maxima by less than 0.5 MiB. QUIC slowed in the Reader direction in all
  three comparisons. Median maximum Reader gap rose from 64.6 to 107.3 ms.
- **Measurement.** Each baseline sender completed 265 advancing offer
  timings. Each variant sender completed 175 on TCP/TLS or 176 on QUIC,
  with one target still outstanding at termination and no dropped
  observations. For Publisher sending to Reader, the mean time to full
  coverage rose from 69.1 to 104.7 ms on TCP/TLS and 64.2 to 120.0 ms
  on QUIC. Time actually blocked awaiting a usable grant fell from
  8.18 to 7.80 s and 4.69 to 3.90 s respectively. QUIC Publisher time
  inside frame writes increased from 6.54 to 8.70 s. The sampled parent
  CREDIT waits recorded zero events. Each cell has one diagnostic run.
- **Inference.** A larger horizon reduced the number of renewals, yet
  full coverage took longer. Shorter grant stalls did not suffice for a
  faster duplex. The QUIC write path warrants inspection. The samples
  cannot assign the delay to a specific layer, scheduling or the network.
  The two revisions ran sequentially on one pair. Neither a general
  causal effect nor a production qualification follows from this series.

## Recommendation

Keep 256 KiB. Neither transport met the registered test. Confidence is
high in that decision for this experiment and limited for other paths.
The strongest counterargument is higher Publisher throughput in two
TCP/TLS runs with lower CPU cost per MiB. The slower leg still limits
completion and the queue deficit would need a separate design.

## Disposition

Ready for review within [the selected issue](https://github.com/dianabuilds/ardents-network/issues/1397).
Retain the isolated export for reproduction pending review. No ADR,
activation, integration or installed change. The operator exception ended
with the series. A further paid experiment requires its own authorization.
