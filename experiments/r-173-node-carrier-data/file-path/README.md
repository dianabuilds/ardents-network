# Installed file and paid JOIN comparison

R-173 asks whether repeated hop-local flow control limits file delivery. This experiment changes the frequency of one synchronous CREDIT return. On a lane with at least 128 KiB of reserved receive capacity, the candidate accumulates 64 KiB of actual consumption before issuing CREDIT. The reference threshold is 32 KiB. Both variants retain the existing maximum grant, original memory reservation, physical write, authority checks, failure order and shared writer. The protected control carries the same deterministic payload through mutual TLS over a genuinely paid JOIN.

The criterion set before the comparison was at least 15% higher installed body goodput relative to the mean of paired direct controls. Record every direct bracket with `max/min > 1.10` as unstable. Check direct means between variants as well. Measure time to first byte and from the last byte to CLI exit separately. A reduction in control frames alone cannot satisfy the criterion. See the [measurements and disposition](../../../docs/research/records/r-173-node-carrier-data.md#funded-credit-returns-on-the-installed-file-path).

## Reproduction

Use two disposable, isolated Ubuntu amd64 systems with separate systemd managers. The [installed profile](../../../docs/development/testing.md#installed-stream-throughput) owns root access, host preflight, SSH configuration and the canonical test. Use the Reader as controller. Supply its reachable address in `ARDENTS_XH_BIND_HOST`, the Publisher in `ARDENTS_XH_PUBLISHER_SSH`, and the test identity in `ARDENTS_XH_SSH_KEY`. The fixture control socket exchanges independent holders' signed public inputs and TLS pins on the private test network. The paid data path and the direct controls use separate connections. Keep working keys outside the source and evidence directories.

Prepare a fresh copy of revision `0b2eeac6f221346fc03a2d0dcfd0214c920f67ec` for each arm. Set `patches` to the absolute path of this directory in the research checkout. Apply the indicated patches **only to disposable source copies**. Apply each patch with `git apply --unidiff-zero`. Run one workload at a time. Use the registered Go toolchain and module cache.

| Arm | Patches applied in order | Go test |
| --- | --- | --- |
| Installed reference | none | `TestNativeInstalledEndpointBinaryFileContinuation` |
| Installed candidate | `funded-credit.patch` | same |
| Counted installed reference | `observe-credit.patch` | same |
| Counted installed candidate | `observe-credit.patch`, then `funded-credit.patch` | same |
| Interrupted installed reference | `rendezvous-loss.patch` | same |
| Interrupted reference with replay observation | `observe-replay.patch`, `rendezvous-loss.patch` | same |
| Interrupted candidate with replay observation | `funded-credit.patch`, `observe-replay.patch`, `rendezvous-loss.patch` | same |
| Protected reference | `paid-join.patch` | `TestMeasuredPaidJoin` |

For example, in a disposable copy on the Reader, run the counted candidate with the following command.

```sh
git apply --unidiff-zero "$patches/observe-credit.patch"
git apply --unidiff-zero "$patches/funded-credit.patch"
go test -v -count=1 -tags=endpoint_pair_native,document_worker_installed \
  -run '^TestNativeInstalledEndpointBinaryFileContinuation$' -timeout=25m ./internal/domain/endpoint
```

The measured pair used x86-64 QEMU TCG on one arm64 host, three virtual CPUs and 2,304 MiB per guest. Both guests applied `tc qdisc replace dev pair0 root netem delay 12ms rate 500mbit` on the isolated inter-guest interface. The repeat used `96mbit` on both guests. All receiving Nodes shared the Reader guest. For this run only, the controller's build helper returned prebuilt paths. The native command builds the corresponding executables on the Reader. Both routes build the same participant, Endpoint and worker packages with CGO disabled. For the counted profiles and loss case, both systemd managers received `systemctl set-environment ARDENTS_LOCAL_METRICS=1` before startup. Read the numeric snapshots from the original service invocation after it stops. The send-ledger gauge includes both unsent and unacknowledged payload. Its peak and the separate unsent peak need not coincide.

The counted fixture records the number, returned credit and aggregate elapsed time of synchronous funded CREDIT calls in the controller process during `stream-connect`. It excludes the installed Endpoint processes and the sender's waits for fresh credit. Concurrent calls can overlap. The protected fixture checks the generated body against SHA-256, authenticates both TLS peers, reads their directional EOF, joins the original paths and checks admissions, same-channel refills and returned Hosting reserve. The interrupted fixture joins the actual Rendezvous after two accepted refills, checks its released reserve and starts the same duty. It requires four fresh JOIN admissions, preserves the file digest/CLI/withdrawal checks and verifies final resource return.

To reproduce the cross-build placement exactly, build the participant, Endpoint and worker first from the chosen reference or candidate. Use `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` and the original `-trimpath -buildvcs=false -ldflags=-w` flags from `journeyCrossHostBinaries`. Produce `journey.test` with `go test -c -o journey.test -tags=endpoint_pair_native,document_worker_installed -trimpath -buildvcs=false -ldflags=-w ./tests/e2e/endpointinstalled`, `ardents-next` from `./cmd/ardents-next`, and `ardents-document-worker` from `./internal/application/document/worker`. Place them in `/root/diag` on the disposable Reader. Apply any observation or loss patch and then `prebuilt-controller.patch` to the controller source. Build its test binary using the same flags and tags from `./internal/domain/endpoint`, and run it from a directory containing the original `go.mod`. This placement confines CREDIT timing instrumentation to the receiving Nodes and controller. The protected probe builds directly from its own arm and copies its peer executable over SSH.

For the recovery repeats, include `observe-replay.patch` when building the Endpoint. It reports three lengths on the committed replacement. Pending bytes include the Application suffix still waiting for its first send. Previously completed bytes had passed the old writer successfully beyond the peer’s authenticated receive position. Previously exposed bytes also include the old in-flight ticket. The latter bounds repeated logical payload offered to the writer. Counting transport retransmissions requires separate Carrier observations. Read the `file-recovery` line from each original service journal.

The [timed Connection body and full-file controls](connection-body/README.md) extend this comparison on a later single revision with both original workers and installed managers.
