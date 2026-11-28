#!/bin/sh
set -eu
test "$#" = 1 && test "$1" = '-timeout=3m' || { echo 'Join native profile requires its registered timeout' >&2; exit 2; }
test "$(uname -s)" = Linux || { echo 'Join native profile requires Linux' >&2; exit 2; }
test "$(id -u)" = 0 || { echo 'Join native profile requires a root driver' >&2; exit 2; }
command -v systemd-run >/dev/null
command -v systemctl >/dev/null
test -r /sys/fs/cgroup/cgroup.controllers

: "${ARDENTS_NODE_NATIVE_COMMAND:?canonical Node command is required}"
: "${ARDENTS_NODE_NATIVE_COMMAND_SHA256:?independent command digest is required}"
: "${ARDENTS_NODE_OWNER_TEST:?native Node owner test binary is required}"
: "${ARDENTS_NODE_OWNER_TEST_SHA256:?independent Node owner test digest is required}"
: "${ARDENTS_NODE_E2E_TEST:?Node e2e test binary is required}"
: "${ARDENTS_NODE_E2E_TEST_SHA256:?independent Node e2e digest is required}"
: "${ARDENTS_NODE_RESOURCE_TEST:?native resource test binary is required}"
: "${ARDENTS_NODE_RESOURCE_TEST_SHA256:?independent resource digest is required}"
verify() {
    case "$1" in /*) ;; *) echo 'native artifact path must be absolute' >&2; exit 2;; esac
    test -f "$1" && test -x "$1"
    test "${#2}" = 64
    actual=$(sha256sum "$1")
    test "${actual%% *}" = "$2" || { echo 'native artifact digest differs' >&2; exit 2; }
}
verify "$ARDENTS_NODE_NATIVE_COMMAND" "$ARDENTS_NODE_NATIVE_COMMAND_SHA256"
verify "$ARDENTS_NODE_OWNER_TEST" "$ARDENTS_NODE_OWNER_TEST_SHA256"
"$ARDENTS_NODE_OWNER_TEST" -test.list='^TestNativeNodeJoinOperationProcess$' | grep -Fx TestNativeNodeJoinOperationProcess >/dev/null
verify "$ARDENTS_NODE_E2E_TEST" "$ARDENTS_NODE_E2E_TEST_SHA256"
verify "$ARDENTS_NODE_RESOURCE_TEST" "$ARDENTS_NODE_RESOURCE_TEST_SHA256"

# The root driver and its immutable artifacts stay outside every measured leaf.
# Exact discovery rejects zero, missing, extra or duplicate undispatched tests.
expected_resources='TestOriginalNativeJoinEvidenceLossRetainsActualCloseFailure
TestOriginalNativeJoinManagedMemoryPressureRetires
TestOriginalNativeJoinProcessProfile'
discovered_resources=$("$ARDENTS_NODE_RESOURCE_TEST" -test.list='^TestOriginalNativeJoin' | grep '^TestOriginalNativeJoin' | sort)
test "$discovered_resources" = "$expected_resources" || { echo 'Join resource discovery differs' >&2; exit 2; }
expected='TestNativeJoinOperationBoundariesBothCarriers
TestNativeJoinOriginalAuthorityAndJoinBothCarriers'
discovered=$("$ARDENTS_NODE_OWNER_TEST" -test.list='^TestNativeJoin' | grep '^TestNativeJoin' | sort)
test "$discovered" = "$expected" || { echo 'Join operation discovery differs' >&2; exit 2; }
expected_e2e='TestNativeJoinDuplexAndReopenBothCarriers
TestNativeJoinMismatchedPairRefusesBothCarriers
TestNativeJoinOriginalCommandLossAfterIOBothCarriers
TestNativeJoinPartialStartupRefusalsBothCarriers
TestNativeJoinProvisionedCertificateBothCarriers
TestNativeJoinRetainedLifecycle
TestNativeJoinUnavailableCompletionRetainsOriginalProducerBothCarriers
TestNativeJoinUndercoverageBeforeSpendBothCarriers'
discovered_e2e=$("$ARDENTS_NODE_E2E_TEST" -test.list='^TestNativeJoin' | grep '^TestNativeJoin' | sort)
test "$discovered_e2e" = "$expected_e2e" || { echo 'Join e2e discovery differs' >&2; exit 2; }

unit=ardents-join-resource-native-$$.service
systemd-run --quiet --wait --pipe --collect --unit="$unit" \
    --property=CPUQuota=100% --property=CPUQuotaPeriodSec=100ms \
    --property=MemoryMax=1G --property=MemoryHigh=768M --property=TasksMax=256 \
    --property=LimitNOFILE=1024 --property=RuntimeMaxSec=120s \
    --setenv=GOMAXPROCS=1 --setenv=GOMEMLIMIT=512MiB \
    -- "$ARDENTS_NODE_RESOURCE_TEST" -test.v=true -test.run='^TestOriginalNativeJoin' -test.timeout=90s
"$ARDENTS_NODE_E2E_TEST" -test.v=true -test.run='^TestNativeJoin(DuplexAndReopenTCP|UndercoverageBeforeSpendTCP|ProvisionedCertificateTCP)$' -test.timeout=3m
"$ARDENTS_NODE_OWNER_TEST" -test.list='^TestNativeJoinOriginalAuthorityAndJoinBothCarriers$' | grep -Fx TestNativeJoinOriginalAuthorityAndJoinBothCarriers >/dev/null
"$ARDENTS_NODE_OWNER_TEST" -test.v=true -test.run='^TestNativeJoinOriginalAuthorityAndJoinBothCarriers$' -test.timeout=3m
"$ARDENTS_NODE_E2E_TEST" -test.list='^TestNativeJoinUnavailableCompletionRetainsOriginalProducerBothCarriers$' | grep -Fx TestNativeJoinUnavailableCompletionRetainsOriginalProducerBothCarriers >/dev/null
"$ARDENTS_NODE_E2E_TEST" -test.v=true -test.run='^TestNativeJoinUnavailableCompletionRetainsOriginalProducerBothCarriers$' -test.timeout=3m
"$ARDENTS_NODE_E2E_TEST" -test.v=true -test.run='^TestNativeJoinMismatchedPairRefusesBothCarriers$' -test.timeout=3m
"$ARDENTS_NODE_E2E_TEST" -test.v=true -test.run='^TestNativeJoinOriginalCommandLossAfterIOBothCarriers$' -test.timeout=3m
"$ARDENTS_NODE_E2E_TEST" -test.list='^TestNativeJoinPartialStartupRefusalsBothCarriers$' | grep -Fx TestNativeJoinPartialStartupRefusalsBothCarriers >/dev/null
"$ARDENTS_NODE_E2E_TEST" -test.v=true -test.run='^TestNativeJoinPartialStartupRefusalsBothCarriers$' -test.timeout=3m
"$ARDENTS_NODE_OWNER_TEST" -test.v=true -test.run='^TestNativeJoinOperationBoundariesBothCarriers$' -test.timeout=3m
"$ARDENTS_NODE_E2E_TEST" -test.list='^TestNativeJoinRetainedLifecycle$' | grep -Fx 'TestNativeJoinRetainedLifecycle' >/dev/null
"$ARDENTS_NODE_E2E_TEST" -test.v=true -test.run='^TestNativeJoinRetainedLifecycle$' -test.timeout=3m
