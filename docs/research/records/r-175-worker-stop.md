---
id: R-175
status: completed
started: 2026-12-11
---

# Stopping one original worker on Ubuntu

## Decision this unlocks

Select a way for Endpoint to request physical retirement of one original
worker on an installed Jammy host with systemd 249 and polkit 0.105.

## Current contract

The [worker confinement contract](../../technical/application-confinement.md)
requires separate DynamicUsers, the original invocation, and a retained cgroup
observation through physical retirement. [ADR-0119](../../adr/0119-bind-protected-endpoint-generation-to-release.md)
fixes the complete signed inventory. A new unit would need an authenticated
inventory migration and pre-start verification.

## Hypothesis and falsification

One systemd-managed lifetime service per worker may let Endpoint terminate the
original lifetime process through an unprivileged pidfd. The worker would bind
to that service with BindsTo and After. Reject the design if a sibling stops, a
foreign worker can signal the lifetime process, the old descriptor reaches a
replacement, a reused dependency can retire a new invocation, or any original
descendant survives. Include worker restart under the same unit name and
reactivation while the previous lifetime service is still active. A successful
signal or manager job alone does not establish retirement.

A second candidate gives the monitor an identity distinct from the Endpoint and workers. A one-use Unix
stream authenticates its peer with SO_PEERCRED, the Endpoint unit’s MainPID
and the accepted worker’s original peer identity. Endpoint verifies the monitor
process and manager invocation before retaining that connection. Reject if
another process with the same service UID can arm the monitor, closing one
connection retires a sibling, or an old connection retires a replacement.

## Evidence plan

Inspect the installed policy backend, run the control as an ordinary service
account, retain independent original process and cgroup observations, and
exercise the same procedure on Jammy and Noble. A separate qualification key
authenticates experimental inputs. A manager mechanism experiment precedes
changes to Enrollment, worker admission, or the signed artifact.

[Jammy Local Authority](https://manpages.ubuntu.com/manpages/jammy/man8/pklocalauthority.8.html) ·
[systemd 249 unit dependencies](https://www.freedesktop.org/software/systemd/man/249/systemd.unit.html) ·
[Linux pidfd signals](https://man7.org/linux/man-pages/man2/pidfd_send_signal.2.html)


## Observations and options

The Jammy guest used Ubuntu's polkitd 0.105-33ubuntu0.2. The normal Endpoint
published and drained a worker. A separate noninteractive authorization query
for an allowed publisher instance returned status 2. The Local Authority
matches Identity and Action. It cannot condition a grant of the systemd
manage-units action on its unit and verb details. An action-wide grant would
also authorize unrelated services and operations. The distribution lists
polkitd 124 for Noble. Sources accessed 2026-12-11.
[Jammy package](https://packages.ubuntu.com/jammy-updates/polkitd) ·
[Noble package](https://packages.ubuntu.com/noble-updates/polkitd)

A trusted process under the Endpoint UID can retain a pidfd for a lifetime
service running as that UID. With reciprocal BindsTo, a single After order,
PartOf on the lifetime unit, and KillMode=control-group on the worker, both
managers retired the original process tree. The sibling remained active and
signaling the retired descriptor after a same-name restart returned ESRCH.
The qualification driver hung disposing its two observer processes after
recording the assertions. This run supplies component observations only.
A process sharing the Endpoint UID has the ordinary kernel right to signal
other processes with that UID. A retained pidfd prevents PID reuse but
cannot authenticate who originally opened the worker.

The authenticated stream uses a separate lifetime service for each worker.
Its fixed monitor accepts one connection after checking peer PID and UID
against the original activation and the service manager’s Endpoint MainPID.
The Endpoint verifies the monitor’s kernel credentials, the reciprocal unit
dependency and both manager invocation IDs. Closing its original descriptor
retires the monitor; PID 1 owns termination of the bound worker, including
its descendants. A new invocation requires a new connection.

In the Jammy experiment a monitor under a DynamicUser could accept a Unix
connection, but the system bus disconnected its read-only MainPID request.
The monitor refused before sending a positive acknowledgment. Upstream
documents the same dbus-daemon and dynamic-UID interaction. A dedicated
static service identity can perform the read while remaining unprivileged
and separate from each worker DynamicUser.
[Upstream systemd issue](https://github.com/systemd/systemd/issues/22737)

A privileged stop broker would add a privileged request parser and privileged
manager calls. The unprivileged lifetime connection lets systemd apply its
existing cgroup lifetime rule. A direct signal to a worker does not establish
retirement of its descendants. The Product Owner selected a single v2 protected inventory for Ubuntu 22.04,
24.04 and 26.04 with no v1 compatibility. The dedicated static monitor identity
and per-activation authenticated Unix connection are its implementation
boundary. The qualification-only pidfd design is retired.

The static-account experiment on Jammy, Noble and Resolute retained independent
original process and cgroup observations. The original tree retired in 1.46 s,
1.62 s and 1.74 s respectively. A sibling survived, a foreign UID and a different
process under the Endpoint UID were refused, and closing a stale connection
left a same-name replacement alive. These measurements cover the signed
mechanism experiment. The installed product uses the separately signed Go
monitor and the normal Enrollment and Release checks.
