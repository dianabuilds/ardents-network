---
id: R-174
title: Live Network observation on the installed data path
status: decided
owner: Product Owner and Codex
started: 2026-12-01
reviewed: 2026-12-01
---

# R-174 — Live Network observation on the installed data path

## Decision this unlocks

Determine whether replacing per-effect file observation in Network State
could close enough of the installed throughput gap to justify changing the
authority observation model. The [Network State contract](../../technical/successor-network-state.md#contracts-for-subsequent-domain-replacements)
requires fresh durable and trusted-time observations. It also provides an
original-State witness for synchronous refusal during a local handoff. The
witness cannot supply the full accepting observation.

## Hypothesis and criteria

A live authenticated profile held by the same State owner can eliminate
most of the synchronous file and scheduling work on the relay path while
retaining current time and owner-driven refusal. An installed 33 MiB file
should gain at least 25% in body throughput if this change alone justifies
being the first protocol redesign. The ultimate target remains 80% of the
paired direct control. Direct measurements bracket each arm and must remain
within 10% both within and across the pairs. Verify the exact bytes,
SHA-256, healthy JOINs, withdrawal and release. The two arms use separate
boots of the same guest images, limiting attribution of small differences.

## Experiment

One external build overlay returns a fresh observation from the same
previously authenticated profile and current trusted time. It retains the
accepted profile and original invalidation generation, and first use or
retirement through an owner transition returns to the full observation. It
omits repeated reads of the accepted record and signed bytes during a stable
period and skips the serialized file-read round. It has a distinct binary
identity and does not enter the maintained build.

The focused race test deletes the durable acceptance record after the
original profile is authenticated, demonstrates that the branch still
uses the original profile, then removes clock evidence and requires denial
and synchronous invalidation. The first case intentionally differs from
the accepted contract. Passing traffic with this overlay measures the
effect of removing those reads and their scheduling under the fixture's
load. A change detector for external file changes requires a separate proof.

## Findings

**Measurement.** The installed Ubuntu x86-64 QEMU pair used TCP/TLS, 12 ms
egress delay on each guest and a 500 Mbit/s rate limit. The last maintained
transfer on those images and the probe gave these body measurements:

| 33 MiB installed file | Body duration | Useful rate | Direct TCP before / after | Share of direct |
| --- | ---: | ---: | ---: | ---: |
| Full profile reads | 34.452 s | 0.958 MiB/s | 21.78 / 22.66 MiB/s | 4.31% |
| Retained profile and fresh time | 24.101 s | 1.369 MiB/s | 23.08 / 24.06 MiB/s | 5.81% |

The body rate increased by 42.9%. Relative to each arm's direct mean, it
increased by 34.8%. The direct means moved by 5.9% across boots. Both arms
delivered 34,603,008 bytes with matching SHA-256, two original JOIN
admissions, four refills, a successful withdrawal and zero retained reserve.
All guest processes and ports closed. The six focused race-test runs
confirmed that clock loss retires the original witness and that deleting
the on-disk record alone does not cause immediate refusal in the probe.
This comparison does not cover a physical pair or installed QUIC. Probe
Endpoint SHA-256 `9f0783b850ffaad203d062b4b72c7f770396ceb376aa9fa84708ce1dc3420866`.

**Inference.** Repeated profile input and its scheduling together account
for a material share of the measured installed body time. The branch
reaches 5.81% of direct TCP, leaving most of the gap elsewhere on the path.
This experiment does not identify a separate disk, mutex or scheduling share.

### One freshly read acceptance record

A separate prototype puts the signed profile and its acceptance fields in
one atomically published, bounded record. State reopens the canonical path
on every observation, checks the exact signed bytes and compares the profile
digest with the acceptance fields. It samples trusted time at the original
point and retains queue and invalidation ordering. Existing two-file records
use their original layout. For new records the detached profile remains an
immutable publication and retry input. Live authority comes from the new
canonical record, so the definition of authoritative storage would change.

**Measurement.** Interleaved A/B/B/A component measurements of sequential
warm `CurrentRuntime` with Go 1.27.4 and `GOMAXPROCS=1` gave these medians over
eight samples per arm:

| Environment | Two files | Combined record |
| --- | ---: | ---: |
| macOS arm64, Apple M4 Pro | 137.58 µs | 64.41 µs |
| Physical Linux amd64 container, Ryzen 9 5950X | 17.74 µs | 9.09 µs |

Both platforms passed the race tests for canonical-record deletion, same-size
byte edits, rename replacement, trailing data, and queued observations that
begin after the original read. Tests also retain synchronous profile-conflict
refusal and the legacy orphan retry.

**Measurement.** The next installed pair of runs used the combined record on
both arms. The healthy and induced-loss scenarios both stopped at publication
before Reader opened. The outer CLI classified both failures as
`document operation unavailable`; the original cause was unavailable. An
instrumented copy of the same implementation succeeded on the next boot. It
verified 34,603,008 bytes and SHA-256, two original JOIN admissions, four
refills, withdrawal and zero retained reserve. Its body was 30.273 s or
1.090 MiB/s with direct TCP 22.93 / 22.93 MiB/s (4.75% of direct). This is
13.8% higher body rate and 10.3% higher direct-normalized rate than the above
two-file reference on a separate boot. Direct-mean drift was 3.1%. Both boots
joined both guests and closed the test ports. This is one successful
instrumented observation mixed with two pre-transfer failures. Recovery with
the combined record and potential effects of the diagnostic build remain
unverified.

## Recommendation

Prototype live State ownership at the Network boundary. It must bind the
current verified generation to each admitted effect, deny effects of a
retired generation before publishing a successor, check absolute trusted
expiry and retain durable conflict floors after restart. Demonstrate how the
runtime refuses external removal, modification and replacement of authority
inputs. A filesystem notification that arrives after an effect cannot prove
the existing fail-closed behavior. Preserve the original full observation
until an alternative has an explicit authority boundary and a causal test
for a change that lands during an admitted read or write.

The combined-record experiment preserves direct reobservation of the newly
defined canonical artifact. The component gain and the observed installed
effect have different sizes. Pursue the complete Route and Service data path
in [R-173](r-173-node-carrier-data.md) before selecting a storage migration for
speed. A later storage change needs a compatibility decision, causal failure
tests, and repeated successful installed healthy and recovery evidence. The
complete data path also needs a paired physical reference and both selected
Carriers before adoption.

## Disposition

The cost is confirmed for the installed QEMU fixture. Both external overlays
remain experiments. The production observation and its current contract
remain in effect.
