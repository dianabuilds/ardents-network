# Installed Execution escape matrix

This component profile runs genuine new Execution authority, Job, operation,
qualified launch and original cleanup under the actual non-root Endpoint
MainPID. Local owner authorization is a fixture. It qualifies neither product
startup, private Service readiness nor a complete host protection claim.

Build both binaries outside the repository with the selected Linux toolchain:

    go test -c -tags document_worker_escape -trimpath -buildvcs=false -o ESCAPE ./internal/application/filetransfer/worker
    go test -c -tags document_worker_installed -trimpath -buildvcs=false -o RUNTIME ./internal/domain/execution/runtime

Use the admitted Ubuntu24.04/systemd255/cgroup-v2 environment and root-owned
fixed resources from the sibling lifecycle profile. Root separately installs
ESCAPE at the canonical Text path, updates its digest in the artifact manifest
and supplies ARDENTS_TEXT_ESCAPE_WORKER_SHA256. No Application argument selects
this artifact. Preserve and restore the ordinary artifact on a dedicated host.

Install RUNTIME root:root mode0555 at
/usr/lib/ardents/qualification/execution-runtime.test. Independently pin the
temporary Endpoint unit selecting exactly TestInstalledExecutionEscapeMatrix,
with -test.v and -test.timeout=2m. Supply ARDENTS_TEXT_LIFECYCLE_SHA256 and
ARDENTS_TEXT_LIFECYCLE_UNIT_SHA256, then run make execution-escape-check as root.
The driver refuses substituted artifacts, missing tests and missing prerequisites.

The separately pinned artifact attempts IPv4/IPv6 TCP, UDP, DNS, host file and
Unix IPC, network namespace creation and root UID acquisition before HELLO.
Independent listeners require observed positive controls before activation and
after original physical join. Any other connection or datagram fails, and all
listener goroutines join before the final no-contact assertion. The host file
is world-readable so ordinary UID permissions cannot supply its denial oracle.
Original kernel cgroup event and proc-directory descriptors separately observe
actual cleanup. The manager must then collect the original worker unit.
Both local surfaces must retire their exact operation and
retain completed-current provenance without retaining byte effects.

An ordinary worker can pass readiness without performing these probes; it is
therefore not a valid escape artifact. A wrong independent artifact digest must
fail the root driver before Endpoint activation. Retain exact source/artifact/
unit pins, controls, failures and journals outside Git. WSL/container evidence
is explicitly a component result, not independent security validation,
authenticated Service progress, logical recovery or whole-host qualification.
