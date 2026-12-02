---
status: accepted
date: 2026-11-30
---

# Reserve a bulk Forwarding window before paid admission

The installed directional trace for [#1069](https://github.com/dianabuilds/ardents-network/issues/1069)
identified fixed Forwarding credit as a rate limit. The 64 to 256 KiB
control increased duplex goodput by 3.16× and 2.65×. Raising only the
dedicated JOIN window from 256 KiB to 2 MiB did not give a comparable gain.

The selected TCP/TLS and QUIC Carriers use one coordinated ALPN revision,
`ardents-route-v3-forwarding-credit-1`. The signed Network profile and
persisted authorities retain `ardents-route-v3`. Incompatible TLS peers
refuse before presentation or receiving spend. Both ends of a paid
Forwarding parent reserve a 1.5 MiB receive window before the matching
pre-admission exchange. The parent can lend one window per direction to
one eligible child at a time. It returns the original reservation after
joined retirement. The signed authority, finite role spend, existing
4 MiB Prefix and 64 MiB Node bounds, separation of control capacity, and
exact failure ordering apply throughout.

The [Route owner](../technical/protected-route-protocol.md#flow-control-and-scheduling)
defines wire and admission order. The larger credit requires an installed
comparison before it supports an installed goodput claim.

## Dedicated JOIN framing revision

The installed 97 MiB transfer spent about 115 seconds outside segment
transitions while paired direct TCP moved the payload in under five seconds.
At the 16 KiB framing bound, the ciphertext of a 48 KiB Service record
requires several separate checked JOIN writes. The coordinated
`ardents-route-v3-join-batch-1` ALPN allows up to 64 KiB in an activated
dedicated JOIN BYTES frame. Each receiving side reserves the larger frame
capacity before spend. Holder frame and TLS staging capacity are reserved
before the JOIN offer and remain held through the original joined cleanup.
The previous ALPN refuses before Admission. Each frame still crosses the
currentness, credit, byte-accounting and physical output boundaries.
