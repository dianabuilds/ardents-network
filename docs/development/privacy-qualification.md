# Closed privacy successor: parameters, integration and acceptance

For the nearest closed release, [ADR-0136](../adr/0136-return-quic-from-patched-official-source.md)
returned QUIC to the Carrier set on 2026-11-28, superseding
[ADR-0122](../adr/0122-select-tcp-only-closed-release.md) for the Carrier set.
The return is delivered in stages. The Carrier selection admits QUIC again
(#1081); until the both-Carrier qualification is accepted (#1082), no installed
role is qualified on QUIC. Qualification below stays TCP/TLS positive
coverage until then, without fallback. All other finite workloads, observers,
resource/protection/lifetime gates and limits remain. Historical both-Carrier
receipts do not qualify changed candidates; this scope decision is not installed
or privacy qualification.

Status: **design and acceptance contract**, not a task ledger or passing
qualification. Owners are the [workload](../product/protected-service-workload.md),
[protocol](../technical/protected-route-protocol.md),
[admission](../technical/private-admission.md) and
[confinement](../technical/application-confinement.md).
The product has one adopted generation; test cases are not user modes.

## Candidate and workload declaration

Bind every run to source commit plus dirty-tree digest, Go/compiler and full
module/tool closure, executable/manifest hashes, Ubuntu/kernel/systemd package
versions, exact State/profile/role inputs, seed, role placement and traffic
conditions. Retain all raw results outside Git with hashes and a deterministic
verdict. Seeds control harness scheduling and network impairments only;
product key, token, nonce and TLS randomness continues to use its normal CSPRNG.
There is no seeded cryptography switch in the installed candidate.
No generated key or traffic trace belongs in the repository.

The first real-host profile is Ubuntu 24.04 LTS x86-64, systemd 255, cgroup v2,
security-updated packages and the existing NET-14 reference hardware/resource
conditions. WSL/Docker component observations are labelled separately.
A missing selected prerequisite invalidates that run; it is never skipped.

Use one Publisher and at least two Endpoint processes. Positive functional
fixtures use distinct synthetic role/family values to exercise selection;
the receipt explicitly states the common real operator/control. They are not
attestations of independent operators. Also run all-known-families-equal
fixtures, which must refuse conflicting selection, and combined full-control
attacks. Public autonomy and public anonymity cannot be inferred from these
closed authority fixtures.

The supported closed directory has at most 32 Nodes and a complete signed
State/profile set of at most 64 KiB. It has enough disjoint eligible Entry,
Interior, Introduction, Rendezvous, Gateway and issuer duties for the selected
roles and their already selected alternatives. Role facts/addresses/keys are
verified by real current validators; do not replace them with trusted booleans.
The selected job uses Target Links. Name input must return not-selected before
network work. The later canonical naming stage needs its own real authenticated
producer and proof path; a local alias or fabricated close cannot qualify it.

The normal latency reference has 20 ms RTT per physical link, 100 Mbit/s
usable bandwidth per direction and no injected loss. The full User–Publisher
path has six physical links. Also measure 40/80/120 ms per-link RTT, asymmetric
links, 0.1%/1% loss and bandwidth ceilings of 10/20/50 Mbit/s. Those additional
measurements expose the cost/availability envelope; they cannot be hidden by
reporting only the reference case. A closed reference pass does not promise
one-second access from every Internet location. Separately run the retained
NET-14AD normal cell: 80 ms total base User-to-Publisher RTT, 100/20 Mbit/s
client inbound/outbound, 100 Mbit/s Publisher/Node, independent 0.1% loss and
p95 <=10 ms directional jitter. The loss-free six-link cell cannot replace it.

## Numeric design parameters

These limits select a bounded engineering profile; they are not measured
production outcomes or authorization to exceed existing product budgets.

| Quantity | Selected bound and accounting |
|---|---|
| Reference request / response | No file request payload; 65,536 raw file bytes and directional EOF |
| Cold response | p95 <=3 s from the authorized Reader request, including its worker launch, to the complete validated response; no private destination cache, token stock or prepared prefix |
| Warm response | p95 <=1 s for a new Connection 1–30 s after a prior read in the same context; valid scoped cache/token stock, one target-free prefix and finite actual-work Node Carrier reuse allowed; retained local Rendezvous Node choice, no reserved join or open Service Connection |
| Latency samples | 1,000 cold and 1,000 warm attempts per run, 3 declared seeds; report all outcomes and nearest-rank p50/p95/p99; a non-success in the normal reference counts as infinite completion time |
| First job | File <=4 MiB; one exchange/Connection, at most 600 s logical lifetime |
| Whole open deadline | 10 s; caller can cancel earlier; timeout is a terminal failure, not a successful response |
| Recovery | Existing immutable Connection authority; retain NET-14 recovery episodes: p95 <=5 s single/sequential and <=8 s overlapping, terminal within 15 s, inside immutable Work Safety; bounded authorized alternatives, no Application request replay |
| Framing/queues | 16 KiB data frames; 64 KiB lane receive window; 4 MiB/prefix and 64 MiB/Node aggregate queued ciphertext; separately reserved control/termination space |
| TLS setup | 5 s and 16 KiB peer handshake input/channel; at most 4 concurrent handshake/verification operations per receiving duty before admission |
| Unused prefix | One/context, 120 s idle expiry, no autonomous refill |
| Introduction | 600 s slot/key, refresh at 300 s, predecessor overlap <=60 s and never beyond its signed expiry; 16 pending capsules/slot, 4 deliveries/s |
| Live publication liveness | At most one request/reply keepalive per 30 s without useful traffic; one designated initiator, real traffic resets the timer; no idle User circuit farm |
| User idle gate | NET-32: <=1,000,000,000 aggregate tx+rx bytes / 24 h; report actual control/transport categories on the declared <=64 KiB State profile |
| Publisher idle | Measure one available publication separately, with its finite readiness/refresh and declared owner hosting allowance; never charge it to the User-only idle figure |
| Private control | 4 KiB Name/Descriptor requests; 16 KiB responses and issuer outcomes; all framing, TLS, refresh, rejection and retry bytes count |
| Normal bulk | Existing NET-14J/K/L/M/N jobs and budgets remain: 16 client / 64 Publisher active Connections, aggregate 10 / 40 Mbit/s, normal carrier ratio <=1.5 |
| Impairment/recovery | Existing NET-14V ratios and per-episode 8 MiB addition remain. Each endpoint direction requires nearest-rank p95 unsmoothed one-second attributable carrier bitrate <= min(25 Mbit/s, 80% of its manifest access-link budget): Reader tx/rx 16/25 Mbit/s, Publisher tx/rx 25/25 Mbit/s. Both verify-pair impaired/recovery and verify-net14v recompute from complete direction-bound relay samples with monotonic intervals at nominal one-second cadence (at most 100 ms scheduling jitter); missing, regressing, uneven or shortened series refuse. Whole-run means and host aggregates cannot substitute |
| Local resources | Existing whole-client 512 MiB and Publisher 1 GiB RSS gates, CPU and progress requirements; confinement helpers and ordinary network control are included in their applicable owner totals |

Recovery fault evidence binds every start, stop and completion to the exact
network-manifest digest, declared host role and observed Reader workload origin.
Both endpoint workload intervals must cover the actual events and the measured
stop-plus-eight-second carrier window; the existing 1,500 ms schedule/origin
correlation tolerance is finite and cannot admit an event outside those windows.
Successful and failed NET-14V consumers use these same checked actual events for
paired byte windows. Wall timestamps only correlate observations across hosts;
monotonic single-host evidence continues to own elapsed KPIs under NET-14AI.
The failed-byte consumer additionally requires both retained endpoint journals
with complete framing/checksum, installed candidate/unit and seed binding, final
monotonic reports and joined cleanup. Missing observed workload completion
refuses byte qualification. A passing failed-byte verdict does not qualify the
failed workload or recovery outcome. Older unbound evidence cannot be reused.

Pace latency trials at no more than 300 cold/warm pairs per hour per User
installation, and lower if its actual token accounting requires it. Use the
same context for each pair and preserve every durable authority, quota and
spend floor between pairs; clear only permitted volatile cold-test state.
Provision hour-scoped permissions before their windows and keep issuance
within the real 4,096/16,384/65,536 limits. Refresh public State/profile normally
across long runs. No test-only issuer, unlimited quota, clock rollback or
ledger reset may manufacture enough successful samples. Failures count even
when a later retry succeeds. Run each seed on each admitted Carrier: TCP/TLS
now, and QUIC once its return under ADR-0136 is qualified.

The bounded NET-32 component measurement uses a declared ten-minute observation and conservative 24-hour projection; this component measurement is not a 24-hour campaign. The receipt states both durations and cannot be treated as an observed-day result. Before effects, the idle runner reserves floor(window × 1,000,000,000 / 24 h) + 1 bytes per direction (6,944,445 for ten minutes), plus a separate 8 MiB termination reserve per direction. The shared Hosting owner applies the provider's tx, rx, or tx+rx accounting to both reserves.

The installed NET-32 runner retains Hosting wall timestamps only for log
correlation and continuity checks. Its projection denominator uses one host's
monotonic interval from completion of the first fresh counter sampling call to
the start of the final fresh call. This conservatively excludes boundary
sampling time, provisioning and the final reporting callback. Actual elapsed
time must still meet the ten-minute minimum, with the complete raw one-second
resource series and interface/Hosting-ledger reconciliation; a wall-clock step
cannot enlarge the denominator or replace missing observations.

The resource sampler pins the original Endpoint and the confined worker cgroups
at the start of the window. A change in the observed cohort or a replaced or reset
cgroup invalidates the resource window. The receipt records an unavailable
measurement when a required resource counter is missing, and accepts an explicitly
reported zero as a counter reading. It retains earlier failed Hosting read attempts
by stage, sample and attempt even when a subsequent read succeeds.
See [native measurement](testing.md#protected-endpoint-net-32-user-idle-native-measurement)
for the scope and units.

User-idle measurement starts after explicit enrollment/bootstrap, with no
Application job or publication active, and includes required State/time refresh,
cleanup, failed refresh and any bounded preparation. Report startup separately.
Retain the current State/time refresh and acceptance rules; profile validity
is at most six hours and is shortened by those authorities. Reuse immutable
public bytes only while their existing validators permit it. No new thirty-
minute polling rule or longer validity is selected to make an idle test pass.
The earlier 8/32 MiB proposals had no whole-system evidence and are retired;
they are not extra product gates. NET-32 and actual local hosting budgets remain
binding. No test should generate traffic merely to spend an allowance.

For NET-14's broader network workload, use a fixed test stream Application in
the separately pinned qualification artifact inventory, through the same
verified installed-unit, descriptor, Principal/Grant and bounded-stream boundary.
It generates the predeclared useful byte schedule and canaries; it has no arbitrary egress or authority. The qualification runner
is its sole caller. A normal text-job inventory cannot admit its executable,
and there is no runtime flag, caller bool or arbitrary-program launch bypass.
The deterministic scheduled-byte generator covers all 256 byte values in its
fixed conformance window, including NUL and invalid UTF-8. Verification is
offset-sensitive across unequal fragments; corruption and a one-byte-short
workload cannot pass. This checks the laboratory corpus, not a document snapshot or
an arbitrary Application payload contract.
Register its exact test package/caller/profile with the implementing change.
The real Endpoint, Node, Route and Service implementations remain unchanged
between the document journey and these network measurements. Report Application
work separately where NET-14 explicitly excludes it.

## Counting useful work and hosting cost

For the same complete workload record U=delivered application bytes, W=all
Ardents network bytes, W0=the declared reference implementation's network bytes.
Report W-U and W-W0 separately. Setup, control, retries, fixed shaping and
background remain separate categories with their sum reconciling to W.

Measure tx and rx independently at User, Publisher and every forwarding Node.
A forwarded byte is received and sent; do not present Node totals as endpoint
overhead or count multi-hop replication as useful application delivery.
Record per-interface capture/sampling loss and checksum reconciliation.
No favorable direction, quiet interval or successful retry offsets a failure.

The resource owner configures actual provider period, byte units, counted
directions and allowance locally. Reserve live admitted work plus termination
capacity. Under [ADR-0085](../adr/0085-bound-forwarding-replenishment.md),
before spending a forwarding replenishment token it reserves the added parent
allowance and any termination capacity not already held; a missing reservation
refuses the refill. At the low watermark stop new work; drain only within
existing deadlines/reserves and explicitly close before required protection is
lost. Restart does not reset period accounting. Unsolicited incoming traffic
and other host processes can affect an invoice outside Ardents's control.

## Before-task evidence versus implementation evidence

Source and dependency review, token interoperability checks, the confinement
mechanism probe and a causal latency/cost model decide this design.
The arithmetic is not a network measurement. Full end-to-end timing, hostile
load and installed-Application behavior are acceptance tests on the eventual
implementation; requiring those to exist before coding would be circular.

The planned critical path opens fresh Rendezvous and Introduction terminal
channels concurrently, uses bounded optimistic TLS-handshake forwarding,
and keeps Service TLS, Service authentication and application completion in
the clock. Every extra mandatory exchange found in implementation updates the
model; it cannot disappear into a cache or an excluded readiness phase.

## Acceptance matrix

| ID | Receiving boundary / experiment | Required verdict |
|---|---|---|
| P1 Job/authority | Publish and receive empty, binary reference and maximum-size files by Link; Name refused; wrong Target, special/changing file, terminal escapes and unexpected upload to a snapshot | Exact intended content/outcome; no redirected Target, arbitrary file read, automatic URL launch or control-sequence execution |
| P2 Wire/flow | All kinds and state transitions, zero/oversize/truncated/unknown records, lane reuse, credit overflow, blocked lane and hostile control flood | Reject before forbidden effects; bounded memory/work; independent lane progress; preserved EOF and joined cleanup |
| P3 Role observations | Capture each role's entire inputs/state, then prescribed combinations; compare startup, lookup, admission, publication, data and cleanup | No forbidden origin–Target field join or cross-context identifier; complete observer traces, not packet-only evidence |
| P4 Cryptography | RFC 9474/9577/9578 vectors and independent verification; wrong SPKI/key/cohort/receiver, changed capsule, replay, wrong Instance and later-key capture | Required authentication/confidentiality/PFS conditions hold; malformed fields rejected; no claim for captured live recipient keys |
| P5 Admission | Issue/commit/restart ambiguity, exhausted voucher/duty, concurrent duplicate spend, stolen issuer key, bootstrap and verification floods | Durable debit/spend, no quota creation by retries, bounded honest receiver work and truthful unavailable result |
| P6 Local escape | Exact installed worker, IPv4/IPv6/UDP/DNS, inherited descriptors, host IPC, namespace/syscall escape, child tree, same-user attack, paths/storage | Working positive controls and zero forbidden network/file/authority effects; missing enforcement is failure |
| P7 Recovery | Interrupt every durable/volatile transition; late completion, closed stream, revoke/withdraw, conflicting State, disk full/corrupt/leased root | No replayed Application request, resurrected permission/publication, alternate generation or orphaned worker |
| P8 Cost/latency | Numeric matrix above, cold/warm distinction, long stream, idle and failed refresh, honest overload and host allowance exhaustion | Required reference budgets and progress pass; full role/byte/resource reconciliation; all degraded results retained |
| P9 Correlation | Both edges, chosen traffic, delay/drop/watermark, sparse and repeated sessions with nonuniform priors | Diagnostic report of the accepted initial limitation; a correlation success is not relabelled a protocol-field pass, and a failed attack is not an anonymity proof |
| P10 Migration | Old/new peer and artifact combinations, interrupted install/adoption/drain, rollback, state conversion and stale credentials | Only the adopted generation accepts new work; floors survive; no generic/unconfined bypass |
| P11 Supply chain | Exact runtime, worker, tool/test and OS inventories; primary advisories; reproducible build inputs and exported diagnostics | Every known finding fixed or scoped non-applicability proved; fresh review and required repository checks; no invented supported package claim |

For any stronger future correlation claim, freeze challenger, observations,
attack budget, population/prior, duration, metric and confidence rule before
candidate results. No such stronger claim is admitted by P9 here.

## Integration and migration contract

The [domain map](domain-map.md) owns exclusive responsibilities; current
technical owners define their exact accepted contracts. This integration map
does not transfer authority or permit connections to predecessor runtime.

| Owner | Integration / retained boundary |
|---|---|
| Network | Authenticate current State/profile/member/time facts and preserve conflict/freshness floors; public Source effects grant no private signing authority |
| Admission and Hosting | Keep permission, issuance/presentation/spend and physical provider budget as separate owners; reserve before irreversible spend and retain reservations through joined work |
| Route | Use the isolated new Route and new command composition under the [migration contract](route-migration-contract.md); own physical paths/channels, Introduction and JOIN, not Service readiness or logical continuity |
| Publication/Instance and Reachability | Keep live publication/recipient authority separate from Descriptor Store/history; registration ACK, Store ACK and exact-Instance authentication are distinct facts |
| Connection | Retain immutable logical authority, ordered bytes, bounded recovery and joined terminal outcome; fresh Attachment changes no Target, Job or Grant |
| Execution and Application | Admit verified confined workers through the [Execution owner](../technical/application-execution.md); AAI4 Target-Link requests and separate Administration do not grant Service or software authority. Name input is refused before work |
| Enrollment, Release and Installation | Keep first pin, exact-byte authorization/floors and native install/replacement/recovery/startup as separate owners; installed bytes and ACK do not qualify a Service journey |
| Custody | Retain purpose-specific private authority and approved signing; no generic signing right or shared authority across domains |

Compatibility follows each current owner and accepted ADR, not a universal
state-conversion procedure. [ADR-0117](../adr/0117-reset-closed-service-formats-to-v3.md)
selects fresh Service v3 roots and Links: no old Service reader, fallback,
adoption or conversion; old bytes remain untouched and are refused before
effects. [ADR-0113](../adr/0113-retire-retained-alpha-compatibility-surface.md)
retires Naming and corpus readers without conversion or deletion. The separate
The sole Connection Interface uses AAI4 byte-stream framing. Retired requests
are refused before Application owner I/O.

Prepare the authorized candidate's exact binaries, configuration and units
before accepting its traffic. Installed replacement quiesces new predecessor
Jobs, permits at most the existing five-second drain, terminates and joins
remaining work, and adopts only the authenticated exact artifact/generation.
Mixed or unknown peer generations are unavailable. Installation's journal,
fresh Release proofs and original predecessor/startup custody govern interrupted
replacement and recovery; a generic conversion phase or copied facts grant no
permission to mutate, select or start a generation.

Preserve every retained State, Admission, Publication/withdrawal, Release and
Hosting floor under its owner. Fresh Service roots do not authorize resetting
unrelated histories. Do not migrate unused old Transit Grants, live joins,
private caches or volatile keys; retain applicable spend tombstones through
their former expiry. Issuer/receiver roots use their authenticated duty/key and
explicit creation/reopen contracts. No conversion issues a Service Credential
or resurrects erased Instance material. Deletion/reset is not recovery.

Rollback of executable bytes requires fresh Release authorization and a
candidate supporting the adopted protection generation. A predecessor that
only implements a retired generation cannot resume network work. Restoring
backups cannot lower floors or resurrect admissions.

Component dependencies and full-domain acceptance are different boundaries.
Existing Installation artifact/startup and qualified Execution components
support Publication/Connection using already implemented Route transport.
Full Route acceptance consumes the genuine Connection result; complete
Installation acceptance consumes the integrated Service journey. The exact
handoff gates, source identities and current hold belong to
[#497](https://github.com/dianabuilds/ardents-network/issues/497), not another
implementation queue here. Complete migration and P1–P11 system trials remain
required for whole-candidate qualification.

## Consolidation verification

[ADR-0086 in the accepted design revision](https://github.com/dianabuilds/ardents-network/blob/e6168f167332f5a77f02613cc7f30a35a0c49787/docs/adr/0086-consolidate-protected-network-and-retire-predecessor-runtimes.md)
preserves this entire acceptance contract for the changed consolidated candidate.
Each bounded refactor/retirement includes its affected behavior checks and owner
documents. Do not defer them into the final system campaign. The AAI2 removal
is gated by retained binary-stream, fragmentation, half-close, cancellation
and terminal cases through AAI4 with strict version refusal before Application
owner I/O.

Final qualification separates ordinary installed Carrier journeys (TCP/TLS
now; QUIC once its return under ADR-0136 is qualified),
durable admission/adoption failures (P5/P7/P10), wire/volatile lifecycle (P2/P7),
resource cost and floods (P5/P8), confinement/worker loss (P6/P7), complete role
observations and honest correlation diagnostics (P3/P9), cryptographic bindings
(P4), and exact supply-chain closure (P11). P1 is exercised by the installed
journeys. Every applicable case and numeric bound above remains required;
splitting execution into issues never waives a case. Bind all results to the
same declared source/build candidate and invalidate affected evidence after
changes. Historical results do not automatically qualify the new composition.

Existing lifecycle tests should exercise real owners through their consumer
seams. A retirement replaces a supported old positive path only after its
contract change, with explicit negative entrypoint tests and retained required
migration evidence. Architecture/profile/deadcode inventories change with the
owning implementation, not by excluding a failing required path.
