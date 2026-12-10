#!/bin/sh
set -eu

# Explicit tools-install only. Use authenticated package metadata already
# provisioned on the dedicated stand and refuse removals or unrelated upgrades.
test "$(uname -s)" = Linux
test "$(id -u)" -eq 0
. /etc/os-release
test "$ID" = ubuntu
case "$VERSION_ID" in 22.04|24.04) ;; *) exit 2 ;; esac
test "$(dpkg --print-architecture)" = amd64

LC_ALL=C
export LC_ALL
set --
for package in qemu-system-x86 qemu-utils xorriso; do
    version=$(apt-cache policy "$package" | awk '$1 == "Candidate:" { print $2 }')
    test -n "$version" && test "$version" != "(none)"
    set -- "$@" "$package=$version"
done
plan=$(apt-get -s --no-remove --no-upgrade --no-install-recommends install "$@")
printf '%s\n' "$plan"
agent_before=
if ! printf '%s\n' "$plan" | grep -Eq '^0 upgraded, [0-9]+ newly installed, 0 to remove'; then
    test "${ARDENTS_TEST_VM_AGENT_UPDATE:-}" = 1
    test "$VERSION_ID" = 24.04
    printf '%s\n' "$plan" | grep -Eq '^1 upgraded, [0-9]+ newly installed, 0 to remove'
    upgraded=$(printf '%s\n' "$plan" | awk '/^The following packages will be upgraded:$/ { getline; print $1 }')
    test "$upgraded" = qemu-guest-agent
    agent_before=$(systemctl show qemu-guest-agent.service -p LoadState -p ActiveState -p UnitFileState)
fi
DEBIAN_FRONTEND=noninteractive apt-get --yes --no-remove --no-upgrade --no-install-recommends install "$@"
if test -n "$agent_before"; then
    agent_after=$(systemctl show qemu-guest-agent.service -p LoadState -p ActiveState -p UnitFileState)
    test "$agent_before" = "$agent_after"
    printf 'qemu-guest-agent %s\n' "$(dpkg-query -W -f='${Version}' qemu-guest-agent)"
    printf '%s\n' "$agent_after"
fi
for selection do
    package=${selection%%=*}
    installed=$(dpkg-query -W -f='${Version}' "$package")
    test "$installed" = "${selection#*=}"
    printf '%s %s\n' "$package" "$installed"
done
