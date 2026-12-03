---
status: accepted
date: 2026-09-09
---

# Activate one data lane after an authenticated Rendezvous pair

## Context

The Product Owner approved the exact JOIN-to-data proposal on 2026-09-09.
[R-154](https://github.com/dianabuilds/ardents-network/blob/c58268d72f1eaeae173144e76d32d50986de2a77/docs/archive/research/records/r-154-join-data-lane-transition.md) records the gap:
ADR-0081 specifies the JOIN body and opposite-side pairing but does not define
how that operation creates an accepted data lane. Ordinary OPEN selects a real
next Node and cannot supply an unchecked self-hop at Rendezvous.

## Decision

Use the [JOIN transition](../technical/protected-route-protocol.md#rendezvous-join-data-lane-transition)
on a dedicated, independently admitted class-2 role TLS channel for each side.
HELLO/ADMIT/ACCEPT remain on lane 0. Exactly one JOIN operation 5 uses local odd
lane 1, without OPEN. Only an accepted fixed RESULT on that lane, matching the
local request nonce after opposite-side pairing, activates its framed data.

Keep the independently admitted byte/time reserve. Setup expires at the
earlier JOIN deadline or ten seconds from its
reservation; pairing never extends the original data or Work Safety lifetime.
Existing BYTES/CREDIT/EOF/CLOSE carry Service TLS ciphertext and all accounting.
The pairing owner maps the two local lanes without copying their operation
nonces or lane identifiers between role TLS channels. Source JOIN and capsule
submission proceed concurrently after their tokens are durably marked.

This completes the closed candidate grammar. It adds no authority, token class,
identity, next-hop choice, dependency, protection mode or raw-stream fallback.
A candidate lacking this transition cannot participate in this data path;
existing floor-preserving artifact/profile adoption remains required.

The setup ceiling is amended to thirty seconds by
[ADR-0121](0121-bound-installed-connection-setup.md).

The Product Owner approved revising the fixed receive window on 2026-11-29
after the [80-ms and 300-ms paired controls](https://github.com/dianabuilds/ardents-network/issues/1069#issuecomment-7252127961).
Each endpoint reserves its offered receive window of 64, 128 or 256 KiB from
the original framing memory budget before sending JOIN. Prefer 256 KiB when
there is capacity. The paired RESULT echoes the local offer and grants the
counterpart's offer for sending. Version 1 binds these fields in the fixed-size
request and result. An incompatible version or grant refuses before data.
Credit frames continue to grant at most 64 KiB from actual consumption.

[ADR-0139](0139-expand-the-funded-data-join-receive-window.md) amends the offer
set and selects the version 2 data JOIN transport edition.

## Consequences

Implement the actual pairing and framed data owners before claiming the full
text journey. Required evidence includes both Carriers, refusal before pairing,
wrong lane/nonce/profile/context, duplicate/third side, malformed padding,
setup expiry, data beyond setup but within original admission, bounded credit
and aggregate bytes, directional EOF, cancellation and joined shutdown.
Selection does not prove these behaviors, installed confinement, latency or
privacy qualification. Prior net.Pipe fixtures remain scoped component evidence.
