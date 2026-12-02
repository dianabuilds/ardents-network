#!/bin/sh
set -eu
test "$#" = 1 && test "$1" = '-timeout=3m' || { echo 'Node native profile requires its registered timeout' >&2; exit 2; }

# The actual canonical binaries are built from the checked source separately.
# This root driver owns only transient services; it is outside Node cgroups.
test "$(uname -s)" = Linux || { echo 'Node native profile requires Linux' >&2; exit 2; }
test "$(id -u)" = 0 || { echo 'Node native profile requires a root driver' >&2; exit 2; }
command -v systemd-run >/dev/null
command -v systemctl >/dev/null
test -r /sys/fs/cgroup/cgroup.controllers

: "${ARDENTS_NODE_NATIVE_COMMAND:?canonical Node command is required}"
: "${ARDENTS_NODE_NATIVE_COMMAND_SHA256:?independent command digest is required}"
: "${ARDENTS_NODE_OWNER_TEST:?native Node owner test binary is required}"
: "${ARDENTS_NODE_OWNER_TEST_SHA256:?independent Node owner test digest is required}"
: "${ARDENTS_NODE_E2E_TEST:?Node e2e test binary is required}"
: "${ARDENTS_NODE_E2E_TEST_SHA256:?independent Node e2e digest is required}"

verify() {
    case "$1" in /*) ;; *) echo 'native artifact path must be absolute' >&2; exit 2;; esac
    test -f "$1" && test -x "$1"
    test "${#2}" = 64
    actual=$(sha256sum "$1")
    test "${actual%% *}" = "$2" || { echo 'native artifact digest differs' >&2; exit 2; }
}
verify "$ARDENTS_NODE_NATIVE_COMMAND" "$ARDENTS_NODE_NATIVE_COMMAND_SHA256"
verify "$ARDENTS_NODE_OWNER_TEST" "$ARDENTS_NODE_OWNER_TEST_SHA256"
"$ARDENTS_NODE_OWNER_TEST" -test.list='^TestNativeNodeIssuerOperationProcess$' | grep -Fx TestNativeNodeIssuerOperationProcess >/dev/null
verify "$ARDENTS_NODE_E2E_TEST" "$ARDENTS_NODE_E2E_TEST_SHA256"

# Discovery is part of the selected Issuer profile; zero-test runs fail.

# Independent lifecycle and issuing-operation workloads each retain the same
# registered process timeout. Both are mandatory and execute sequentially under
# the identical native envelope; no failed case is omitted or given more time.
# Exact discovery rejects any added, missing or duplicate undispatched test.
expected='TestNativeIssuerOperationJoinAndExactRetryBothCarriers
TestNativeIssuerOriginalAuthorityAndJoinBothCarriers
TestNativeIssuerStorageUncertaintyBothCarriers'
discovered=$("$ARDENTS_NODE_OWNER_TEST" -test.list='^TestNativeIssuer' | grep '^TestNativeIssuer' | sort)
test "$discovered" = "$expected" || { echo 'Issuer workload discovery differs' >&2; exit 2; }
sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_NODE_OWNER_TEST" "$1" TestNativeIssuerOriginalAuthorityAndJoinBothCarriers
sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_NODE_OWNER_TEST" "$1" \
    TestNativeIssuerOperationJoinAndExactRetryBothCarriers \
    TestNativeIssuerStorageUncertaintyBothCarriers
sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_NODE_E2E_TEST" "$1" TestNativeIssuerPartialStartupRefusalsBothCarriers
sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_NODE_E2E_TEST" "$1" TestNativeIssuerUnavailableCompletionRetainsOriginalProducerBothCarriers
sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_NODE_E2E_TEST" "$1" \
    TestNativeIssuerBootstrapOrdinaryAndFreshSpendBothCarriers \
    TestNativeIssuerOriginalFailureBothCarriers
