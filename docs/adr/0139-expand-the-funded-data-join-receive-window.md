---
status: accepted
date: 2026-12-03
---

# Expand the funded data JOIN receive window

## Context

The 256 KiB offer selected in [ADR-0083](0083-activate-joined-rendezvous-data-lane.md)
limits progress when the peer's consumption and returned CREDIT span a larger
bandwidth-delay product. The [R-173 comparison](../research/records/r-173-node-carrier-data.md#join-window-and-credit-feedback-on-native-linux)
isolated it on a genuinely paid 33 MiB transfer. The Product Owner authorized
reworking the CREDIT path.

## Decision

Each data JOIN side selects the largest of 768, 704, 256, 128 and 64 KiB that
its original framing budget can reserve before sending JOIN. The offer covers
the exact receive allocation and existing JOIN staging. At selection, leave
enough free space in the same budget for one maximum JOIN frame and one
maximum enclosing frame on each Forwarding level. A normal fully funded
prefix can offer 704 KiB while keeping that space.
The paired RESULT echoes the local offer and grants the opposite side's offer.
Version 2 keeps the fixed request and RESULT shapes. A CREDIT still grants at
most 64 KiB earned by actual consumption.

Pin `ardents-route-v3-data-join-2` in the inner TLS handshake for the
authenticated data JOIN purpose. Each side selects that exact protocol from
the original purpose. A mismatched peer fails before JOIN-role presentation
or spend. Carrier TLS and the other inner roles use their original ALPN.
The signed Network profile and token, paid byte and time bounds are preserved.

## Consequences

Update Endpoint and Rendezvous together for live data JOIN. Smaller offers
in version 2 accommodate contention within the same memory ceiling.
The receiving allocation stays with the original JOIN until physical join.
Installed qualification still requires native file, replacement and cleanup
evidence on the corresponding artifacts.
