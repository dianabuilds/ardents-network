---
status: accepted
date: 2026-12-15
---

# Bind managed Hosting periods to one continuous transport owner

The Product Owner accepted a separate versioned format for newly provisioned
managed periods. This extends [ADR-0141](0141-carry-forward-paid-bytes.md).
Reusing a local permission can let a surviving socket charge a new grant.
A new journal alone also starts numbering again. Even revocation cannot
recall bytes already queued.

Keep ordinary journals and their accounting unchanged. Neither format may
interpret the other or automatically migrate it. A managed period requires
an isolated socket owner controlling every billed direction before charging,
including unrelated traffic. Keep one physical ceiling and individual
permissions. Neither the line binding nor a permission travels on the wire.

The first eligible line is an operator-prepared isolated Linux pair.
A separate local supervisor controls both sides of the managed line.
It can fence the transport independently even if a socket copy survives.
It receives no Route keys, record contents, bearer rights or authority to
issue paid volume. Route owns the authenticated transport and its physical
join. Admission owns rights and Hosting alone decides coverage and return.
Loss of supervision stops work with coverage retained. A process identity
or successful socket close cannot substitute for independent enforcement.

For autonomous operation, the Product Owner authorized one separate
operator process with NET_ADMIN confined to the prepared subordinate
Linux user and network namespaces. It can consume fixed phase transitions
and read their counters. Trust the provisioner to establish the pair,
fail-closed rules and descriptor custody. Give the operator no host network
authority, traffic sockets, journal, Route keys, records or issuing power.
The supervisor and transport remain unprivileged. A malformed phase or
unverifiable handoff keeps the generation covered. The first implementation
consumes a single fresh pair once and refuses successor activation.

The approved first Endpoint consumer is a single-use installed Reader.
Acquire its private work permission before startup. Keep the same installed
identity, worker confinement, signed destination, authentication and Source
handoff. Claim one request before route setup. A second request, an
incomplete activation or a replacement on this line must fail. Report local
completion only after the request result, local framing, Route, worker and
participant cleanup have all joined. Ordinary startup retains recovery.

Only the transport owner may request termination coverage once per
generation. Seal ordinary submissions across its consumers and drain
their pending work before signaling protected termination. A directional
EOF needed to elicit a reply stays within the work limit. Waiting for
the reply before that EOF could block both sides. When local Data has
drained and this Attachment has received the peer Terminal, the next
terminal control waits for the protected phase. It can be a receipt
when both EOFs cross. Work exhaustion before that point fails closed.
Never borrow the protected allowance to finish an open direction.
The supervisor checks the original generation and waits for confirmation
of the operator's one-use transition before acknowledging the owner.
A signal conveys no content or paid rights. Missing confirmation stops
the exchange and retains coverage. It cannot prove a physical join.

Hosting commits a non-repeating local generation high-water mark together
with coverage before activation. Bind it to the original line and period.
A single surviving supervisor must independently verify and consume the exact
predecessor. Cancellation burns the number. Refuse exhaustion, uncertain
handoff, discontinuity and replay. Never replace a missing owner by resetting
the journal. Complete loss of supervision has no automatic recovery.

Within a covered generation, split the original ceiling into measured
spend since activation, admitted traffic awaiting measurement and unused
permission. Their sum stays fixed. The measured period total never decreases.
Preserve termination coverage. No part returns early. Stop submissions,
revoke, join physical users and reconcile every admitted charge before
returning unused coverage once. Time and process exit cannot prove completion.

Only an explicitly provisioned contiguous successor on the same line may
inherit the number after verified quiescence and expiry. Preserve the new
period's own charged floor. Require continuous counters and exclusive custody
through the switch. With no proof, keep coverage and refuse new activity.
This trades availability for an intact physical limit. It grants no new
Admission rights, rate, retry, deadline or shared role balance.
