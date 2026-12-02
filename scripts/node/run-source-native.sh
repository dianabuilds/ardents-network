#!/bin/sh
set -eu
test "$#" = 1 && test "$1" = '-timeout=3m' || { echo 'Source native profile requires its registered timeout' >&2; exit 2; }
test "$(uname -s)" = Linux || { echo 'Source native profile requires Linux' >&2; exit 2; }
test "$(id -u)" = 0 || { echo 'Source native profile requires a root driver' >&2; exit 2; }
command -v systemd-run >/dev/null
command -v systemctl >/dev/null
test -r /sys/fs/cgroup/cgroup.controllers

: "${ARDENTS_NODE_NATIVE_COMMAND:?canonical Node command is required}"
: "${ARDENTS_NODE_NATIVE_COMMAND_SHA256:?independent command digest is required}"
: "${ARDENTS_SOURCE_NATIVE_TEST:?Source process test binary is required}"
: "${ARDENTS_SOURCE_NATIVE_TEST_SHA256:?independent Source process test digest is required}"
verify() {
    case "$1" in /*) ;; *) echo 'native artifact path must be absolute' >&2; exit 2;; esac
    test -f "$1" && test -x "$1"
    test "${#2}" = 64
    actual=$(sha256sum "$1")
    test "${actual%% *}" = "$2" || { echo 'native artifact digest differs' >&2; exit 2; }
}
verify "$ARDENTS_NODE_NATIVE_COMMAND" "$ARDENTS_NODE_NATIVE_COMMAND_SHA256"
verify "$ARDENTS_SOURCE_NATIVE_TEST" "$ARDENTS_SOURCE_NATIVE_TEST_SHA256"

# The root driver and its immutable artifacts stay outside every measured leaf.
# Exact discovery rejects zero, missing, extra or duplicate undispatched tests.
expected='TestNativeSourceAuthenticatedDistributionAndJoinedRetirement
TestNativeSourceKeepsStartupInputs
TestNativeSourcePreparedCohort
TestNativeSourceRetainedLifecycle'
discovered=$("$ARDENTS_SOURCE_NATIVE_TEST" -test.list='^TestNativeSource' | grep '^TestNativeSource' | sort)
test "$discovered" = "$expected" || { echo 'Source workload discovery differs' >&2; exit 2; }

sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_SOURCE_NATIVE_TEST" "$1" \
    TestNativeSourceAuthenticatedDistributionAndJoinedRetirement \
    TestNativeSourceKeepsStartupInputs \
    TestNativeSourcePreparedCohort
# The retained lifecycle is one sequential multi-invocation scenario; it keeps
# its own bounded process so the original workload batch deadline is unchanged.
sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_SOURCE_NATIVE_TEST" "$1" TestNativeSourceRetainedLifecycle
