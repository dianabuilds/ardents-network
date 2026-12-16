---
status: accepted
date: 2026-12-14
---

# Carry paid bytes on the original channel

The Product Owner accepted the single-denomination alternative on 2026-12-14
after [R-179](https://github.com/dianabuilds/ardents-network/pull/1389).
A full-price reset abandoned nearly half a right at the live refill threshold.
This decision supersedes [ADR-0085](0085-bound-forwarding-replenishment.md)
and the JOIN replacement arithmetic of [ADR-0135](0135-continue-byte-transfers-across-admitted-connections.md).

A fresh class-2 right buys 32 MiB on the original authenticated Forwarding
parent or one side of a paired JOIN. Retain the receiver, peer, purpose,
HELLO, exporter, channel, directional EOF and absolute deadline. Only actual
work may request one lane-zero refill at a time. No child, opposite JOIN
side, replacement channel or other role can use the balance.

Mark presentation durably before emission. Charge the complete ADMIT against
the old balance. At its accounting position require a positive remainder
of at most 32 MiB. Verify authority and reserve the full additional 32 MiB
of joint work wherever a provider quota applies, with original termination
coverage intact, before irreversible spend. Add exactly 32 MiB to that
remainder. The resulting balance is at most 64 MiB. Preserve cumulative
debits, concurrent traffic and outstanding holds. Charge ACCEPT once to
the same account. The holder commits the increment only on the matching
successful ACCEPT. An uncertain ADMIT retires the channel without refund.
Exact replay of a separately sequenced renewal cannot add another increment.

[ADR-0140](0140-renew-admission-on-live-connections.md) governs time renewal.
Paid volume grants no extra time, rate, queue, child credit or physical
capacity. Stop, cancel and join physical borrowers before returning capacity.
The PO approved returning proven unused capacity after the attempt joins.
[Non-exposure proof](https://github.com/dianabuilds/ardents-network/blob/3ec71f439/docs/research/records/r-179-transfer-funding.md#a-provable-special-case-before-physical-exposure)
requires a detached, uncharged ADMIT on the holder or no Grant on the receiver.
The initial and termination reserves remain. After exposure the aggregate
interface reading supplies no proof of settlement. Never release on a timer.
There is no change to the class, tariff, token, frame layout or issuer quota.
Closed participants must use matching accounting rules. The wire alone
cannot detect a peer still resetting its balance. Such a peer can exhaust
its smaller allowance early. No mixed-version qualification or fallback.

## Local allocation exhaustion during JOIN preparation

The 16 MiB threshold starts preparation. Missing local stock or a Forward
or Control allocation refusal before token presentation leaves paid traffic usable on the same
live acquisition. Retain that one outcome without retry. Charge each covered
frame through all original layers and preserve the 16 KiB control reserve
for payload admission. Surface the refusal when the frame needs an additional right.
A local shortage alone is no physical cleanup failure. Authority, deadlines,
cancellation, uncertain presentation, network and mixed failures retain
their existing stop and cleanup rules.

## Evidence for returning exposed work

The [PO decision](https://github.com/dianabuilds/ardents-network/issues/1390#issuecomment-7701326739)
requires the local owner of all traffic on the configured interfaces to
prove that a specific portion has physically finished and all its billed
effects are included in the same provider period and directions. This
includes unrelated traffic in the period total and any delayed charges
in the portion's lifetime. Hosting must verify continuity and apply the
return at most once while retaining original work and termination coverage.
No peer, role, elapsed time or aggregate delta can supply this proof.

The [closed-link experiment](https://github.com/dianabuilds/ardents-network/blob/751240e3f/docs/research/records/r-179-transfer-funding.md#local-accounting-with-one-independently-joined-portion)
demonstrates the condition only for that link. On 2026-12-15 the Product Owner restricted
staged return to managed links. An isolated owner must control the transport
sockets and enforce one physical limit before charging in both directions
on every selected interface, including unrelated traffic. A downstream
receive filter acts too late. Neither an OS account nor an aggregate counter
identifies the work of an individual consumer.

Each consumer needs its own bounded local permission before queueing work.
Sharing a transport never pools paid balances. Ordinary requests must not
consume protected termination capacity. A controlled link is necessary but
insufficient without the settlement proof above. No current host adapter
qualifies. Keep exposed work reserved until normal physical retirement.
