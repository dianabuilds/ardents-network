---
id: R-177
title: Admission without a participant calendar
status: completed
owner: Product Owner and Codex
started: 2026-12-11
reviewed: 2026-12-12
---

# R-177 — Admission without a participant calendar

## Decision this unlocks

**Product Owner clarification, 2026-12-12.** A provisioned participant with
current service access can start a file transfer at any instant, including
after a long idle period. A healthy authorized transfer runs to authenticated
completion irrespective of file size or elapsed time. The participant issues
the ordinary command once. They need no calendar, manual refill or repeat of
the command. The [contract submitted for approval](#contract-submitted-for-approval)
specifies automatic start, same-Connection renewal and recovery.
The [earlier two-hour proposal](#two-hour-comparison-candidate) is retained
as a comparison case.

## Current contract

- **Sourced fact.** A separate offline Admission Authority signs finite
  permissions. Each holder is scoped to one Isolation Context or Publisher
  role, with independent keys and permission IDs. The grant, holder proof and
  blind request stay at issuance. The receiving duty verifies and durably
  spends its own token before accepting work. Local capacity remains a separate
  condition. [Glossary](../../../CONTEXT.md#addressing-and-naming), [private Admission](../../technical/private-admission.md#actual-authority-and-provisioned-inputs)
- **Sourced fact.** Permission v1 and the Vault ceremony use an aligned UTC
  hour. The signed profile carries common keys per class and hour, within its
  own validity. Endpoint loss erases its volatile holder; a subsequent context
  requires independent approval under the current contract. The integrated
  Issuer slice at `c8d1a1133` ages its duty debit over a rolling 60 minutes
  from an accepted Network observation after sync. That slice leaves the
  permission, Vault allocation, cold-start and token-verification boundaries
  in place. [Permission grammar](../../technical/private-admission.md#canonical-signed-permission), [profile grammar](../../technical/protected-route-protocol.md#authenticated-closed-profile), [integrated Issuer ledger](https://github.com/dianabuilds/ardents-network/blob/c8d1a113320c9c0c1c3600e732fbf2d8584a4254/docs/technical/successor-admission-ledger.md)
- **Sourced fact.** Control, Forward and Publication authorize different
  finite work. Current limits include Control at 64 KiB and 30 s, Forward at
  32 MiB and 1,800 s, and Publication at 1 MiB and 600 s. Each receiving duty
  limits signature verification to 128/s and four concurrent checks. An active
  paired JOIN can replenish each side's bytes on the original lane. Its
  original expiry, accounting, peer and EOF survive.
  Connection recovery authenticates the same Target, Instance and publication
  within the original deadline. A full Endpoint restart or recovery after the
  admitted Connection ends needs a separate continuity contract. [Admission classes](../../technical/private-admission.md#resource-classes-and-admission), [ADR-0135](../../adr/0135-continue-byte-transfers-across-admitted-connections.md), [workload lifecycle](../../product/protected-service-workload.md#visible-failures-and-local-lifecycle)

## Original hypotheses for finite provisioning

- **H1.** Finite offline allocation across a declared horizon, common
  authenticated key coverage and separate receiver pacing remove the
  participant's clock dependency while preserving the present trust boundary.
- **H2.** Automatically preparing the existing hourly Permissions and
  migrating stock at each boundary delivers the same outcome at lower
  compatibility cost, including a cold start and an Issuer restart.
- **H0.** A supported start or continuation needs a new online authority,
  broader restart rights or weaker privacy. In that case constrain the
  declared horizon or return the authority change for decision.

## Evaluation criteria for the finite candidate

| Criterion | Falsifier |
| --- | --- |
| Provisioned cold and warm starts | An eligible start needs a fresh offline ceremony, a wall-clock wait, an operator-installed token or a new selection solely because a key or hour changed within the promised horizon. |
| Finite rights | Durable allocation exceeds a role or authority cap. A repeated grant request, renewed key, new listener, canceled operation, ambiguous write or restart creates budget. One token admits work twice. |
| Useful work under load | Pending or unauthorized work displaces established work or consumes the reserved termination/control capacity. Any queue, verifier, journal, byte reserve or physical lifetime exceeds its declared bound. A full role hangs or reports success. |
| Authority and recovery | Rolled-back or conflicting state or unavailable Time Confidence allow new work. An Issuer issues under an expired or known withdrawn Permission, or a receiver accepts a token outside authenticated key validity or withdrawal. Recovery opens an unauthenticated path, redelivers acknowledged bytes or extends the original Connection deadline. |
| Role-local privacy | An ordinary spending receiver learns a Permission, holder or cross-context handle from the protocol. The Issuer learns the intended receiver or Service Target from its issuance transcript. Private identifiers escape into State, availability checks, shared logs or telemetry. |
| Operability | The C0 path adds a required per-request remote coordination service, depends on staffed handovers, or misses the existing ready-Endpoint 64 KiB p95 limits of 3 s cold-target and 1 s warm new Connection. Report full bootstrap separately. [Current workload gate](../../product/protected-service-workload.md#acceptance-and-limits) |

The role-local claim concerns protocol fields and retained observations
available to each ordinary role under the pinned deployment and independent
holder and stock ownership. It can be checked with per-role traces and
two-context comparisons. Custody can know its own provisioning recipients.
Timing, volume, sparse cohorts, a common effective controller, collusion,
and compromised Endpoint or roots remain outside the field-separation
result. [Threat model](../../security/threat-model.md#whole-system-protection-review), [C0 claim limits](../../product/scope.md#claims-withheld-from-c0), [retention rules](../../technical/private-admission.md#retention-and-public-extension)

## Evidence plan

### Primary sources and findings

Sources accessed 2026-12-11, Asia/Colombo. The findings below distinguish
specification and observed project records from the design inferences.

- **Sourced fact.** Privacy Pass separates attestation, token issuance and
  redemption. The Origin trusts its Issuer, and the Issuer trusts its
  Attester. The RFC treats role placement, timing and token/key metadata as
  relevant to linkability. Public verification and blind issuance are
  mechanisms for proving a right. The redemption scope still determines
  where shared spend state is required. Ardents already uses the RFC 9578
  blind RSA request grammar inside its own Admission protocol. [RFC 9576 §§3–4, 6](https://www.rfc-editor.org/rfc/rfc9576.html#section-3), [RFC 9577 §2.1.1](https://www.rfc-editor.org/rfc/rfc9577.html#section-2.1.1), [RFC 9578 §6](https://www.rfc-editor.org/rfc/rfc9578.html#section-6), [Ardents issuance](../../technical/private-admission.md#issuance-ambiguity-and-spending)
- **Sourced fact.** RFC 2697 gives a rate-and-burst meter. Envoy documents
  independent local limits and a separate fleet limit with a shared service;
  the local limit can reject traffic before that service is called.
  Kubernetes API Priority and Fairness limits concurrent work, uses bounded
  queues and distinguishes flows by configured request attributes. Ardents
  can borrow work-class isolation and bounded refusal. User/account flow
  identifiers would violate its Admission privacy constraint. [RFC 2697 §§2–3](https://www.rfc-editor.org/rfc/rfc2697.html#section-2), [Envoy Gateway](https://gateway.envoyproxy.io/docs/concepts/rate-limiting/#combining-global-and-local-rate-limiting), [Kubernetes](https://kubernetes.io/docs/concepts/cluster-administration/flow-control/)
- **Sourced fact.** Balegas et al. demonstrate partitioning a numeric
  allowance into independent replica rights, with operations bounded by the
  rights held locally. This is a useful model for disjoint issuance reserves
  and explains why capacity on an unreachable sibling cannot be assumed
  available. Delivering it across hostile duties would still require an
  explicit authority and spend protocol. [Bounded Counter §§II–III](https://arxiv.org/html/1503.09052v1#S3)
- **Sourced fact.** RFC 9578 permits staging multiple issuer keys with a
  not-before time and a common preference order. RFC 9576 identifies the
  privacy cost: observers can group clients by the configuration they used.
  That supports a common schedule with few simultaneous generations. The
  proposed 30-minute generation is an Ardents exposure choice. [RFC 9578 §4](https://www.rfc-editor.org/rfc/rfc9578.html#section-4), [RFC 9576 §6.2](https://www.rfc-editor.org/rfc/rfc9576.html#section-6.2)
- **Sourced fact.** The tus upload protocol uses a receiver-reported offset
  and rejects a mismatched continuation before modifying the upload. The
  transferable idea is agreement on accepted progress. An Ardents full-restart
  transfer would still need authenticated, bounded checkpoints tied to the
  same authorized snapshot and local operation. [tus 1.0 core protocol](https://tus.io/protocols/resumable-upload#core-protocol), [ADR-0135](../../adr/0135-continue-byte-transfers-across-admitted-connections.md)
- **Measurement (reported).** T49 reproduced Allocation consuming 4,096 + 1
  rights through a boundary one second apart and after a forward wall-clock
  step in the controlled Vault profile. It located the offline time gap.
  This record did not rerun those profile-specific checks. [T49 Allocation receipt](https://github.com/dianabuilds/ardents-network/issues/1248#issuecomment-7629049758)
- **Inference.** A calendar counter can admit two full quotas close to its
  boundary. A rolling limit of 65,536 in any 60 minutes permits an immediate
  burst of 65,536 and holds it until enough debits age out. It needs bounded
  recent history and an authoritative elapsed-time basis across restart. A
  token bucket of burst `B` and rate `r` accepts up to `B + rΔ` over interval
  `Δ` starting full. At `r = 65,536/hour`, any `B > 0` allows more than 65,536
  credits in an hour if demand is sustained. A bucket fits pacing under its
  own envelope. Durable limits preserve their budget across restart. An
  offline approved reserve bounds total work without calendar-based refill.

### Experiment and failure scenarios

No new experiment was run. Before coding, define the candidate's total per
role and duty, maximum authorized horizon, clock uncertainty/freshness limits,
and cold-start and in-flight headroom. Run independent synthetic controls
against real durable owners on a frozen old and new artifact. Use disposable
local roots and an installed two-Endpoint Ubuntu pair for each selected Carrier
profile. Vary the time around `HH:00`, each common key handover, grant expiry and
accepted State invalidation. Cases must include:

1. Test a cold Reader and Publisher on each side of a boundary and a healthy
   transfer that needs a genuine refill during handover, with Bootstrap already
   consumed. Verify exact bytes and SHA-256, the original healthy JOIN, one
   authenticated Terminal, and zero retained reservations after join. Include a
   still-valid eligible paid acquisition path and a no-path denial control.
   Restart the whole Endpoint under the candidate's unopened preapproved
   inputs and require a fresh admission, context and stock.
2. Race the last available allocation and spend; attempt a repeat on all
   listeners of the binding. Lose a committed response, reopen, retry the exact
   request and a changed one, and interrupt each durable barrier. Measure zero
   excess reservations, zero duplicate spends and exact authorized replay.
   Include stale clocks, conflicting State, duty replacement and stale roots.
3. Fill pending work, queue bytes and storage within the supported bounds while
   an existing transfer makes progress and can terminate. Record CPU, memory,
   crypto concurrency, queue depth, retained bytes, refusal latency and the
   separate cold/warm throughput and startup distributions. Compare role-local
   traces, key cohorts, failure outputs and restart events using two independent
   contexts; preserve the traffic-correlation limitation.

## Options

| Option | Fit and principal cost |
| --- | --- |
| Fixed UTC or rolling hourly allocation | The fixed bucket is simple and allows a synchronized double burst. Rolling smooths the allowance across `HH:00` but still needs independent time across restart, safe aging and bounded storage. Either leaves Permission v1 and token-key validity to solve. Useful only where an exact time-based aggregate is itself required. |
| Preapproved inventory of current hourly permissions | Preserves more grammar. The current Vault would have to accept future authorizations, and the Endpoint needs an eligible cold path and common verification coverage. Carry a finite aggregate across the full inventory or advance provisioning multiplies the reserved stock. This is a bounded compatibility option if it passes the no-gap, revocation and restart controls. |
| Offline non-refilling grant scoped to one holder and role | Cap the whole entitlement at approval. It decouples calendar peaks from participant startup and leaves the Issuer's aggregate enforcement intact. Needs a deliberately chosen approval horizon, authenticated common key coverage, conservative revocation, and a changed grant contract. Unused allocation ties up capacity until independently safe retirement. |
| Local pacing and concurrency, shared fleet accounting, or disjoint rights | Local bounds protect each role at low operational cost. Identity-free classification provides class isolation without per-person fairness. A shared service can enforce an otherwise required global invariant but adds a coordination dependency and sensitive observations. Disjoint signed rights can preserve a declared sum and local spend ownership, at the cost of unavailable capacity on partitions and explicit, safe reassignment. The present single Issuer binding and receiver-local spend remain sufficient for the proposed scope. |

## Earlier recommendation for finite provisioning

Advance **H1** as a bounded C0 design, with medium confidence in the shape
and no installed evidence for the candidate. Keep the next step small enough
for the current operators:

1. Allocate a finite per-class total in Custody to each independent holder
   and reserve it durably before signing. Opening the normal Endpoint path
   consumes preapproved rights within an explicit authorization horizon.
   Allow protected persistence for unopened preapproved Permission inputs.
   A cold restart opens a fresh admission for a separate context under its
   own preapproval. Active holders and stock remain volatile.
   Preserve one Issuer ledger per binding and one spend owner per receiving
   duty. Provisioning may renew the finite authorization explicitly. Time
   alone creates no grant, and rights with uncertain disposition remain charged.
2. Make the common accepted key schedule cover the supported horizon, with
   issuer/receiver agreement and bounded overlap where needed. Bind updates to
   existing pinned Network/State and the exact duty/profile authority. Reject
   missing, stale or conflicting coverage. Test a paid early preparation with
   an eligible existing Control as well as the bounded cold bootstrap. An old
   token retains its original validity. Reachability of the next key window
   cannot depend on first spending a token only obtainable in that window.
3. Keep receiver-local rate, burst, concurrency, queue and provider limits.
   Protect control and established work with separate finite reservations.
   Keep the sliding Issuer duty cap where the accepted contract requires it.
   Retire exact-retry and spent data only when its last eligible operation is
   demonstrably beyond the accepted time and ambiguity margins, preserving
   durable floors. Then qualify the actual installed startup and refill.

The strongest objection is that one long horizon increases outstanding
allocation and the possible life of already issued stock. After a specific
Permission is withdrawn, a blind token already in circulation carries no
Permission ID for a receiver to revoke individually. The design must quantify
residual exposure, stop new issuance on authenticated withdrawal, and use a
bounded acceptance lifetime or a broader duty/key withdrawal under current
authority. A partition can delay learned revocation within the accepted
freshness limits. If the required bound cannot be met, retain a shorter
preapproved horizon or reopen the design. [Privacy and partition limits](../../security/threat-model.md), [current issuance and spending rules](../../technical/private-admission.md#issuance-ambiguity-and-spending)

The Product Owner needs to select the provisioning horizon, outstanding
rights budget, and revocation exposure and scope. Full file continuation
after Endpoint/process loss is adjacent to the agreed cold admission.
It needs a separate Connection/Publication decision covering checkpoint
integrity, retention, revocation and snapshot ownership. Switching Carriers
for one interrupted file also requires a decision under the accepted Carrier
policy. [C0 scope](../../product/scope.md#product-core), [Carrier boundary](../../security/threat-model.md#current-closed-release-transport-boundary)

## Two-hour comparison candidate

**Proposal of 2026-12-11, superseded as a product recommendation.** Choose H1 for accounting and reuse the
independently signed, one-hour holder Permissions from H2 for issuer-facing
privacy. Give the participant **two hours of start coverage with one full
Endpoint restart**. Custody reserves the entire inventory before the first
signature leaves the Vault. Neither elapsed time, a new holder, a key change
nor a restart returns any of this allocation. Within that finite inventory
the Endpoint selects the current Permission automatically. An already accepted
transfer keeps its paid bytes and original deadline through either handover.
The guarantee of further bytes requires eligible stock or a funded issuance
path, live authority and receiver capacity.

### What dev actually enforces

Read-only comparison against remote `dev@c8d1a113320c9c0c1c3600e732fbf2d8584a4254`.
The [issue and pause](https://github.com/dianabuilds/ardents-network/issues/1248)
and [merged Issuer PR](https://github.com/dianabuilds/ardents-network/pull/1249)
agree on the following boundary.

| Owner | Observed on that commit | Candidate decision |
| --- | --- | --- |
| Custody / Allocation | The Vault signs only the current aligned hour. Allocation discards other hours when deciding and enforces 4,096 User, 16,384 Publisher and 65,536 aggregate per Authority record. | Keep the signed class maxima, role partition, exact request commitment and encrypted commit-before-signature. Admit future requests for a finite approved set. Keep all obligations charged, including unopened and ambiguous ones. |
| Issuer | One exclusive binding charges the whole blind batch before signing. A post-sync Network observation seals each first debit. Exact eligible retry uses the retained result. | Keep **65,536 token debits per Issuer duty in (t−60 min,t]** on its accepted time and floor, across listeners, Permissions and key generations. Keep the per-Permission class balance and two Bootstrap batches. Rotation must reopen neither the ledger nor the budget. |
| Stock / Network / Receiving | Stock derives the current UTC hour. Profile validation requires 1–6 aligned hours and three distinct common keys per hour. The challenge includes the profile digest and aligned window. | Retain the independent hourly holder and existing blind RSA construction. Version the signed key inventory, batch/challenge generation binding and selection at both ends. Install one immutable schedule on fresh roots for this slice. |

[Allocation decision](https://github.com/dianabuilds/ardents-network/blob/c8d1a1133/internal/domain/admission/allocation/request.go), [Allocation limits](https://github.com/dianabuilds/ardents-network/blob/c8d1a1133/internal/domain/admission/allocation/journal.go), [Issuer ledger](https://github.com/dianabuilds/ardents-network/blob/c8d1a1133/docs/technical/successor-admission-ledger.md), [Stock](https://github.com/dianabuilds/ardents-network/blob/c8d1a1133/internal/domain/admission/stock/permission.go), [profile validation](https://github.com/dianabuilds/ardents-network/blob/c8d1a1133/internal/domain/admission/issuerprofile/cohorts.go), [challenge](https://github.com/dianabuilds/ardents-network/blob/c8d1a1133/internal/domain/admission/token/challenge.go)

The exact trailing-hour guarantee has a purpose at the shared Issuer. It bounds
new cryptographic issuance under one duty across unrelated grants. No C0
participant journey requires Custody to regenerate an allowance after exactly
3,600 seconds. Replace that part of #1248 only upon approval. A finite reserve
can enforce its sum even if the Vault reopens after a forward clock step.
For the candidate, exhaustion requires explicit new offline approval against
remaining Authority capacity. Do not recycle the candidate's signed commitments
on an offline clock or fund a new envelope from evidence of a recipient's
claimed spend. Longer-lived recycling needs evidence that the last possible
use and ambiguity interval ended. Receiver pacing, outstanding spend records
and physical leases retain their own bounds. A rate/burst meter fits local
pacing and cannot prove the Issuer's exact trailing sum. [Issuer time limitation](https://github.com/dianabuilds/ardents-network/pull/1249), [RFC 2697 §3](https://www.rfc-editor.org/rfc/rfc2697.html#section-3)

### Parameters of the comparison candidate

**Horizon assumption.** Two adjacent common UTC hours give the smallest
whole-hour fixture that exercises a genuine Permission successor. Everyone
can start at any eligible instant in that published interval; provisioning
specifies its absolute end. For each role prepare one primary and one spare
independent single-use input for each hour. Four inputs per role cover a
start, one crash at any point, and the subsequent hour change. This is a
candidate service level, not a measurement of how often an operator should
provision participants.

**Outstanding rights assumption.** Use the exact class vectors configured for
the installed large-transfer profile as the first upper bounds. A right is
one potentially issuable token. Count the whole signed maximum as outstanding
from approval, even after issuance, spend, expiry or uncertain activation in
this run. This conservative accounting also bounds simultaneously redeemable
stock without joining the receiver's spend history back to a holder. The table
covers one Reader and one Publisher for the whole candidate, across both
hours, all listeners, and both primary and spare inputs. [Installed fixture](https://github.com/dianabuilds/ardents-network/blob/c8d1a1133/tests/e2e/endpoint/dual_installation_request.go)

| Scope | Control rights | Forward rights | Publication rights | Total rights |
| --- | ---: | ---: | ---: | ---: |
| One Reader input | 128 | 96 | 0 | 224 |
| One Publisher input | 96 | 96 | 8 | 200 |
| All four Reader inputs | 512 | 384 | 0 | 896 |
| All four Publisher inputs | 384 | 384 | 32 | 800 |
| Single Authority candidate ceiling | **896** | **768** | **32** | **1,696** |

The role sums fit 4,096 and 16,384 even if all four inputs count at once.
Apply each class ceiling and each role/aggregate bound atomically to competing
or overlapping requests; no borrowing between classes. The maximum nominal
Forward exposure is 768 × 32 MiB = 24 GiB of receiver-accounted work across
the set. Parents, both sides, frames and refill position also consume credit.
That figure predicts neither deliverable file size nor simultaneous memory.
Measure actual first debits, abandoned stock and peak eligible stock privately
per class in the two-Carrier trials before tightening these ceilings.
In the prior 33 MiB installed trials, successful runs recorded two original
JOIN admissions, two refills and zero retained JOIN Hosting bytes. One TCP
trial delivered the byte count but failed the authenticated Terminal exchange.
Those counts cover the JOIN only; multiplying them alone would omit the paid
parents, Control and Publication. Reported local R-175 installed measurements of the earlier artifact.

**Withdrawal exposure assumption.** Use common 30-minute generations for all
three classes, with changeovers at UTC :17 and :47. For nominal interval
`[s,e)`, permit issuance on that key in `[s,e+60 s)` and redemption in
`[s,e+120 s)`, clipped to the signed coverage and all earlier authority
limits. Prefer the successor from its start. The 60 s issuing overlap and
120 s redemption tail are trial settings; they leave multiple 30 s Control
operation lifetimes to acquire successor stock. Two hours intersect five
generations, hence 15 common keys, within the current 18-key size bound.
Keep one State-authenticated profile digest for the whole transfer and include
the exact class, generation, full SPKI/KeyID, issue and redeem intervals under
the pinned Network, Node and duty. A receiver selects exactly one signed
cohort. A conflicting schedule or rollback fails closed. Check encoded size
against the existing 64 KiB bound. [Profile bounds](https://github.com/dianabuilds/ardents-network/blob/c8d1a1133/internal/domain/network/closedprofile/profile.go)

**Arithmetic check.** Enumerating each of the 7,200 whole-second positions
in the proposed horizon gives at least one issuable generation at each
position and at most two redeemable generations per class. The check tests
`s ≤ t < s+1,860` and `s ≤ t < s+1,920` respectively, for nominal starts
at −780, 1,020, 2,820, 4,620 and 6,420 seconds relative to the hour.
These are schedule facts; installed acquisition latency and time uncertainty
still need the controls below.

An **already issued, unspent** token has at most **1,920 s (32 min)** left
to start work after its Permission is withdrawn: earliest issue at `s`,
last redemption strictly before `s+1,800+120 s`. A blind receiver cannot
selectively cancel that Permission's tokens. A learned full key/duty withdrawal
denies the whole affected cohort earlier. Custody can authorize a
Permission-specific withdrawal to the Issuer alone, bound to the original
grant/duty and committed under a monotonic floor before acknowledgement.
Recheck around debit, signing and exact replay; retain debits on refusal.
Keep Permission IDs out of public State. A revoke of a provisioned set must
cover every still-usable primary and spare ID privately at the Issuer.
Before delivery of that withdrawal a partitioned Issuer with still-current
authority may issue up to the signed remainder until grant expiry. From an
offline operator's decision there is no instantaneous stop guarantee. For this
set the conservative upper bound for *later issuance and redemption* is the
remaining approval horizon plus 32 min, further clipped by signed coverage.

Redemption can buy work after the last eligible spend. From withdrawal,
the conservative outer bounds for work bought by an *already issued token*
are 1,950 s Control, 3,720 s Forward and 2,520 s Publication. Work already
admitted at withdrawal has at most its original 30/1,800/600 s respectively.
Explicit Connection/Publication revocation, resource loss and earlier safety
deadlines retain their own effects. The 1,920 s physical-time bound requires
credible time bounds on both Issuer and Receiving: require the entire
confirmed interval inside key validity (`lower ≥ start`, `upper < end`) at
the last effect check. Uncertainty consumes usable time. The existing 2 s
agreement check and a same-kernel mtime alone cannot establish that elapsed
time under a correlated clock step. Qualify with independent evidence or
report the bound only in accepted Network time. [Network time](https://github.com/dianabuilds/ardents-network/blob/c8d1a1133/docs/technical/successor-network-state.md#model-and-invariants), [work lifetimes](../../technical/private-admission.md#resource-classes-and-admission)

### Ordinary operations and ownership

1. **Start and restart.** The Endpoint verifies current Network authority,
   time, role and signed input, then exclusively commits and flushes its
   irreversible activation mark before any holder use. Only unopened inputs
   have protected persistent secrets. Activation consumes an input even if a
   crash makes delivery ambiguous. Erase or render its protected secret
   inaccessible on reopen. Never restore active keys, blind state or stock.
   A genuine cold Source can spend the two original Bootstrap batches for
   Forward and issuer Control. A full Endpoint restart opens a fresh context
   with a distinct precharged input; worker restart with a surviving Endpoint
   retains the existing owner. This grants fresh Admission only. Publication
   credentials, immutable snapshots and interrupted file recovery keep their
   separate contracts. [Approved restart](https://github.com/dianabuilds/ardents-network/issues/1248#issuecomment-7624020907)
2. **Rotation and handover.** For a live transfer retain a paid route to the
   Issuer and eligible issuer Control. During the overlap spend old Control on
   the authenticated child to obtain successor Control and then Forward for
   actual demand. All generations use the same remaining Permission class
   balances and Bootstrap count. At Permission expiry fence the old holder's
   pending issuance, activate the independent preapproved successor, and pay
   for the ordinary exchange from still-valid context-owned Control. Retain
   eligible tokens for that original context only, until spend or their signed
   end. Only the successor's own precharged balance becomes usable. A live
   Source receives no extra Bootstrap. An idle Endpoint with a retired Source
   and expired stock can make a fresh cold opening with an eligible unopened
   input. Loss of every paid acquisition path on a live JOIN is a bounded
   refusal. Test it alongside the healthy rotation.
3. **Spend on the original JOIN.** Charge the request to the old allowance,
   bind lane zero to the original TLS exporter, HELLO, receiver, side and
   purpose. Secure configured Hosting, durably spend Forward once, and
   restore only that side's balance to 32 MiB at the request's accounting
   position. Concurrent bytes, parent debits, peer, EOF and original deadline
   survive. A lost ACCEPT burns the spend and retires an ambiguous exchange.
   An exhausted grant stops new issuance; still-eligible issued tokens and
   already paid bytes remain usable within their own limits. Report which
   local action can help (new offline approval, restore authority/time, or
   retry after local capacity frees). No retry extends a deadline. [ADR-0135](../../adr/0135-continue-byte-transfers-across-admitted-connections.md#funding-an-active-join)
4. **Replay and privacy.** Keep quota confirmations, exact response bytes,
   presentation marks and receiver spends at their separate owners. Preserve
   each through same-root reopen. Keep the candidate history for the run;
   a full bounded journal refuses before new work. Later retirement requires
   a persisted floor beyond the last eligible generation, exact replay and
   live ambiguous operation, including the receiver's existing 60 s cleanup
   margin after last eligible redemption. Exact response delivery requires
   the original binding, request, kind and deadline, a current Permission and
   an eligible issue interval on the original key. Once that interval closes,
   even an exact retry refuses and the debit remains. One Authority knows
   its recipients. The Issuer
   sees an independent holder per context/hour and the blinded class batch.
   Each receiver sees its own challenge and shared cohort. No set ID,
   installation, Target or JOIN handle is added to issuance or shared
   telemetry. Test separate role transcripts for two contexts; common timing,
   sparse cohorts, collusion and host compromise remain limitations.
   [Privacy Pass architecture](https://www.rfc-editor.org/rfc/rfc9576.html#section-6)

### Acceptance boundary for the first slice

Extend the existing installed binary-file continuation driver. Run its normal
publish/connect commands on two installed Ubuntu x86-64 Endpoints once per
selected Carrier, on the identical candidate revision with pinned artifacts.
Each invocation starts immediately at a specified test time. Supply coherent
wall, monotonic and independent observation inputs to the isolated deployment,
and sign genuine inputs for those times. Advance around observed protocol
events, preserve elapsed I/O deadlines and run all normal authority checks.
Report the invocation, clock script, artifact digests, old-build negative
control and per-Carrier outcomes. No new installed result is claimed here.
[Existing driver and commands](https://github.com/dianabuilds/ardents-network/blob/c8d1a1133/docs/development/testing.md#installed-stream-throughput)

| Case | Pass condition |
| --- | --- |
| Arbitrary start | Sweep eligible minutes with controlled owner clocks; exercise real cold Reader and Publisher at :59:59, :00:01 and mid-hour. Start with unused inputs after an idle interval and at the last eligible minute. Commands need no operator action. At horizon end new issuance refuses; verify the exact remaining paid bytes and deadline on existing work. |
| Healthy transfer and successor | Send the installed 33 MiB binary workload with reverse traffic; force actual charged demand across a :17 or :47 rotation and separately across Permission expiry. Both Bootstrap batches have been consumed. Prove paid successor issuance on each side, exactly two initial JOIN admissions, same TLS/peer/lane per side, independent Forward debits, matching directional byte digests and EOF, one authenticated Terminal outcome, successful command exits and zero retained reservations after join. A matching SHA alone fails. |
| Conservation | Race the last class right, overlapping future sets and two activators. Repeat approval after more than 60 min, lose a committed issuance response, kill/reopen around activation, debit, seal, result, presentation and spend. Exact eligible retry returns identical bytes and one issuance debit; changed requests and cross-listener duplicate spends refuse. A new physical Control costs a fresh token. A full Endpoint restart spends a distinct unopened input; a second restart with no spare reports exhaustion. |
| Withdrawal and time | Withdraw a grant just after first issue; try old/new keys at every issue/redemption cutoff (one second before, exactly at and one second after). Exercise stale/conflicting State, loss of independent observations, correlated clock step, partition, exhausted paid Control and wrong receiver/side. Check refusal before work, retained ambiguous debits, no increased reserve, original earlier deadline and safe reopen. |
| Capacity and latency | Hold one valid transfer with paid termination headroom while filling pending work, queues and journal to their declared bounds in separate runs. Offer five simultaneous checks and 129 starts in one receiver accounting second. At most four active verifications and 128 starts pass the gate. Check the 1,024-channel / 1,024-child and 64 MiB queued ceilings, earlier Hosting caps, and bounded refusal within the caller deadline. The admitted transfer progresses and terminates under pending load; a saturated durable owner refuses new debits. Measure startup and p95 of the ready-Endpoint 64 KiB run separately (≤3 s cold-target, ≤1 s warm new Connection), useful bytes/s, peak queue and storage, crypto concurrency, refusal and termination time. Compare with the old artifact under the same offered load. [Receiver bounds](../../technical/private-admission.md#resource-classes-and-admission), [workload gates](../../product/protected-service-workload.md#acceptance-and-limits) |

**Decision boundary.** Product Owner approval covers the two-hour service
level and restart inventory, the class exposure above, the 32-minute maximum
remaining redemption time for a token already issued at Permission withdrawal,
and replacing rolling Allocation with finite commitments. The retained Issuer
window, role ceilings, class lease bounds and same-JOIN spend semantics come
from the current owners. The handover overlap, inventory utilization and
physical-time assumptions can be falsified by the candidate. Failure to keep
a funded transfer on its original JOIN or to bound redemption returns the
design for revision. Installed evidence and the normal PR Quality gate are
required on the implementation candidate.

## Design direction for continuous file transfer

**Why the two-hour proposal fails.** A provisioned participant returning
after both Permissions expire cannot start. A participant starting one second
before expiry may obtain initial admission and spend the last Forward while
many bytes remain. Even with ample stock, a 16 MiB file sent at 8 KiB/s needs
2,048 seconds for payload alone. Even if every byte refill succeeds, the
1,800-second Forward lease expires before the file can finish. ADR-0135
requires byte refill to preserve the original expiry. Increasing file credits,
changing key cadence or arranging an earlier start leaves a counterexample.
[Forward limits](../../technical/private-admission.md#resource-classes-and-admission),
[ADR-0135](../../adr/0135-continue-byte-transfers-across-admitted-connections.md#funding-an-active-join)

**Recommended contract for design.** Custody authorizes participation until
withdrawal. The Endpoint can obtain fresh short-lived rights automatically
after idle time and while working. Admission bounds how much work is
outstanding and how fast it is admitted. An accepted file consumes successive
bounded byte reservations with backpressure. Before either bytes or lease
time runs out, each side obtains authenticated continuation on the same
healthy Connection, including all forwarding parents and its original JOIN.
Only verified current authority, a successful reservation and single-use spend
can authorize the next interval. Keep the same authenticated peer, publication,
snapshot, byte positions and directional EOF. Cancellation, explicit withdrawal
and real loss of authority retain their existing semantics.

This requires two explicit authority decisions. First, specify who may
authorize successor rights when the initial offline inventory is spent.
The current Issuer verifies finite signed maxima. Extending those maxima
requires a mandate from Custody. The design must show revocation, cross-context
separation, bounded outstanding rights even after restart, and no stable
participant identifier at a receiver. Second, specify how Connection and Route
can renew an admitted operation across its original deadline and across
valid changes of Network State. A receiver needs current evidence and an
unambiguous successor to its exact reservation. An authenticated renewal
must succeed once on exact retry and must never pay for parallel work on
a different lane. Existing ADR-0135 requires a superseding decision for this.

Keep finite receiver capacity, short token redemption lifetimes, bounded
memory and the shared Issuer load cap. Reserve renewal and termination
capacity when admitting new work and pace the number of new transfers to
leave headroom for accepted ones. Demonstrate positive progress for each
admitted transfer under the declared service load. A wait until the next
quota hour, a permanent stall or an implicit restart from byte zero fails.
Across many renewals, show that replay storage can be retired safely and
stays bounded. Storage for the immutable published file still has to exist.
Temporary transport loss uses authenticated recovery of the same publication
and acknowledged offsets. Full Endpoint restart using an unopened one-time
input opens fresh Admission; resuming a file after process loss needs a
separate authenticated checkpoint and surviving snapshot.

**First falsifiers on each installed Carrier.** Use managed time and ordinary
publish/connect commands. Retain byte digests, a single authenticated Terminal
outcome, exact spend counts and zero final reservations as the oracles.

| Boundary | Required observation |
| --- | --- |
| Arbitrary start | After more than two idle hours with prior token stock expired, an authorized participant starts immediately without operator action. Repeat just before and just after a Permission/key boundary. |
| Elapsed time independent of size | Pace the 16 MiB case above through the old Forward expiry with bytes still pending. Renew twice on a longer run; check every parent and the original JOIN, uninterrupted ordered progress and the same final digest. |
| Size independent of elapsed time | Move more receiver-accounted bytes than the starting stock can buy; observe automatic issuance after the initial class stock reaches zero, with new work contending. Peak queue, live reservations and retained history stay bounded as transferred bytes grow. |
| Failure during renewal | Lose a committed renewal response, retry and reopen its durable owner. Observe one debit, one lease successor and no repeated application bytes. Separately revoke current authority and require prompt refusal under its defined bounds. |

These cases can disprove the earlier design with finite runs. Acceptance
also needs an invariant that holds across successive renewals and an audit
of earlier deadlines in the file, publication, Connection and parent Route
owners. Passing a single large or long transfer cannot establish that property.

## Contract submitted for approval

**Recommendation, 2026-12-12.** Approve continuing participation until
withdrawal, with short-lived, metered rights obtained on demand. Approve
renewal on the existing Service Connection and authenticated replacement of a
broken physical Attachment. For a readable immutable file that fits the
publication and destination storage, the start command has no time-of-day
condition. While both endpoints, their authorizations and the supported
network remain available, each finite part of the file makes progress and the
command returns success only after the final bytes and authenticated Terminal.
The first qualification has one Reader, one Publisher and one transfer at a
time. That is a load envelope. File length and time elapsed since opening are
absent from the decision to fund the next part.

### After idle time: how the first paid path opens

1. **Provision once.** Offline Admission Custody registers revocable
   participation for one role and gives a dedicated online signer a
   purpose-limited delegation for short Permissions on one Network and Issuer
   duty. The enrollment record, status, rate counters and authority-specific
   key stay at this new authorization role. It has no token signing, State,
   Publication or Service Authority key. The Issuer pins the delegation
   scope and enforces its own aggregate even if that signer misbehaves.
   No online process opens the offline Vault.
2. **Retain a way to authenticate after idle.** Register two independent
   unopened, one-use holder public keys at the authorization role. Keep the
   corresponding private inputs in protected Endpoint storage. Their
   eligibility follows enrollment until use or withdrawal. A live Endpoint
   may use its volatile enrollment session. A cold Endpoint first verifies
   the current Network and authorization role, marks one unopened input
   irrevocably activated and proves possession on a fresh authenticated
   challenge. The authorization role atomically consumes its matching slot,
   binds a fresh volatile session key, and installs a replacement unopened
   public key proposed by that Endpoint. Stage the corresponding protected
   replacement locally before submission. A signed receipt for its exact
   commitment makes it eligible. On reopen, reconcile the staged commitment
   through the spare or an authenticated status proof with the staged key.
   A staged key can prove status only until confirmed. Replays return the
   original decision; a changed successor or a second activation loses the
   race. The old active secret, blind state and ready tokens are never loaded
   from disk. One interrupted activation leaves a recovery path; loss of all
   protected inputs requires explicit reprovisioning.
3. **Break the bootstrap dependency.** Configure a single pinned authorization
   destination in authenticated closed State. Extend the restricted Bootstrap
   Prefix with one fixed, bounded authorization exchange to that duty using
   end-to-end role TLS. Use the existing finite unauthenticated opening,
   verifier and queue limits before costly work. It can carry only activation
   or a request for a scoped Permission. It cannot open an arbitrary
   destination or carry file bytes. Returning after a day with empty stock
   uses this path immediately. A running paid Source uses its ordinary
   authenticated child. Test both with zero eligible old tokens.
4. **Obtain spendable stock.** The Endpoint submits a fresh holder key and
   nonce for a single context and role. The authorization role serializes
   the request against its enrollment, commits the entire class maxima,
   and signs a Permission valid for at most 120 s. The Issuer sees only this
   short Permission, holder proof and blinded requests. A cold-start
   Permission authorizes at most two Bootstrap batches, for Entry/Interior
   Forward and issuer Control. Those counts are included in its maxima.
   Ordinary successors grant zero Bootstrap. As a trial setting, meter cold
   grants at two starts of burst and one additional start per minute per
   enrollment, including reconnection races. Charge the same class buckets
   for those grants. Reuse the
   paid Control path for subsequent batches. If that path itself breaks,
   recover it through the bounded cold path under the same enrollment
   counters. Rotation or a replacement holder never resets those counters.

**Trust decision.** The authorization role can associate its enrollment with
grant requests and time of use. Keep recipient challenges blinded at the
Issuer. Give neither the authorization role nor the Issuer a Target, file
size, byte offset, JOIN ID or receiver list. The receiving duty sees its own
token and lane. Use common class/key cohorts, fixed request shapes and
independent holder keys. Compromise of the online signer can over-authorize
within independently enforced Issuer and receiver ceilings. A signer outage
eventually exhausts usable stock. These are costs of the recommended online
delegation. Reusing a persistent enrollment handle at ordinary receivers or
continually pre-signing calendar windows would change those properties.
The rotation and replay principles have precedents in RFC 9700; the separation
of attestation, issuance and redemption follows RFC 9576. These specifications
were consulted on 2026-12-12. [RFC 9700 §4.14.2](https://www.rfc-editor.org/rfc/rfc9700.html#section-4.14.2),
[RFC 9576 §§3–4](https://www.rfc-editor.org/rfc/rfc9576.html#section-3)

### How much can be outstanding

**Candidate settings, not measurements.** At the authorization role use
durable token buckets per enrolled role and class. In the first deployment
admit one enrollment of each role. Charge the full signed grant before it
leaves the signer, including rights lost to abandoned or ambiguous requests.
Use elapsed confirmed time, floor the available whole tokens, clamp at burst,
and retain fractional credit and a monotonic floor across reopen. A missing
time bound cannot advance credit. Exact eligible retry returns the original
bytes without a second reservation. The Issuer separately charges actual
blind issuance and retains the integrated 65,536/rolling-hour duty limit.

| Role | Control burst / rate | Forward burst / rate | Publication burst / rate | Maximum approved in any 3,600 s |
| --- | --- | --- | --- | ---: |
| Reader | 32 / 0.5 tokens/s | 32 / 0.4 tokens/s | 0 | 3,304 tokens |
| Publisher | 32 / 0.5 tokens/s | 32 / 0.4 tokens/s | 2 / 1 token per 60 s | 3,366 tokens |

Thirty-two is the present maximum batch count. The rates are trial
allocations under the existing 4,096 / 16,384 role ceilings: the upper bound
in an interval of length Δ is burst + rate × Δ. A start after idle has a full
burst; sustained traffic can earn each next Forward in 2.5 s. Request only
the deficit for pending work and a small paid Control reserve. Limit each
Permission to one burst vector. Prefetch successor rights while existing
credit is usable. At receiver level keep the existing 16 MiB low-water mark
and the last 16 KiB for control/termination on each parent and JOIN. Bound
payload throughput by the slowest funded parent, applying backpressure as
credit returns. Never discard accepted bytes to enforce pacing.

Retain the comparison candidate's 30-minute common keys and 2-minute
redemption tail as initial settings. After a withdrawal **commits at the
authorization role**, a previously signed Permission could still mint for
120 s, and an already minted token can remain redeemable for at most 1,920 s.
Thus the last new spend is bounded by 2,040 s; work bought by that spend can
last another 1,800 s for Forward. A withdrawal of the live Connection or
publication has its own earlier stop rule. An offline decision awaiting
delivery starts no propagation clock. The same 2,040 s bounds the age of
approvals contributing to redeemable stock. Applying the buckets gives at
most 1,052 Control and 848 Forward per role, plus 36 Publication for the
Publisher, conservatively including overlap. Physical-time claims require
independent bounded time at every relevant effect, as described above.

Before accepting a file, reserve capacity for its control, progress and
Terminal at Issuer and each participating receiver. For the single-transfer
fixture, partition the Issuer duty budget for the participating grant signer
from unrelated new issuance. Allow at least the approvals for one rolling
hour plus the preceding 120 s of still-issuable grants: 3,412 Reader +
3,476 Publisher = 6,888 tokens out of 65,536. Budget the actual signing
and control-path work as well as these token counts. At each receiver
reserve a verification turn and a bounded queue for an already authenticated
lane's renewal, subject to the same total 4 concurrent and 128/s limits.
The lane exporter authorizes access to that queue; it supplies no spendable
credit. Establish sustained delivered bytes/s with the actual nesting and
pacing under load before claiming a supported rate. A full queue for new
work must leave established work able to renew and terminate.

### How a healthy Connection outlives a lease

* **Discover the earliest cutoff.** Each peer maintains the minimum of its
  actual Job, Work Safety, Instance Credential, publication, duty, profile,
  Hosting and Route deadlines. Distinguish explicit cancellation, changed
  Target/Instance, withdrawn snapshot and safety loss from renewable lease
  expiries. Start renewal at the earlier of the byte low-water mark or 120 s
  before a 1,800 s Forward expiry. For shorter rolling authority intervals,
  prepare the successor halfway through the usable interval or earlier if
  measured setup latency requires it. Setup timers end with setup. Carry only
  explicit caller deadlines into the transfer. For files, check directional
  offsets against the immutable snapshot and supported file representation.
  Bound memory by outstanding frames and replay windows. The qualification
  fixture's directional 64 MiB setting must never become a file-size limit.
  [Installed Connection owner](../../technical/endpoint-service-runtime.md)
* **Refresh the trust evidence.** In a versioned closed profile, State
  authenticates the Issuer's key-schedule signer, the allowed classes,
  cohort durations, overlap and maximum inventory size. The signer stages
  the next common inventory with sequence, predecessor digest, exact SPKIs
  and issue/redemption intervals. It may rotate token keys only within the
  current State mandate. Every receiving duty verifies the schedule locally;
  Source only distributes it. Stage overlapping, signed successor key
  schedules before the current issue window ends. Network verifies the
  authenticated successor of the original State, same Network, compatible
  policy, original role keys and duties; the Issuer and all listeners advance
  their pin/floor without creating fresh quota or spend roots. Common
  schedule generation, digest and intervals select exactly one issuing key.
  Receiver-specific challenges keep the digest under which they were issued.
  An old token may still be spent only within that schedule's original bounds.
  A membership replacement, conflicting State or lost pin cannot silently
  renew the old duty. Maintain current signed State through normal network
  operations; a stopped Network authority cannot support perpetual service.
* **Renew service authority independently.** Today's Credential lasts at most
  24 h, is issued interactively, and forbids overlap for one Target. Today's
  Connection terminal deadline is capped by that exact Credential. For this
  candidate, the offline Service Authority delegates only continuation of
  one expressly enabled Target, Instance key and publication to a separate
  protected service signer. It may sign Credential intervals for that exact
  binding, up to 24 h each, with a signed predecessor digest and monotonic
  sequence. Permit a 60 s overlap solely for renewal of the identical key
  and publication. It represents one authority with one budget. Changing
  keys retains the existing supersession rules. The overlap accommodates
  peers on opposite sides of a clock boundary: both validate and acknowledge
  the successor while the predecessor is still valid, using a confirmed time
  interval wholly inside the relevant Credential. Either Credential can
  authenticate the same live peer during overlap. An
  independent enabled-publication record at this signer and a live Instance
  proof are both required. Neither the online Admission signer nor possession
  of an old Credential can authorize renewal. A compromised live Instance may
  remain usable while the independent signer still considers it enabled;
  withdrawal there stops further signatures. Cap advance signing at one
  successor, at most 120 s ahead of cutoff, bounding exposure from a last
  signature by 24 h + 120 s. On the established Service channel authenticate
  and acknowledge the successor ahead of time, retain both schedules, and
  use each only in its own interval under confirmed Network time. Preserve
  Target, Instance key, original handshake, publication and snapshot. A
  changed key or publication needs a new user operation. Actual withdrawal
  or supersession takes priority over a staged successor. Reader and Publisher
  must also refresh Work Safety, registration and publication evidence under
  their respective owners. Service authority stays separate from Admission.
  [Current Credential limit](../../technical/endpoint-service-runtime.md#service-credential-and-publication-limit),
  [current recovery and Credential binding](../../product/operating-model.md#service-connection-recovery)
* **Confirm logical continuity before cutover.** Each Endpoint obtains a
  successor Work Safety Lease from current verified State and the unchanged
  Target binding. Execution rechecks the original caller, Job and worker;
  Publication confirms the same authorized snapshot and holds its storage
  reservation while refreshing its registration. Retain explicit caller
  cancellation and signed no-new-recovery cutoffs. Over the established
  Service channel, exchange one sequenced continuation offer and receipt
  bound to the original transcript, same publication, successor Credential
  commitment and the earlier terminal/recovery bounds from both peers.
  Stage the decision beside the still-effective interval. Continuation
  requires both peers' evidence and current local authority at use. Keep
  the latest confirmed decision and at most one pending successor. Lost
  receipts are retried on the same sequence; recovery reconciles to the
  last common admissible decision. Never renew from silence or a data ACK.
* **Renew the exact lane.** Negotiate the renewed lease grammar and its
  authority rules at opening; an incompatible peer refuses before admission.
  One exchange may be outstanding per side per
  lane. Fund Entry then Interior then the JOIN side over their original TLS
  exporters. The protected request identifies the side, previous reservation
  generation, next sequence, exact request commitment, the fresh class-2
  presentation and requested byte/time effects. At the receiving owner,
  serialize with data and close, verify the current authority, generation
  and token, reserve Hosting, and durably spend before publishing one local
  successor. For a byte refill, restore remaining credit to 32 MiB at the
  charged request position. A time-only renewal preserves remaining bytes.
  The new lease ends at most 1,800 s after acceptance and no later than any
  independently authenticated bound. Activate a staged future interval only
  when valid. Do not stack grants or extend the opposite side. Return the
  committed generation and effects on the same protected lane. Application
  progress uses the minimum effective coverage of both sides and every
  parent. Partial renewal leaves already accepted effects charged; missing
  parents cannot be inferred from a child ACK. Keep authorised bytes flowing
  under the old bounds until each required successor takes effect.
  At a configured Hosting provider, reserve the successor against available
  capacity in the applicable period before acceptance and release the
  predecessor exactly once after its work joins. A hard provider cap that
  cannot sustain the offered rate excludes that path from the promised
  load envelope. Loss of its journal cannot select an unmetered path.
  [Hosting budget owner](../../technical/successor-hosting-budget.md)
* **Resolve ambiguity.** On a live lane, retain the exact latest request and
  result until the next sequence is acknowledged or the lane joins. An exact
  duplicate gets that result with its original absolute expiry. Changed body,
  skipped generation or exporter mismatch refuses. An unresolved durable
  spend survives receiver restart; a lost physical lane cannot be resurrected
  from its receipt. Fence its reservation, join physical work, and fund a
  replacement independently. At each journal keep durable sequence/time
  floors. Compact grant retries after expiry; keep token spends through their
  last redemption + 60 s, and Issuer debits at least through their rolling
  window, issuance validity and pending result recovery. Checkpoint and
  verify the compacted roots atomically under their exclusive leases before
  retiring old records. Unknown commits remain charged. Fail-closed recovery
  must survive compaction without storage growing with total file bytes.

### Recovery when a physical link breaks

Use the implemented **Service Connection continuity** protocol with both
Endpoint processes alive. Fence the failed Attachment, retain the logical
Connection and bounded unacknowledged data. On the same selected Carrier
acquire a fresh paid Route Attachment. Prove the endpoint-only continuity
secret on fresh TLS, match the exact Target, Instance, publication, context,
original handshake and latest mutually effective authority. Require an
increasing Attachment generation. Reconcile authenticated send/receive
offsets in each direction before exposing bytes. Replay only missing bytes,
preserve directional EOF and the pending Terminal exchange. An acknowledged
Application operation is never issued again.

Keep the current **three proposals and 15 s per loss episode**, anchored
to the last authenticated progress and clipped by the earlier live authority
cutoff. Freeze that cutoff on loss. Unconfirmed renewals, retries and
replacement handshakes cannot extend it. If the peers disagree about a
renewal, recover only under mutually proven, still-current coverage.
Integrity failure, missed recovery deadline or loss of the immutable snapshot
produces an explicit incomplete outcome. The protected unused input after a
full Endpoint restart starts fresh Admission. Restoring file progress after
process or host loss would require durable peer checkpoints, snapshot custody
and a destination commit contract; it is outside this first decision.
[Recovery implementation](https://github.com/dianabuilds/ardents-network/blob/c8d1a1133/internal/domain/connection/transfer/recovery_episode.go),
[installed replacement exchange](../../technical/endpoint-service-runtime.md)

### Acceptance and decision

Use one on-demand installed scenario per Carrier with normal commands,
independent controlled clocks and fresh roots. In addition to the earlier
falsifiers, require these observations on the same candidate:

1. Start after 48 h idle with every earlier Permission, token and scheduled
   key expired. Exercise both a surviving Endpoint and a full restart from
   unopened input. Race the final slot and crash on both sides of activation
   commit. No operator imports anything; at most one successor wins.
2. Run a small, deliberately slow transfer over at least two lease renewals,
   and a large transfer greater than all initial class stock. Cross a UTC hour,
   a schedule/State handover and the original 24 h Credential cutoff under
   controlled time, arranging signed evidence on both sides in advance.
   Keep the same healthy Attachment and JOIN on each side throughout. Sample
   just before, at, and after a cutover, including opposing clock errors.
   Require continuous authority coverage and positive progress across it.
3. Inject lost responses before and after issuance, spend and lease commit.
   Race renew, revoke and close; fill the new-work queue. Exercise the first
   compaction, reopen and replay an old request. Bound live entries, crypto,
   memory, bytes reserved and retry counts independently of total bytes.
   Reject the candidate if an authenticated lane can monopolize renewals
   or any genuine admitted stream starves under the selected load.
4. Break a physical Attachment mid-file and again in a separate trial between
   renewal commit and ACK. Require one logical Connection, fresh Attachment,
   identical final SHA-256 and byte count in each direction, one authenticated
   Terminal and zero retained reservations after join. Altered offsets, stale
   generations, wrong Instance, explicit withdrawal and a partition longer
   than the recovery budget must produce a bounded refusal.

**Decision requested.** Approve the scoped online Admission delegation,
the independent same-Instance Service Credential renewal, and explicit
same-Connection lease renewal with bounded physical recovery. Approve the
role-visible information and maximum residual authority above as candidate
limits. The proposal supersedes the immutable expiry rule for authenticated
renewal only. It requires a decision updating ADR-0135 and the Credential /
Work Safety contract before implementation. The class rates, renewal lead
times, clock handover and protected headroom are qualification targets;
only the installed checks can establish the supported envelope.

## Installed check of short Permission succession

After 48 h of simulated idle, the installed Endpoints authenticated the signed
history from Epoch 1 through Epoch 4. The ordinary Publisher and Reader
commands completed a 33 MiB file on two Ubuntu 24.04 guests. For each Carrier the Issuer accepted five Forward batches
funded by successor Permissions signed after both original JOIN sides opened.
The original JOIN had two refills and no remaining Hosting reservation at
completion. A second run on each Carrier interrupted the receiving Rendezvous
after a refill. Both Endpoints kept the logical Connection, presented fresh
JOIN rights, and delivered the original byte count and SHA-256.

| Carrier | Healthy body throughput | Body throughput with a break | Longest delivery gap with a break |
| --- | ---: | ---: | ---: |
| TCP/TLS | 1.92 MiB/s | 1.89 MiB/s | 2.41 s |
| QUIC | 1.39 MiB/s | 1.26 MiB/s | 2.76 s |

These single-run observations share a physical host and cover the exercised
load. The 30-minute attachment lease and Service Credential boundaries
require separate trials. [Installed receipt](https://github.com/dianabuilds/ardents-network/issues/1248#issuecomment-7647080977)

## Installed observations for sequenced Forward receipts

On revision [bf17d88f3](https://github.com/dianabuilds/ardents-network/commit/bf17d88f3d0889b0f137b8aa581ecbf859214486), two Ubuntu 24.04 guests on one physical host exercised
the ordinary file commands after 48 h of simulated idle time. Online
authorization through Bootstrap supplied short Permissions. Both healthy
transfers refilled byte credit on the original JOIN, delivered 34,603,008
bytes with the expected SHA-256, reached Terminal, exited successfully and
returned JOIN Hosting capacity. Interrupting Rendezvous after a refill
exercised recovery on a fresh Attachment to the original logical Connection.
The same file completed on each Carrier.

| Carrier | Healthy first byte | Healthy body | Body with interruption | Longest delivery gap with interruption |
| --- | ---: | ---: | ---: | ---: |
| TCP/TLS | 4.86 s | 1.65 MiB/s | 1.35 MiB/s | 2.51 s |
| QUIC | 4.99 s | 1.09 MiB/s | 1.06 MiB/s | 2.70 s |

Each cell describes one run. Healthy body throughput was lower than in the
preceding observation. The direct TCP reference in the healthy QUIC run
drifted by 23.8%. A revision-to-revision performance conclusion requires
matched runs. All four transfers finished within the original 1,800 s lease.

The controlled-time physical-channel check retains byte credit at 1,799 s
after a successful byte refill and expires at 1,800 s. In the installed
Reader, the opening sets both Work Safety bounds to the same initial expiry.
The original logical transcript commits to those bounds. The existing
Hosting addition also inherits its original work and termination deadlines.
Crossing the deadline therefore requires the authenticated Service continuation
and independently funded physical successors described above, within the
currently valid Service Credential. Extending a local timer would supply
neither proof. [Controlled-time receipt](https://github.com/dianabuilds/ardents-network/issues/1248#issuecomment-7648466100)

### Repeat on the revision with idempotent refusal

On [32b3f69ac](https://github.com/dianabuilds/ardents-network/commit/32b3f69ac645a6b58f2af83e0527ef7d038f429a), the same installed profile passed both healthy cases.
Both interrupted transfers also delivered the correct 34,603,008 bytes,
completed both commands and returned JOIN capacity. Their scenarios failed
during receiver cleanup. The deliberately closed original Rendezvous returned
a clean result in both cases. Another receiver retained an outgoing Carrier
BYTES write reset on TCP/TLS and receiving framing BYTES write deadlines on
QUIC. The original fault check retains failures on other receivers. The
observations do not identify which in-flight write first lost its peer.

| Carrier | Healthy body | Body with interruption | Longest delivery gap with interruption | Interrupted scenario |
| --- | ---: | ---: | ---: | --- |
| TCP/TLS | 2.30 MiB/s | 2.03 MiB/s | 1.99 s | Failed during Route cleanup |
| QUIC | 1.63 MiB/s | 1.42 MiB/s | 2.35 s | Failed during Route cleanup |

Healthy direct TCP reference drift was 16.0% for the TCP/TLS case and 7.3%
for QUIC. Each measurement covers one file on the local guest pair. The
source-matched quick check and the direct receiver refusal and replay cases
passed. Installed time succession and clean interrupted retirement still
require evidence. [Installed and component results](https://github.com/dianabuilds/ardents-network/issues/1248#issuecomment-7648965792)

## Disposition

Accepted by the Product Owner on 2026-12-12 and recorded in
[ADR-0140](../../adr/0140-renew-admission-on-live-connections.md).
The implementation and installed acceptance ledger is
[T49](https://github.com/dianabuilds/ardents-network/issues/1248).

### Installed evidence for the separate lease candidate

On 2026-12-12 the two installed Ubuntu Endpoints on candidate
`f8716c199c13e0f3ffcc42728b8f0e61f9563f9f` delivered 34,603,008 bytes
after 48 simulated idle hours on healthy TCP/TLS and QUIC. Useful body
rates were 1.73 and 1.01 MiB/s respectively. The QUIC run's direct TCP
reference drifted 48.6%, which limits comparison across builds. With an
interrupted Attachment, TCP/TLS reached its recovery bound after 28,655,616
bytes. QUIC delivered the complete file at 1.31 MiB/s and then failed the
Route retirement check on a physical close write. Both interrupted trials
failed their acceptance criteria. A separate controlled-clock Route check
carried data on the original JOIN at 1,801 seconds using already confirmed
renewal decisions on both sides. The installed trials did not establish
Work Safety renewal across 1,800 seconds or Credential renewal across 24 h.
[Candidate receipt](https://github.com/dianabuilds/ardents-network/issues/1248#issuecomment-7649784938)

The ordinary preparation and offline delegation commands have also been
exercised together on pinned Linux executables. This is a separate boundary
from installed role delivery. ADR-0123 Decision 2 enumerates six infrastructure
descriptor targets. Its list lacks the authorization role selected by ADR-0140.
An installed acceptance run needs a delivery decision, an exact descriptor
and its corresponding bootstrap receipt. The development receiver used by
the installed Endpoint fixture does not supply those artifacts.
[Delivery boundary](https://github.com/dianabuilds/ardents-network/issues/1248#issuecomment-7649971369)

The Product Owner subsequently accepted the separate Authorization target on
2026-12-12. The [ADR-0123 amendment](../../adr/0123-bind-installed-infrastructure-generations.md#permission-authorization-delivery-amendment-2026-12-12)
records the selected descriptor target and Node lifecycle. Acceptance of an
exact bootstrap receipt and installed execution are subsequent evidence.
[Delivery decision](https://github.com/dianabuilds/ardents-network/issues/1248#issuecomment-7650044828)


On candidate `351c84443`, both installed Endpoints completed the first
33 MiB file (TCP/TLS 2.00 MiB/s, QUIC 1.36 MiB/s). Both original services
stopped and restarted with fresh invocation IDs. After explicit withdrawal
of the first Publication, the new publish stopped at
`publication-instance-successor-required` on both Carriers before Admission.
The paired restart result is 0/2. The subsequent target implementation on
the T43-integrated tree separately exercised offline Authorization signing
and verified its signed pair in a Linux/amd64 process. The effective instance
floor and the installed signer bootstrap still require their own evidence.
[Exact observations](https://github.com/dianabuilds/ardents-network/issues/1248#issuecomment-7650140587)

The platform declaration now binds Authorization to its own service account,
TLS key, delegated signing key and enrollment root. The isolated Linux service
account test prepared the signer and both registrations, moved the original
checkpoint, refused withdrawal under root in installed mode, durably withdrew
one registration as the service UID, and repeated the operation in a new
process with an identical checkpoint. This exercises the operator and native
journal. The paired installed test above still used the development receiver.

On source `311493e27657cffdb45ee747e54c67b0c26a608c` (including T43),
the repository quick check and the Linux service-account withdrawal/reopen
check passed. Two project-controlled builds using Go 1.27.5 linux/amd64 and
the read-only Git snapshot reproduced the same executable SHA-256,
`4d9ac8582a0bad96bac8149334c6669d845e0890531480c90732cf878b7385bc`.
Both programs prepared the same Authorization descriptor. The protected
initial signer and public inventory commands produced version 1 of the
Node/Authorization Release pair for the isolated qualification cohort.
The eight-file inventory pin is
`0fe4188ce1b2c2d4614eaa36e8226d9a85cc400f87de635b561a358869be38de`.
The implementation, builds and five Release keys were under the same
operator. The public receipt records the exact roots, files, scope and expiry.
Its creation preceded Product Owner acceptance and installed execution.
[Public bootstrap receipt](https://github.com/dianabuilds/ardents-network/issues/1248#issuecomment-7650594355)
