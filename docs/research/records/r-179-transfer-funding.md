---
id: R-179
title: How should a live transfer pay for work and bound physical resources?
status: active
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
