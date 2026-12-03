# Where a negotiated JOIN waits for receive credit

The installed file compared in [R-173](../../../../docs/research/records/r-173-node-carrier-data.md#returning-credit-on-the-negotiated-join) uses an authenticated Service Connection on top of a paid JOIN. Three controls test whether several ways of scheduling CREDIT remove an avoidable wait on the full file. The predeclared performance criterion is a repeated increase of at least 15% in body rate normalized to paired direct TCP.

Use fresh disposable exports of `805b555fc5b07b85b0c3919ced5a294a146f6d94`. Build with Go 1.27.4 and follow the [installed cross-build instructions](../README.md#reproduction) on the same two isolated Ubuntu amd64 systemd guests. Use `prebuilt-controller.patch` for the controller, the original participant and worker, and one Endpoint build per arm. Use `git apply --unidiff-zero` for these patches.

| Arm | Patch placement |
| --- | --- |
| Original Endpoint | Baseline source |
| Separate credit writer | `reader-credit-writer.patch` on the Endpoint source |
| Inherited control priority | `inherited-credit-priority.patch` on the Endpoint source |
| Drain already buffered data | `drain-with-credit-headroom.patch` on the Endpoint source |
| Sampled stage timing | `credit-stage-timeline.patch` on the Endpoint and controller source |

Run `TestNativeInstalledEndpointBinaryFileContinuation` with the original 33 MiB input, 96 Mbit/s and 12 ms egress delay on each guest. Run one arm at a time, with direct TCP before and after. The oracle checks exact length and SHA-256 at the local CLI, the original joined outcome and withdrawal, the two accepted JOINs, the four refills and zero retained Hosting reserve. Record the first byte, elapsed body and exit delay separately.

For the scheduling regression, apply only the test file from `reader-credit-writer.patch` to the baseline and run `go test ./internal/domain/route/channel -run '^TestNegotiatedJoinConsumesWhileOriginalCreditWrites$'`. The controlled blocked outcome should fail this test. Apply the whole patch to a fresh baseline and run `go test -race ./internal/domain/route/channel -run '^TestNegotiatedJoin' -count=10` to check the changed behavior, selected and waiting output, joined cleanup and the original bound.

For the bounded-drain regression, apply only `credit_batch_test.go` from `drain-with-credit-headroom.patch` to the baseline. Run `go test ./internal/domain/route/channel -run '^TestNegotiatedJoinCreditUsesRemainingPeerWindow$'` to reproduce the one-frame stall. Apply the whole patch to a fresh baseline and repeat with `-race -count=10`. Run the full-file recovery control by adding `rendezvous-loss.patch` from the parent directory to the disposable controller.

Stage timing samples cumulative byte positions at 256 KiB crossings and timer totals for specific calls. Compare clocks only within the same process. Match Reader receive and consumption by crossed byte boundary, and match CREDIT stages by exactly the same cumulative granted bytes. The stages can overlap and sampling leaves an unobserved suffix in some timers. Like the earlier overlay, the trace belongs to an isolated, single-transfer source copy. Record its body time apart from the uninstrumented comparisons. The [research table and disposition](../../../../docs/research/records/r-173-node-carrier-data.md#returning-credit-on-the-negotiated-join) record the observed differences.
