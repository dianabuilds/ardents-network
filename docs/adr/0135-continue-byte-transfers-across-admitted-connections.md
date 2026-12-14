---
status: accepted
date: 2026-11-28
revised: 2026-12-01
---

# Keep a byte transfer on its authenticated connection

[ADR-0140](../adr/0140-renew-admission-on-live-connections.md) selects authenticated renewal of Admission, same-Instance authority and live Connection leases for continuous file transfer. Installed evidence applies to the exercised artifact.

[ADR-0134](0134-use-one-application-byte-stream.md) selects the same
bidirectional Application stream for files and interactive input. The Product
Owner selected continuous delivery on the original healthy channel. This
decision supersedes the planned connection rotation in earlier revisions.

## Transfer and recovery

Resolve the Target and authenticate its Instance when opening the Service
Connection. Both endpoints stream ordered bytes over that connection while
their original authority, expiry and resource reservations permit. File
length and directional offsets never trigger a lookup, handshake or second
attachment. Cumulative acknowledgements track the replay position. Bounded
queues apply backpressure independently of the total file length.

If the physical attachment breaks, Connection automatically attempts recovery
to the same Target, Instance and publication within the original recovery
window. Authenticate the replacement, reconcile both directions and replay
only missing bytes. Preserve directional EOF and report one authenticated
terminal outcome. Revocation, expiry or exhausted recovery stops the transfer.
Retain outstanding physical work until joined cleanup.

Publication stages a stable local read into a private immutable snapshot
under a finite storage reservation. Stream bounded portions and release
storage after withdrawal and the original readers have joined.

## Funding an active JOIN

On a paired JOIN only, its holder may present one fresh class-2 ADMIT on
lane zero of the original role TLS connection. Apply the same original
receiver, TLS exporter, HELLO, purpose, durable spend and [configured provider reservation](0138-make-relay-provider-quotas-optional.md)
requirements as initial admission. Charge the complete request to the old
allowance. Once the receiving owner has reserved the additional work and
spent the new right, [add 32 MiB to that side’s remaining allowance](0141-carry-forward-paid-bytes.md) at
the request's accounting position. Concurrent traffic stays charged. Return
one charged lane-zero ACCEPT to that holder. Serialize the response with
the original writer. The opposite side receives no refill message, grant or
additional byte allowance. Retire an ambiguous exchange with the channel.

The original expiry, peer binding, byte positions and directional EOF
survive replenishment. Each side funds its own forwarding parents and JOIN.
The next allowance requires actual consumption on a live transfer. Missing
rights cannot fund data, and receipt of a Service acknowledgement cannot
fund Route work. Coordinate the Route ALPN and Endpoint stream grammar
cutover, with incompatible peers refusing before the new grammar is used.

## Qualification

On the same installed pair, compare elapsed time and useful bytes with the
previous build and a direct Carrier transfer. Exercise a healthy transfer
larger than a JOIN allowance in both directions and count authenticated
openings. Separately interrupt one live attachment, verify the resumed
content, unique terminal outcome and resource release. Check refusal after
revocation, insufficient funding, and incompatible protocol negotiation.
