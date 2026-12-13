---
status: accepted
date: 2026-10-21
---

# ADR-0123 — Bind each installed infrastructure invocation to its own generation

## Gap and authority

ADR-0119 authenticates an Endpoint program and protected Endpoint resources.
`installation.ProgramTarget`, `GenerationTarget`, enrollment's closed inventory,
the fixed unit and private startup consumer all enforce that scope. A manifest
Node companion is neither a Node Release authorization nor a Source generation.
ADR-0120 authorizes its recorded qualification operation, not an unspecified
infrastructure target or another bootstrap acceptance. No accepted decision
previously supplied that extension. The Product Owner accepted this decision
on 2026-10-21. Contract acceptance does not establish implementation,
qualification or the separately required exact bootstrap acceptance.

## Decision

1. Keep Release, Enrollment, Installation, Network, Source, Node and native
   process owners separate. Add a closed infrastructure generation contract,
   initially for one Direct-Origin Source; admission of each named
   Node invocation requires its complete inventory and native evidence.
2. Use a distinct executable target `ardents/linux-amd64/node` and one descriptor
   target `ardents/linux-amd64/infrastructure/<invocation>`, where invocation is
   exactly `source`, `forwarding`, `issuer`, `descriptor`, `introduction`,
   `join` or `authorization`. Require two fresh coherent Release authorizations from the same
   frozen metadata/local/reference observation and retained floors. Do not
   reinterpret either Endpoint target, overload Release custom fields, or
   derive successor permission from the initial pin or Node companion.
3. Authenticate a canonical, finite descriptor and exact program/unit-template
   bytes as specified by the [technical contract](../technical/network-route-node.md#proposed-installed-infrastructure).
   Local configuration, runtime credentials, State and other mutable histories
   are separately bound installation inputs, never signed release resources.
   Resource-only change requires a strictly forward generation; a changed
   command adapter also requires fresh exact artifact admission.
4. Keep existing enrollment-v3 and Endpoint inventories unchanged. An explicit
   infrastructure initial verifier must check an independently delivered pin,
   closed inventory and the actual running infrastructure executable before
   producing initial provenance. Define its separate closed inventory; never
   accept a new companion by relaxing v3 or its running-artifact gate. The
   exact initial format and its independent verification are part of the
   infrastructure artifact implementation, not an inferred existing capability.
5. Bind one non-root account, fixed unit and original process to one selected
   generation. Deny work before physical interruption; join original domain and
   native users before resource release. No automatic restart, update, rollback,
   adoption, root reset or key reload. Unknown original completion refuses a
   replacement and preserves histories and failures. Authorization uses the dedicated
   `ardents-authorization` account. Other installed Node roles use `ardents-node`. The operator binds every role using one provider
   allowance to its original Hosting history. Hosting accounts for all their
   reservations and measured traffic in that history. Source has a separate
   account and no Hosting allowance.
6. Before any isolated installed execution, obtain a completed public bootstrap
   receipt explicitly covering these new targets, actual commands/artifacts and
   remaining qualification limits, accepted by the Product Owner. Preserve the
   independent participant first-pin and effective-family conditions. Existing
   ADR-0120 receipts cannot silently widen their scope.

### Host resource policy amendment (2026-11-28)

The Product Owner assigns general host resource policy to the OS and the
operator. New signed Source and Node service templates inherit CPU, memory,
task and descriptor limits and leave Go runtime tuning to platform defaults.
Their privileged pre-start still verifies the particular signed template,
loaded service, account, confinement, writable roots and exact commands.
The Endpoint template also inherits host accounting. The protected worker's
own containment limits, Hosting byte allowances and durable producer fences
remain product requirements. Existing signed generations use their original
checker and resources. Changing the template requires an authenticated forward
generation and predecessor completion under ADR-0125.

### Node service coexistence amendment (2026-11-29)

An inactive sibling unit file used to block startup and recovery. Its presence
says nothing about outstanding bytes or the selected invocation's processes.
The operator owns the service set. Startup verifies its own loaded unit and
activation triggers. Recovery verifies its own stopped unit, empty kernel scope
and retained histories. The shared Hosting history carries outstanding
reservations across role changes and process failure.

### Permission authorization delivery amendment (2026-12-12)

The Product Owner approves the separate descriptor target
`ardents/linux-amd64/infrastructure/authorization` for the delegated Permission
signer in [ADR-0140](0140-renew-admission-on-live-connections.md). Pair it with
the existing Node executable target. Bind the exact descriptor, service
template, independently approved initial pin and retained Release floors in
the usual infrastructure lifecycle. Its non-root invocation has access to its
own delegated signing material and enrollment history and the Hosting budget
for its admitted work. Offline Custody and Issuer keys stay with their owners.
The original process must stop and join before that history is reopened.
Decision 6 requires an explicit bootstrap receipt covering these artifacts
before installed execution.

## Impact and acceptance

This is a consequential persisted/artifact/authority extension, owned by Software
acceptance with the Product Owner deciding the scope. No new technology or
universal Identity, Control, PKI, repository or signing service is selected.
Existing Endpoint bindings, journals and floors are neither converted nor
reused. Native mechanism reuse requires explicit imports and new exact consumers;
the fixed Endpoint policy is never treated as a generic infrastructure policy.

The explicit Product Owner decision accepts the extension; implementation must verify
independent byte oracles, wrong-target/pin/resource/coherence refusals, retained
floors, initial provenance versus successor authority, exact native startup and
interruption/recovery obligations from the technical contract. Acceptance of this
ADR alone neither selects implementation nor qualifies an installed system.
