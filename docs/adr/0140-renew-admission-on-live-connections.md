---
status: accepted
date: 2026-12-12
---

# Renew Admission and continue a live file transfer

A provisioned Reader or Publisher with current access may start after idle
time, including after all previously issued tokens expire. A healthy transfer
can finish regardless of file length and elapsed time, subject to continuing
authority, available storage and service within its admitted load envelope.
A finite offline inventory leaves both a latest start and a maximum amount
of transferable work. Increasing that inventory cannot remove either limit.

## Decision

Offline Admission Custody delegates one online, purpose-limited signer for
short Permissions on a specific Network and Issuer duty. It tracks revocable
role enrollment and meters signed class maxima durably. Two protected unopened
one-use inputs support cold activation and replacement. Atomic consume and
exact retry prevent duplicate authority across crashes. The restricted
Bootstrap Prefix admits one pinned authorization destination with bounded work.
The ordinary Issuer still charges blind issuance before signing under its
65,536-token rolling-hour duty ceiling. Receiving durably spends each token.
The authorization signer learns enrollment activity. Neither enrollment nor
file or JOIN identifiers pass to spending receivers.

Authorize sequenced renewal of bytes and time on the original authenticated
Forwarding parents and JOIN, independently on each side and under configured
Hosting capacity. Reserve, spend, and install the successor before acknowledging
it. Retrying the exact exchange returns its original effect and deadline. A
time-only renewal preserves remaining bytes. Preserve the authenticated peer,
snapshot, accounting, directional EOF and Terminal. Network verifies common
key schedules and successor authority. Each participant verifies current Work
Safety and the earlier applicable bounds before effects.

Once Route selection expires, the old Prefix refuses new child openings.
Only the authenticated parents and JOIN side already serving the live transfer
may continue under their confirmed successors. For subsequent Permission and
Issuer exchanges, the Endpoint selects a payment Source through normal
scheduled selection in the same Isolation Context or Publisher role. It may
coexist with the original physical Prefix while paying for that transfer.
Both use the same enrollment meter and retained Stock owner. New tokens bind
to the original receiving duties and are presented on their original channels.
Each physical Prefix owns its own Hosting capacity and joined retirement.
No file, enrollment or cross-path identifier is introduced at spend.

Service Authority separately delegates a signer for one enabled Target,
Instance key and publication. A successor Credential can overlap for 60 s
solely for this identical binding. Authenticate the successor over the existing
Service Connection before cutover. This amends the immutable original-expiry
rule in [ADR-0135](0135-continue-byte-transfers-across-admitted-connections.md)
and the original Credential ceiling on the logical Connection for this
authenticated renewal. Cancellation, explicit withdrawal and loss of authority
retain their effect. Offline keys stay outside both online roles.

After physical loss, both surviving Endpoints can authenticate a fresh
Attachment on the selected Carrier to the same logical Connection, reconcile
confirmed offsets and replay missing bytes. Keep the existing three-proposal,
15-second recovery episode within confirmed authority. Cold Admission after
process loss is a fresh operation.

After idle time, an Endpoint may verify missing signed Epochs as historical
links from its retained digest to the current Epoch. Historical links grant
no runtime authority. Only the current Epoch and its current signed profile
can admit work. If the configured Sources lack the necessary history, the
send waits for recovery under the existing Source retry and exposure limits.

## Consequences and qualification

New availability dependencies and the residual exposure of issued rights are
explicit trade-offs. The [approved R-177 contract](../research/records/r-177-closed-admission-authorization-and-capacity.md#contract-submitted-for-approval)
specifies the role budgets, 120 s Permissions, key schedule, residual authority,
credential renewal, retry and compaction rules. Initial load is one installed
Reader, one Publisher and one active transfer. Candidate rates, lead times
and effective capacity require measurement.

Qualification requires the ordinary installed file commands over TCP/TLS and
QUIC, controlled time, a 48 h idle start, renewal on the original JOIN across
byte, lease and Credential limits, and recovery of a broken Attachment. Check
each directional digest and byte count, one authenticated Terminal, successful
command exits and zero retained reservations after join. Compare cold and warm
latency, useful throughput, stalls, and memory under the same offered load.
