# Installed text-worker stop policy checks

Run `make text-worker-policy-check` as root in the selected Ubuntu
systemd/polkit environment after installing the verified worker rule.
This runner checks authorization only; it does not install policy, start or
stop services, issue a worker Grant, or qualify complete host confinement.

The installed root-owned rule must be present at
`/usr/share/polkit-1/rules.d/50-ardents-text.rules`. The distinct unprivileged
`ardents-endpoint` and `nobody` accounts and preinstalled `pkcheck`, `setpriv`,
`stat`, `awk`, `sleep`, `timeout`, `id`, `systemctl`, `cmp`, `uname`, and
`dirname` are required. The runner accepts three Ubuntu x86-64 and systemd pairs
(22.04/249, 24.04/255 and 26.04/259). It checks root:root mode 0644, the
absence of symlinks and the installed rule bytes against this checkout. Missing prerequisites
or an unexpected authorization result fail the run, never skip it.

The root driver creates one finite sleep subject per account, queries polkit
with that exact PID/start time/UID, and kills/joins only its own subjects. Root
is necessary because the maintained Ubuntu polkit restricts callers supplying
action details. Each subject lives for up to 240 seconds to cover 37 queries bounded
at five seconds each. Cleanup joins it before moving to the next account.
Each noninteractive query must deny direct unit management, including a
correctly spelled reader or publisher instance owned by Endpoint. A denial
or a challenge requiring administrator authentication is accepted. A successful
grant, tool error or timeout fails the test.

Capture the complete output and installed systemd, policy package and rule
versions. The installed lifetime tests separately observe retirement of the
selected original worker and survival of its sibling.

## Operating-system component inventory

The signed JavaScript rule denies direct unit management on backends that
load it. Jammy's distribution Local Authority runs without a grant for the
Endpoint. Worker retirement uses systemd service dependencies and an
authenticated local Unix connection on all three versions.

The operator installs the security-updated Ubuntu packages as part of the
verified environment and records their actual versions with the evidence:

```sh
dpkg-query -W systemd polkitd libpolkit-agent-1-0 libpolkit-gobject-1-0 libduktape207 libglib2.0-0t64 libpam-systemd sgml-base xml-core
uname -r
systemctl --version
sha256sum /usr/share/polkit-1/rules.d/50-ardents-text.rules
```

The [Ubuntu package record](https://packages.ubuntu.com/noble/polkitd) supplies
the distribution provenance; the [polkit rule contract](https://raw.githubusercontent.com/polkit-org/polkit/124/docs/man/polkit.xml)
and [systemd 255 action details](https://raw.githubusercontent.com/systemd/systemd/v255/src/core/dbus-util.c)
supply the authorization mechanism. Accessed 2026-09-08. An installed version
or a passing permission matrix is not evidence that every host package has
passed the repository's maintenance/vulnerability acceptance rule. That
inventory and current finding disposition remain required for host acceptance.
