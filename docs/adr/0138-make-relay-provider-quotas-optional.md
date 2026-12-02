---
status: accepted
date: 2026-12-01
---

# Make provider traffic quotas optional for file clients and relays

## Context

The installed Endpoint opened a provider-period journal before exposing its
Reader listener. That journal counts traffic from all processes on the named
interfaces and requires continuity across observations. An OS restart could
therefore prevent a file client from starting. The Product Owner selected
ordinary file transfer without this dependency and optional provider quotas
for installed Forwarding and JOIN relays.

## Decision

An installed Endpoint runs without whole-interface accounting, including on an
upgrade with an old client journal. Leave that journal intact. A Forwarding or
JOIN operator selects a quota by supplying its root and work and termination
bounds. An installation without that group grants its service access only to
the State, participation and receiving-spend roots. A configured path that
cannot be reopened or a quota with insufficient capacity still refuses work.

This amends the provider reservation requirement of
[ADR-0085](0085-bound-forwarding-replenishment.md) and
[ADR-0135](0135-continue-byte-transfers-across-admitted-connections.md) for
these roles. Network authority, durable token spends, finite admission, receive
credit, queue capacity, deadlines and physical retirement apply in either
configuration.

## Consequences

An unmetered relay makes no provider-period spending guarantee. Switching an
existing metered relay requires an operator change to its pinned configuration
and matching unit. Losing its journal cannot change its selection. Issuer,
Descriptor and Introduction installations continue to use their existing
provider budgets.
