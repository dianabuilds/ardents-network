#!/bin/sh
set -eu
test "$#" = 1 && test "$1" = '-timeout=3m' || { echo 'Descriptor native profile requires its registered timeout' >&2; exit 2; }
test "$(uname -s)" = Linux || { echo 'Descriptor native profile requires Linux' >&2; exit 2; }
test "$(id -u)" = 0 || { echo 'Descriptor native profile requires a root driver' >&2; exit 2; }
command -v systemd-run >/dev/null
command -v systemctl >/dev/null
command -v taskset >/dev/null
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
"$ARDENTS_NODE_OWNER_TEST" -test.list='^TestNativeNodeDescriptorOperationProcess$' | grep -Fx TestNativeNodeDescriptorOperationProcess >/dev/null
verify "$ARDENTS_NODE_E2E_TEST" "$ARDENTS_NODE_E2E_TEST_SHA256"

# The root driver and its immutable artifacts stay outside every measured leaf.
# Exact discovery rejects zero, missing, extra or duplicate undispatched tests.
expected='TestNativeDescriptorOperationBoundariesBothCarriers
TestNativeDescriptorOriginalAuthorityAndJoinBothCarriers'
discovered=$("$ARDENTS_NODE_OWNER_TEST" -test.list='^TestNativeDescriptor' | grep '^TestNativeDescriptor' | sort)
test "$discovered" = "$expected" || { echo 'Descriptor workload discovery differs' >&2; exit 2; }


sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_NODE_E2E_TEST" "$1" \
    TestNativeDescriptorPublishLookupAndReopenBothCarriers \
    TestNativeDescriptorOriginalCommandFailureBothCarriers
sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_NODE_OWNER_TEST" "$1" TestNativeDescriptorOriginalAuthorityAndJoinBothCarriers
sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_NODE_OWNER_TEST" "$1" TestNativeDescriptorOperationBoundariesBothCarriers
sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_NODE_E2E_TEST" "$1" TestNativeDescriptorUnavailableCompletionRetainsOriginalProducerBothCarriers
sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_NODE_E2E_TEST" "$1" TestNativeDescriptorPartialStartupRefusalsBothCarriers
sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_NODE_E2E_TEST" "$1" TestNativeDescriptorUndercoverageBeforeSpendBothCarriers
sh "$(dirname "$0")/run-test-group.sh" "$ARDENTS_NODE_E2E_TEST" "$1" TestNativeDescriptorRetainedLifecycle
