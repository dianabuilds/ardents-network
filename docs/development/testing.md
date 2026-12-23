# Testing

## Local change selection

Choose local checks by the effect of the change. Keep the selected
[integration gates](#integration-profiles) and any stricter domain requirements.

- **Documentation and issue templates only.** Check the diff, links, examples
  and consistency with the owning contract. Run any applicable document
  validators. No application build or transport suite is needed for prose.
- **Developer helpers and their tests.** For changes confined to local
  developer interaction and accompanying docs, exercise the changed command
  and run its focused tests. Use `make affected` and `make affected-test`
  for mapped checks. Stop once the changed behavior is covered.
- **Product, build, dependency, CI or test infrastructure changes.** Run
  focused tests, affected checks and `make quick-check`. Use this path for
  changes to check selection or enforcement and for uncertain impact.

For mixed changes use the broadest applicable checks. Record unrelated
failures separately. Investigate further when the failure may be caused by
the change or blocks a required gate.

For build and test commands follow [local setup](../../CONTRIBUTING.md#local-setup)
and the [host prerequisites](#host-quick-check-prerequisites). Run from the
checkout root with the target branch available locally.

Git, `scripts/dev.py doctor` and the file ownership check ignore Finder's
`.DS_Store` files at any depth.

| Goal | Command |
|---|---|
| Explain affected packages, tests and race flags | `make affected` |
| Execute a selection entirely within the local unit inventory | `make affected-test` |
| Compare a stacked change against its parent | `make affected BASE=parent-ref` |
| Check the whole local inventory and builds | `make quick-check` |
| Verify an integration candidate | [Ordinary checks](#ordinary-checks) and [environment rules](#validity-and-reruns) |

The local selector uses the merge base of `origin/dev` (or `BASE`) and HEAD.
It compares the current files, including staged and unstaged changes and
non-ignored untracked paths. A staged change undone in the working copy is
absent from the tested content. Review `git diff --cached` separately.
Selection uses the host build graph and PR ownership mappings. Local tests
run with the unit profile’s `-short` flag and any selected race flag. A narrow
selection or an empty result leaves all required gates in force.

A guest-clock package, a Linux-only group on another host or a package outside
the local unit inventory blocks `affected-test` before execution. Use the
[current profiles](#current-profiles) and [guest setup](#validity-and-reruns)
for those checks. CI uses the [integration profiles](#integration-profiles).

The development candidate builds Connection v4 and JOIN 3 together without
edition tags. The installed test tag selects the harness only. Keep the
serving predecessor on its pinned revision. ADR-0143 still governs adoption.

`make connection-limits-check` vets and tests `connection`,
`connection/transfer`, `connection/wire` and `connection/recordio` in the
default build. Both `quick-check` and the full gate cover the v4 edition
and its independent canonical-byte oracle. For
concurrent handoff and replacement use
`go test -race -run '^TestLimited' -count=10 ./internal/domain/connection`.
The profile includes the isolated Service Connection v4 wire edition and its
bounded record actors: `TestLimitedEditionV4CanonicalOracle` in `connection/wire`
checks every ADR-0143 D7 v4 literal, NUL placement, record version 4 and the
canonical bytes of all record kinds, including the exact 24-byte ordinary ACK
and 17-byte Terminal receipt and confirmation; the edition-specific
`connection/wire` and `connection/recordio` tests run alongside it. The
`TestLimitedV4*` component tests in `connection` exercise both roles and
directions on pipes, TLS and nested TLS with ordinary stream and fixed-record
framing, the initial and replacement installation ACKs, replacement after an
incoming Terminal, current TLS/exporter Continuity, growth to 4 MiB,
dominated/crossed/foreign reports, final-end Terminal settlement and an
ambiguous physical write through the real codec and actors. The independent
`TestLimitedV4InitiatorBindingOracle` checks the v4 initiator binding.
The `TestLimited*` cases exercise the ledger, memory and recovery. `stream_limits.go` and `limited_steps.go` connect
the per-Reader/per-Publication memory claim to the original Stream and its
serialized read/write actors; `limited_recovery.go` and
`reader_setup_limits.go` cover detach, replacement, recovery expiry and the
ordered Submission-before-JOIN Reader setup (`TestLimitedRecovery*`,
`TestLimitedRetirement*`, `TestLimited` cases). These component checks establish no
installed or T5 qualification.

`make join-limits-check` runs vet and short tests in the default build
for Route ARDP, channel, transport, transport/tls, role, Prefix, holder JOIN,
receiving pairing, Receiver and the `internal/domain/node/admission` genuine
owner composition in quick-check and check-core.
The full check-core also runs those packages with the race detector.
The genuine composition tests run on Linux and macOS and are excluded by their
file build tag on Windows.
Run `go test -race -count=10 -run '^TestJoinLimit' ./internal/domain/route/channel ./internal/domain/route/prefix ./internal/domain/route/receiver ./internal/domain/route/join/pairing`
for the isolated cases. The multiplexed Receiver relay tests run on Linux and
macOS. Channel tests also cover the portable boundary index and queue holds.

T4.9 covers the isolated Route/Admission edition in the same build. ALPN
`ardents-route-v3-data-join-3` is required on both roles and both sides by
`TestJoinLimitDataJoinALPNPinsBothSides`,
`TestJoinLimitDataJoinClientOffersOnlyIsolatedALPN` and
`TestJoinLimitDataJoinALPNPrecedesAdmissionSpend`.
`TestJoinLimitParentWindowCanonicalBytes` pins kind 17 `00 18 00 00` and
checks rejection of malformed values and lane-zero kind 13.
`TestJoinLimitPresentForwarding*`, `TestJoinLimitForwardingWindow*` and
`TestJoinLimitDirectBootstrapKeepsBootstrapExchangeOnly` cover reservation
before offer/echo, echo before presentation, exchange before spend, bad order
or form refusals and direct restricted Bootstrap without a paid window.
`TestJoinLimitReceiverOuter*`, `TestJoinLimitNodeCarrierEditionExchangeHelper`,
`TestJoinLimitNodeCarrierSetupChargeAndOutgoingEnvelopes`,
`TestJoinLimitNodeCarrierIncomingOpenEnvelopes`,
`TestJoinLimitNodeCarrierPipelinedInitialFlight` and
`TestJoinLimitRestrictedNodeOpenBindsBeforeTLS` cover the mandatory Node
Carrier kind 17 exchange after ACCEPT and before any OPEN, its 40-byte setup
charge, preserved deadlines, early OPEN refusal, pipelining only after echo and
the 49/50-byte OPEN envelopes. `TestJoinLimitCarrierPool*` and
`TestJoinLimitForward*` cover exact-fact pool reuse, shared ordinary and
restricted pools without shared authority, restriction-byte derivation and
refusals before dial, reuse or relay. The old data JOIN ALPN and
early OPEN must still fail before admission.
`TestJoinLimitPaidOperationPurposes`,
`TestJoinLimitPaidOperationWriterBoundaries`,
`TestJoinLimitPaidOperationFragmentBoundaries` and
`TestJoinLimitPaidOperationInputBoundaries` in
`channel/paid_operation_limits_test.go` cover the paid one-operation limit:
each direction of a paid Control child allows at most 32,768 ciphertext bytes
in at most 64 Interior BYTES of at most 16,278 B, never resets on CREDIT,
refuses before physical output and retires the receiving session on excess;
registration, JOIN, Forwarding and restricted Bootstrap keep their own bounds,
including restricted Node Carrier children and `RestrictBootstrap` role
sessions. `TestJoinLimitForwardingBoundaries` covers the framed relay body
bounds (16,278 B paid, 16,316 B ordinary Forwarding).
`TestJoinLimitNestedStockSibling` covers the issuing Source's protected Stock
sibling and single-side dispatch while the JOIN reservation is live, including
control terminal OPEN admission under Stock, ordinary EOF classification and
the enclosing Entry record bound `nestedEnclosingMaximum`.

The isolated installed S Endpoint tests in
`internal/domain/endpoint/s_endpoint_installed_linux_test.go` run the real
installed Reader and Publisher applications together in the Ubuntu VM under
`document_worker_installed`. Build the driver
with `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go test -c -trimpath -buildvcs=false -tags "document_worker_installed" ./internal/domain/endpoint` and run
`TestSInstalledEndpointByteStreamTCP`, `TestSInstalledEndpointSustainedTCP`
and `TestSInstalledEndpointRecoveryTCP` as the unprivileged main process of
`ardents-endpoint.service` in the disposable guest from `scripts/test-ubuntu-vm.py`.
Use the worker, manifest, socket setup and unit restrictions from
[`service-readers/run.sh`](../../tests/qualification/service-readers/run.sh).
In the guest driver verify that `lo` is up and has `127.0.0.1` before starting
the unit. The restricted service cannot enumerate interfaces over netlink.
Each receiver uses its own fresh loopback budget and retains the refill checks.
Running the test directly as the service user fails the worker's main PID check.

ByteStream carries 64 KiB each
way, Sustained crosses several 16 MiB watermarks with two original JOIN
admissions and multiple accepted JOIN refills on both sides, and Recovery
restarts the same-duty Rendezvous listener after the first bytes and continues
the same streams over at least four JOIN admissions on the replacement path.
These are isolated test-only compositions, not a serving S edition, T5/T6
qualification or Carrier qualification.
`TestJoinLimitNested` cases drive two real TLS layers over pipes and compare
the original parent balances with the dedicated data and CREDIT charges.
`TestJoinLimitNestedClassified` covers prepaid OPEN, parent debits and the
two-child queue peak with Stock. `TestJoinLimitNestedClassifiedFinishWithUnreadInput`
leaves bytes in both the parent window and the prepaid child buffer, then
checks the queue and slot returns with each order of caller Finish and
parent close. `TestJoinLimitNestedPair` opens both real
parent layers, then checks the delayed grant, both role orders, simultaneous
waiting and cancellation on the same ServeLimited pair.
`TestJoinLimitSustainedDuplex` exchanges more than 4 MiB per direction on
raw pipes in both starting orders. `TestJoinLimitNestedSustainedDuplex` does
so on both nested TLS levels with and without a sibling, again in both
starting orders. Both match their final accounts and return reservations,
queue capacity and shared slots; the nested transfer also matches every JOIN,
Interior and Entry debit to the actual frames and naturally carries more than
twelve holder offers and demands and relay grants.
During that nested transfer, holder and relay views are sampled live: an
observed simultaneous offer, grant and demand peak, exact busy coverage at
most 8 KiB and the protected 16 KiB floor. Each direction and class remains
within twelve active slots.
`TestJoinLimitNestedOutputCommit` holds a non-paid nested output before its
lower write for single and shared sibling bindings. Refusal, error, partial
output and cancellation publish no payload witness or returned-CREDIT
retirement; a successful write publishes both only after completion.
`TestJoinLimitCancelSealsSelectedControl` cancels while one counted offer is
selected and physical Close is held. The account seals under its lock, and an
unstarted, partial or successful late result leaves busy coverage and every
slot count unchanged.
`TestJoinLimitFeedbackSlotsAndSeal` fills twelve simultaneous obligations
for each of offers, grants and demands in each direction, rejects the
thirteenth, records exact busy coverage including all six classes at their
7200 B maximum, reuses a slot only after ordered causal release, rejects a
stale token generation and retains every slot and covered byte after seal.
`TestJoinLimitFeedbackFloorAndFreeRemainder` checks that JoinCover restoration
refuses below the 16 KiB floor or without remaining free gross over held
promises, keeping the active obligation and busy coverage in place.
`TestJoinLimitFeedbackReuse`, `TestJoinLimitFeedbackModelRequests` and
`TestJoinLimitFeedbackFreeRemainder` check the JoinReservation model's causal
offer, grant, demand and relay release while keeping cumulative spent bytes;
restoration refuses without free remainder or below the protected floor.
`TestJoinLimitNestedSiblings` cases exercise two simultaneous children
on the same parents, including queue limits, delayed attribution, cancellation
before and after physical admission and the last shared CREDIT.
`TestJoinLimitInitial` cases drive both initial RESULT writers over pipes,
including a one-byte shortfall on either account, partial success,
revocation, the two-write barrier and release after both closes.
`TestJoinLimitLate` cases use local ordered pipes and a virtual clock.
With both roles exchanged they delay a receive offer, then the grant,
and check the original 262,144 B flight, one demand per required leg,
the next 131,104 B without reverse data and both final accounts against
the actual frames. Repeat under race with
`go test -race -shuffle=on -count=30 -run '^TestJoinLimitLate' ./internal/domain/route/channel ./internal/domain/route/join/pairing`.
Check simultaneous waits, partial, crossed and dominated reports, residual
grants, late completion, interruption and joined release. In
`TestJoinLimitLateAdmission` hold the second observation and delay
dispatch of a pump refusal. Compare a seal, caller cancellation, an
observed refusal and a change visible only after writing.
`TestJoinLimitLateSelectedBytes` cancels after applying the grant with
zero, one or all 65,552 B emitted from the selected frame.
`TestJoinLimitLateUnstartedRelay` expires the lower Lane before BYTES
or CLOSE starts and holds physical Close through the accounting check.
Run `go test -race -shuffle=on -count=30 -run '^TestJoinLimitRefill' ./internal/domain/route/channel ./internal/domain/route/join/pairing`
for the [repeatable refill cycle](../technical/successor-route-join.md#repeatable-isolated-refill-on-the-original-side).
Delay the original ACCEPT and then the grant with each role and each low
side, on pipes and nested TLS. Include traffic in both directions during
preparation, demand crossing the reply, shortage, duplicate frames, wrong
balances, expiry, cancellation and held physical completion.
`TestJoinLimitRefillCycle` and `TestJoinLimitRefillCycleNested` drive at
least two sequential successful exchanges per side in both directions and
both starting orders, on pipes and both nested TLS levels, with fresh tokens
and exact per-frame debits, balances, `Wait` and returned reservations. The
cycle checks also live sample holder and relay views for more than twelve
offer/grant control cycles, reused slots bounded by twelve per class and
direction, busy coverage at most 8 KiB and the protected 16 KiB floor.
`TestJoinLimitRefillSimultaneous` and its nested variant keep both sides and
directions short at once while independently holding presentation, spend,
ACCEPT and grant, with intervening traffic and a delayed grant.
`TestJoinLimitRefillExhaustionAfterSuccess` proves a definitive shortage
after one successful refill is retained without retry, allows the smaller
reduced extension, retires with CLOSE(2) and its original cause and returns
every reservation for both low sides.
`TestJoinLimitRefillSecondExchangeFailures` covers owner refusal, wrong and
insufficient returned balances, replayed token after rearm, duplicate or
invalid replies, peer CLOSE while awaiting ACCEPT, cancellation, deadline,
Finish, crossing ACCEPT with late write failure and partial or held physical
writes; the first increment and already charged bytes stay intact, each side
keeps independent errors and all resources return.
`TestJoinLimitRefillRearm` checks the holder's rearm after a successful
exchange: a second exchange with a fresh token, crossing ACCEPT with late
write failure, partial and held second ADMIT writes, wrong ACCEPT status and
window, peer CLOSE(0/1/2) while awaiting ACCEPT and duplicate ACCEPT while
idle. Each case compares both views' exact charges and returns the queue.
`TestJoinLimitRefillPaidFinish` crosses both low sides with both Finish
initiators after one paid byte and both EOFs. Check clean completion for
shortage before, during and after Finish, retention of independent errors
and the queue reservation while the preparation owner is held.
`TestJoinLimitRefillFinish` checks that peer CLOSE cannot replace a selected
ADMIT's ACCEPT and that the original acknowledgement deadline still binds.
`TestJoinLimitRefillAcceptedAtFinish` compares both orders of peer Finish
and physical ADMIT return after ACCEPT on the original pair, with each low
side. `TestJoinLimitRefillCrossedClose` checks the holder's one increment,
late write failure, cancellation, refusal and both deadline bounds.
`TestJoinLimitRefillPeerExhaustion` checks both sending roles and preserves
the peer's CLOSE(2) outcome before ADMIT selection, including a delayed
local shortage or independent owner failure. After selection the missing
ACCEPT remains a failure even with CLOSE(2).
`TestJoinLimitRefillAcceptedAtExhaustion` exhausts the sender's final
partial grant after the receiver has processed ACCEPT. For both roles,
return the receiver's ADMIT write before and after CLOSE(2). Check for
the same exhaustion, charges of 304,524 and 304,875 B and joined release.
`TestJoinLimitRefillCrossedClose` also checks that cancellation, expiry
and write failure preserve exhaustion while preventing late credit.
The `internal/domain/node/admission` genuine composition runs the same Route
pair with the original durable Stock owner, receiving Admission and Hosting
budget. `TestJoinPaidRefillCycle` and `TestJoinPaidRefillNestedTLS` check two
sequential paid replenishments per side and direction on pipes and both nested
TLS levels, with exact tokens, ADMIT and ACCEPT frames, Hosting reservations,
debited bytes and returned queue capacity. The nested case also checks every
Interior and Entry debit, more than twelve holder control cycles, twelve-slot
peaks, 8 KiB busy coverage and the 16 KiB floor.
`TestJoinPaidPresentationControls` and `TestJoinPaidOwnerCustody` check the
bound presentation controls, durable Stock marking, rejection of a replay,
wrong token or invalid balance before reserve, exactly one spend, one grant
increment and one return. `TestJoinPaidReceiverBoundControls` rejects an
invalid recipient, binding, class, purpose or deadline before reserve or
spend and confirms Hosting received no reservation. `TestJoinPaidStockReopen`
and `TestJoinPaidDurableRootsReopen` verify that reopening durable roots
preserves spent tokens, Hosting reservations and their references.
`TestJoinPaidProviderRefusal`, `TestJoinPaidTokenAndBalanceRejections`,
`TestJoinPaidAuthorityChangeStopsExchange`, `TestJoinPaidHeldAndPartialAdmit`
and `TestJoinPaidHostingUncertainWrite` cover provider capacity refusal,
wrong, replayed and malformed refill replies, authority change while
`ReserveRefill` I/O is paused, held or partial physical ADMIT writes and an
uncertain `JoinRefill` provider write; each keeps already charged bytes, the
first increment and the independent error, spends each presentation at most
once and returns every reservation. Failure cases compare accounted bytes to
the actual holder and relay writes: a selected or started frame stays charged,
only Unstarted returns, and at most one complete maximum frame is unaccepted on
wire. Repeat the paid failure, authority and uncertain scenarios with
`-cpu=1` for the single-processor ordering.
`TestJoinPaidEarlyGrantAndCapacityRelease` holds Grant and capacity release
until join, and `TestJoinPaidExhaustionAfterSuccess` retains definitive
shortage without retry, CLOSE(2) and the reduced extension after successful
refills.
A separate Session exchange checks intervening debits, matching ACCEPT and unsolicited
responses without genuine token presentation. See the [isolated transfer
boundary](../technical/successor-route-join.md#isolated-transfer-after-pairing).
On Linux and macOS, Receiver also checks a proven unstarted RESULT
against an ambiguous zero-byte output error. The shared code for the
serving profile remains reachable from Linux. The Windows production
registry lists its exact helpers alongside the existing JOIN codecs and
receiving operations until Windows has a native receiving consumer.
`TestFundedDelayedHolderOffer` in
`internal/domain/route/join/pairing` is a separate model check.

## Direct network commands on Linux

`make direct-network-check` runs the pinned canonical CLI as direct Source and
Forwarding child processes in a Linux environment without either systemd socket.
Supply `ARDENTS_NODE_NATIVE_COMMAND` and its independently computed
`ARDENTS_NODE_NATIVE_COMMAND_SHA256`. The Source test verifies the actual signed
response and rejected peers. Forwarding opens and closes a funded prefix, then
uses an insufficient reservation and compares the spend file before and after.
The paid-refill scenario holds the provider journal lease across the first
return attempt, observes that attempt close its descriptor, then checks the
foreign reserve, retained Forwarding restart and both original spends.
On both Carriers a pending Hosting write at return or refill, or a failed open
for Spend at refill, must end the original process without an external Stop.
The driver checks the primary owner and the retained journal contents. With the
participation lease held across autonomous refusal, it observes the retirement
notice while State and the producer are still held, then releases the lease and
checks the joined failure, State reopen and return of channel capacity.
The installed Ubuntu tests separately exercise service configuration, worker
isolation, replacement and explicit repair.

### Installed stream throughput

The installed TCP/TLS and QUIC file scenarios use the same 33 MiB published file and verification. The installed TCP pair also checks a deliberately paced
reverse stream and a separate unpaced duplex case. In ordinary paired stream
publication, the participant polls Administration for readiness, then runs
`link` once with the same executable and socket as `stream publish` within the
original 55 seconds. It checks the command outcome, the one LF-terminated
line against the active publication, the original Endpoint invocation and
the publishing process. Both pair controllers reject a bare Administration
value without the LF. The Reader writes the CLI line to its private Link file.
Failure stops the handoff before `stream connect`. The permission
rollover probe retains its separate timing and Link handoff.

For each active direction the fixture compares the SHA-256 of the delivered
payload and reports its
first-byte delay, sustained MiB/s, slowest one-MiB window, longest gap and its
byte offset. The first-byte clock starts when each local receiver opens. Run
the direct reference before starting the Publisher listener, so its first-byte
clock excludes the reference transfer. Count exactly two initial JOIN
admissions and record paid replenishments on those same channels. Report
stalls during the transfer and confirm that all JOIN reservations return.
The controller on the Reader host exchanges the same generated bytes with the
Publisher over direct TCP before and after the protected transfer. The direct
body rate includes on-demand generation on the sender and SHA-256 updates on
the receiver. Keep the size, active directions, pacing and host load comparable.
Record concurrent guests or builds when using QEMU TCG. Report both reference
rates, their drift and the ratio to their mean separately for each direction.
A reference changing by more than 10% is unstable. A paced input compares
delivery against the offered rate only. Measure elapsed time from the final
received byte to actual CLI exit separately.

The Linux `admission_authorization_native` profile uses a private root-owned
`TMPDIR` under a trusted parent. The signer check exercises the retained meter
across 48 hours and reopen. The Endpoint check reopens a stale signed Epoch,
refreshes the missing history through two TLS Sources, activates a protected
input, and opens a paid Source over the selected Carrier. Each receiving role
runs in a separate compiled `ardents-next` process.

```sh
go test -tags admission_authorization_native ./internal/domain/admission/authorization ./internal/domain/endpoint -run '^(TestRetainedAuthorizationAfter48Hours|TestPermissionSignerThroughBootstrap)$' -count=1 -v
```

For the two-host workload, provision one disposable Ubuntu guest on each
dedicated physical host. Align their UTC positions before creating signed
inputs, with reachable TCP and UDP between the guests. Run the driver in the
Reader guest with `ARDENTS_XH_BIND_HOST` set to its reachable address and
`ARDENTS_XH_PUBLISHER_SSH` to the Publisher guest's SSH target. The installed
profile needs root in both guests. Run one workload at a time:

The qualification driver prepares each stopped Endpoint's genesis history at a
controlled observation 48 hours in the past under its installed account. Only
the two authenticated Sources have the signed successors. Installed service
startup and both file commands use the current guest clock. The healthy case
checks ordinary Forward issuance under a successor Permission while the two
original JOIN sides remain open. The loss case interrupts a live Attachment.
For online enrollment the controller also supplies the independently pinned
offline `/usr/lib/ardents/qualification/ardents-custody` and its
`ARDENTS_RECOVERY_CUSTODY_SHA256`. Set `ARDENTS_AUTHORIZATION_DISTRIBUTION` to the
installed, root-private eight-file Authorization distribution on the controller and
`ARDENTS_AUTHORIZATION_INVENTORY_SHA256` to the separately accepted
inventory pin. Its enrolled executable has mode 0700 and the other files
0600. The pinned journey program must match the signed executable. Use a
guest clock inside the release's validity and new-work window. The driver
provisions the dedicated Authorization account, initializes Release trust,
installs the rendered unit, and checks the post-issuance enrollment checkpoint
after a joined stop and retained restart. The signer host prepares its own key.
The controller approves the public request through the Custody terminal.
The installed Endpoint exports its public registration. The Reader restart
case reuses the same published Link after the first verified transfer and
reopens the original enrollment journal before the next read. It keeps the
Publisher invocation live throughout both transfers. The fixture sizes its
loopback Hosting allowance for both reads before opening any receiver.
Both reads share the original history. Each file beyond the initial JOIN
allowance must refill both sides, with four distinct admissions across the
two reads and zero outstanding reserve at completion. Replacing an Attachment
within a single read still counts the payload once. A separate restart
case first completes a file with both original installations. It stops and
starts each Endpoint, retains the approved inputs, verifies new service
invocation IDs and requests a second file under the new invocations.
That request needs a [successor Instance](../technical/endpoint-service-runtime.md#service-credential-and-publication-limit)
after withdrawal. A fresh process alone cannot reopen the consumed generation.
For this case the controller keeps one offline Service Authority in Custody
across both invocations. Before first issuance it checks that two consecutive
three-minute Credentials fit the signed State and leave at least one minute
for cleanup within the original participant timeout. After withdrawal and
restart, the Publisher waits for the first signed NotAfter on its own clock.
The second interval begins at that exact second. Other profiles keep their
original durations. Each public request needs its own terminal approval.
The controller compares the request received over the fixture channel with
the SHA-256 of the request reopened on the Publisher host and read separately
over SSH. Each issuance uses the latest Custody record. Check the accepted
Credential digest and generation, the unchanged Target and Network, and the
second file's length and SHA-256. A successor requires a new Instance key and
cannot start before the previous Credential's NotAfter.

The separate `TestNativeInstalledAutomaticAdmissionFileExpiry` case drains a
64 MiB file at 256 KiB/s. It requires the signer to issue another Permission
more than 120 seconds after the second original JOIN admission. Only the
unpaced file runs supply comparative throughput measurements.

```sh
go test -tags endpoint_pair_native,document_worker_installed ./internal/domain/endpoint -run '^TestNativeInstalledAutomaticAdmissionFile(Loss)?$' -v -count=1 -timeout=25m
go test -tags endpoint_pair_native,document_worker_installed ./internal/domain/endpoint -run '^TestNativeInstalledAutomaticAdmissionFileExpiry$' -v -count=1 -timeout=25m
go test -tags endpoint_pair_native,document_worker_installed ./internal/domain/endpoint -run '^TestNativeInstalledAutomaticAdmissionReaderRestart$' -v -count=1 -timeout=25m
go test -tags endpoint_pair_native,document_worker_installed ./internal/domain/endpoint -run '^TestNativeInstalledAutomaticAdmissionRestart$' -v -count=1 -timeout=25m
go test -tags endpoint_pair_native,document_worker_installed ./internal/domain/endpoint -run '^TestNativeInstalledEndpointBinaryFileContinuation$' -v -count=1 -timeout=25m
go test -tags endpoint_pair_native,document_worker_installed ./internal/domain/endpoint -run '^TestNativeInstalledEndpointBinaryFileContinuationQUIC$' -v -count=1 -timeout=25m
go test -tags endpoint_pair_native,document_worker_installed ./internal/domain/endpoint -run '^TestNativeInstalledEndpointUnidirectionalByteStream$' -v -count=1 -timeout=25m
go test -tags endpoint_pair_native,document_worker_installed ./internal/domain/endpoint -run '^TestNativeInstalledEndpointUnpacedDuplexContinuation$' -v -count=1 -timeout=25m
go test -tags endpoint_pair_native,document_worker_installed ./internal/domain/endpoint -run '^TestNativeInstalledEndpointByteStreamContinuation$' -v -count=1 -timeout=25m
```

Run `TestNativeInstalledEndpointFileAttachmentLoss` with the same command,
tags and guest pair. Each Carrier subtest interrupts the actual Rendezvous
after a paid refill during the installed file read and reopens the same duty
over its original spend and Hosting roots. The same CLI invocation must
return the complete digest and Terminal, with four distinct JOIN side
admissions across the original and replacement and zero retained reserve.

These size-matched measurements diagnose a particular pair. The 60-second
qualification workloads, paired baseline drift, per-direction p05 and network
conditions are defined in [NET-14D and NET-14AF](../product/functional-map.md).

Use the same byte sequence for the stream and file; the stream uses
the publishing CLI's standard input and the file uses a staged Snapshot.
For the Forwarding credit revision, check a mismatched ALPN and insufficient
receive memory before presentation or spend, then exercise two child lanes
under one funded parent. Check the received window against the real queue
bound and release it after the original parent joins. Separately interrupt an
original attachment while the stream is active. Check the new attachment's
binding, restored positions, exact bytes and joined terminal outcome.

## Host quick-check prerequisites

Select the registered Go toolchain and GNU Make on PATH before running
`make quick-check`; nested build proofs invoke `make` too. Staticcheck analyzes the supported Linux, macOS and Windows source sets together
so a native consumer on any supported target is visible. The commit hook
checks the staged diff and does not invoke the full build.
The architecture helper tests also require Python 3.11 or newer for
`ExceptionGroup`/`BaseExceptionGroup` and the registered PowerShell release.
The dependency source of ADR-0136, `third_party/quic-go`, is compared with the
published quic-go v0.66.0 archive; a cold module cache needs module proxy
access for that archive and for the modules of the copy's own tests.
On macOS, put the registered GNU Make on PATH ahead of the system `make`.
The system version cannot read the package inventories. Put the chosen Python
installation's `libexec/bin` and the explicitly installed
`ARDENTS_POWERSHELL_ROOT/bin` ahead of system tools on PATH. The
[dependency register](dependencies.md#development-tools) owns exact tool versions
and the explicit installation workflow. Normal checks never install tools or
skip missing prerequisites.

Interrupted State transactions are covered at both owners. Portable file-state
regressions plant every staging entry the durable transactions create and run
on every platform. `TestRetainedOpenRecoversAfterSIGKILLMidCommit`
(`network/state/durable`) and `TestRetainedStateRecoversAfterSIGKILLMidAcceptance`
(`network/state`) are Linux amd64 process-crash controls: they kill a real
committing or accepting child, half of them stopped the moment its staging
appears, and require the repair reader to read the committed history below the
crash-left staging without removing it, the retained opening to read, commit
and remove that staging, the next signed Epoch to be accepted, and the staging
of a live lease holder to survive. The read-only repair reader's admission of
that staging and its refusal of a staging name of another type are pinned in
`network/state/durable/retained_reader_test.go`; both repair test files pin
that Node and Source repair are admitted below it, and the native Source
inspection suite pins that the launch inspection admits it and removes
nothing. This establishes process-crash recovery, not power-loss durability.

Retained State opening has positive source-selection checks for Linux, Windows
and macOS, distinct from native Source deployment/inspection checks. Source
predecessor-retirement units exercise original handler joins and actual duty
history, including lost-history refusal; the real TLS regression retains
predecessors until its accepted handler joins. Neither supplies installed
Source or platform qualification.

The explicit ADR-0120 Endpoint Release producer is covered by the exact
new-owner import guard and `release-operation-compile-check`. The separate
`endpoint-release-signing-linux` profile runs the actual key and signing
producers with ephemeral fixture authority and the built Endpoint and worker.
An independently opened Release history verifies the emitted program and
protected-generation targets; substituted bytes, foreign identity, unknown
fields and partial or changed resources refuse. The profile requires a Linux
amd64 root driver and `ARDENTS_RELEASE_NATIVE_ROOT` naming an existing direct,
executable root-owned temporary parent with trusted non-writable ancestors.
The fixture keys do not supply operational authority or bootstrap trust. This
component profile does not qualify artifact delivery or an installed participant.

Public issuer inspection units independently encode Node-signed inventories
with synthetic RSA public moduli, without private RSA material or issuer roots.
The compiled Control consumer accepts both raw new-format profiles and public
JSON exports, preserves every class/window/SPKI and input byte, and permits
future offline preparation without clock acceptance. Signature, independent
identity-pin, truncation, trailing-byte and signed-invalid-cohort refusals emit
no report. Codec units retain exact-interval `Verify` refusal beside public
inspection; a conversion guard prevents promoting public inspection into the
stronger verified fact. The existing fuzz target checks both projections. These are public
grammar/command checks, not token issuance or live State qualification.

## Platform launch unit boundary

The portable deterministic Node CLI test runs the compiled `ardents-next` on
macOS and Windows. It checks exact refusal stdout, empty stderr and exit code
1 for all five native startups and four retained repairs with absent plan files.
The same dispatch returns exit code 2 if the refusal writer fails. The test
checks that no plan file is created.

The Node process suite selects the live Route Bootstrap, HELLO, Registration,
Descriptor and JOIN scenarios on Linux. They provision real Admission and
Hosting state and exercise the native receiving command, each selected Carrier
in turn. The QUIC receiver control also uses the Linux receiving command to
prove the UDP-only listener. The portable input tests exercise refusals before
native startup.

The macOS CI process profile also runs compiled Network and Admission
scenarios, including signed State, issuance, durable spending and reopening,
input refusals, process interruption and bounded telemetry. Full local issuance
and Admission lifecycles remain unsupported on Windows; this lane does not
qualify Route or installed Node startup on macOS.

Endpoint history-preparation units use independently signed Epoch/profile bytes
through real Network State, actual participation and role Stock files. They
cover first preparation and retained reopen, Reader/dual-role separation,
partial cancellation and repeat refusal, invalid signatures and preserved Epoch
floors, missing Stock children and erased contents with retained root inodes.
Selection units additionally preserve fixed Entry/Interior choices and refuse
lost roots, contents, leases and floors without writing replacement history.
The genuine Endpoint funding consumer refuses erased Entry history under its
actual independently opened signed State. First preparation creates empty role
histories without selecting members; later borrows require their original files.
The public command is exercised without Startup, a system manager or accepting
Service. These checks do not qualify installed startup, restart or two participants.

The installed Forwarding lifecycle denies the dedicated Node account scalar
D-Bus property reads during explicit recovery. The test first observes the
denial and then recovers through the loaded unit and its empty kernel scope.
The installed byte-stream test identifies both Ubuntu guests before removing
the release label from the disposable reader. It exercises the real Endpoint
and confined worker on that guest.

On Linux, `make platform-launch-unit` selects only in-process platform declaration,
rendered/loaded policy refusal, coherent signed Release pair/retained rollback,
missing State refusal, own-unit activation trigger refusal and original Introduction
slot-history reopen tests. It also selects the in-process Source network plan and signing-purpose checks,
fixed account ID validation, initial Source state preparation, producer
claim/removal/reclaim and deterministic supervisor cancellation joins.
The Source program-change unit authenticates distinct signed program bytes
against one retained Release history and reopens the same genuine signed State
and participation history, retaining the Epoch floor and exposure restriction;
rollback and mixed signed releases refuse. It executes neither program.
The
loaded-policy fixture is detached pure data, not an actual systemd observation.
Release fixtures use actual signatures and the original verifier without claiming
an independent initial pin or an executing artifact. The Route test uses its
actual local history mechanism, with no listener, network or system service.
No installed startup, protection, stop/restart, process-crash or platform
qualification follows from this target. Those remain separate native evidence
for the [owning launch contract](../technical/network-route-node.md#platform-managed-infrastructure-launch).
The supervisor barriers prove only command ordering of Wait, Close and inputs;
they supply no successful Network or platform observation. There is no
unit-only end-to-end serving/platform claim.
Source completion units retain actual local producer history beyond State.Close,
refuse a successor during pending command cleanup, preserve State/command/early
Finish failures and prove a copied Finish cannot clear a later producer. Their
closed local background channel isolates lifecycle ordering, not successful
serving. Linux inspection-policy units refuse expired live records; the platform
projection unit binds the exact two retained roots without transport creation.
Actual root-controlled SourceInspection and mandatory pre-start invocation remain
native evidence; these units supply no fake accepting inspection or manager.

### Node-role declaration codec and prepare-plan command

The node domain's pure runtime-plan declaration codec
(`internal/domain/node/plan/declaration.go`, #673, ADR-0125 decision 6) has
portable behavior tests (`plan_declaration_test.go`): full per-role grammar
acceptance, exact closed role field sets (a foreign role extension refuses),
duplicate/null/unknown-member and short/overlong 32-byte array refusal, exact
Traffic member shapes, and the embedded Network declaration grammar. The codec
preserves the existing runtime byte grammar, including omitted zero-valued members
(the partial-plan acceptance the runtime relied on before); it adds null refusal
and opens no resource. State acceptance, root creation and Hosting
initialization belong to the runtime owners.

`internal/domain/node/provisioning/runtimeplan/command_test.go` exercises the `node prepare-plan`
operator command portably (host quick-check): positive plan production for all five
roles, where each produced plan must decode through the runtime node codec AND be
accepted by the same runtime admission gate (`validAdmissionAuthority` +
`independentRouteRoots` + per-role profile + retirement bounds; Issuer also decodes
its initialize-results sub-plan), plus causal before-effect refusals (unknown role,
missing/unknown/duplicate/foreign-role flag, short node-id, relative root, out-of-
bounds retirement, overlapping roots, bad Traffic, missing Issuer issuance,
existing-output clobber refusal and canceled-context refusal) that create no output
file. These are command/grammar checks, not native installed qualification.

The platform installed gates (`forwarding_platform_native`, `join_platform_native`,
`descriptor_platform_native`) construct their plans as `map[string]any`; the codec
refactor keeps those plan maps admissible because the allowed field set and shapes
are unchanged. Introduction retained repair now consumes the full Introduction
declaration grammar (the former six-field repair subset is normalized); no native
gate built the divergent subset. Native installed acceptance remains separate
Linux/systemd evidence owned by those gates.

The transitional Forwarding orchestration native qualification is retired (#604
FJD stage D, ADR-0125). The former `forwarding-installed-linux` profile, its
`make forwarding-installed-check` lane, the `run-forwarding-installed.py` runner,
the `installation/forwarding` package, the OLD-path installed QA test and its
bootstrap-receipt consumer, the `forwarding prepare-template`, `prepare-request`,
`prepare-plan`, `prepare-hosting` and `prepare-state` producers, the
`prepare-forwarding-release-plan.py` public plan preparer and the
`TestForwardingPreparationNativeActualBuildRecordsAndPublicPlan` build-records
control are removed. `ardents-node forwarding ...` returns typed before-effect
refusals. The platform-led Forwarding lifecycle replaces them: the canonical
platform unit with its mandatory `platform check` ExecStartPre gate,
`ardents-next node forwarding --retained-config` and
`ardents-next forwarding repair-retained`. Retained native evidence is
`TestNativeForwardingPlatformInstalledLifecycle` in `tests/e2e/nodeinstalled` under the
`forwarding_platform_native` build tag (the installed gate),
`TestNativeNodeForwardingBothCarriers` and `TestNativeForwardingRetainedLifecycle` in
`forwarding-process-linux` (`node_process_native`). Forwarding Release signing
is preserved and cut over to the static `ardents-next` program and `internal/host/systemd/infrastructure.service.in`;
the retained signing controls below remain required. The shared candidate
builder `build-forwarding-candidate.py` remains the build-scope reference for
the retained JOIN/Descriptor cohorts; a new-path Forwarding candidate build and
release plan builder is a separate follow-up, exactly as for Source (#604
stage 1.6).

JOIN platform-led retained evidence (#604 FJD stages A+B+C, ADR-0125)
includes `TestNativeJoinRetainedLifecycle` in `join-process-linux`
(`node_process_native`). This test proves the fresh `--config` first launch
creating the participation and receiving histories, joined cancellation with producer
removal, retained `--retained-config` relaunch, and SIGKILL crash refusal (the
next retained opening refuses before listening). Its lifecycle legs are
single-unit: one JOIN pair member owns its own participation root and sole
node-duty fence; genuine paired JOIN byte transfer remains
`TestNativeJoinDuplexAndReopenBothCarriers` in `join-process-linux`.
`TestNativeJoinPlatformInstalledLifecycle` in `tests/e2e/nodeinstalled` under the `join_platform_native`
build tag is the installed gate against the real platform systemd manager: the
mandatory `platform check` ExecStartPre of `ardents-join.service`,
`ardents-next node join --retained-config` as the shared fixed `ardents-node`
main process, stop/relaunch/forward program change/rollback refusal, and crash
recovery through the bounded `ardents-next node join repair-retained` against
real failed-unit manager facts and per-unit cgroup quiescence. The repair
abandons only the sole unresolved node-duty participation fence after the
original read-only manager, stopped-policy and empty-scope proofs; spend
obligations are never repairable, no root is initialized and no runtime starts.
These are fixture-authority component/acceptance evidence with one operator,
not independent participants, whole-host privacy qualification or bootstrap
acceptance.

Descriptor platform-led retained evidence (#604 FJD stages A+B+C, ADR-0125)
includes `TestNativeDescriptorRetainedLifecycle` in `descriptor-process-linux`
(`node_process_native`). This test proves the fresh `--config` first launch
creating the participation and receiving histories and the Store root, joined cancellation
with producer removal, retained `--retained-config` relaunch, and SIGKILL crash
refusal (the next retained opening refuses before listening; the Store flock
lease dies with the process and, with no publication in flight, the retained
Store reopens without an uncertain stage). Its lifecycle legs are single-unit:
one Descriptor member (id 17, domain 2, subrole 5) owns its own participation
root, sole node-duty fence and Store root. The process profile separately exercises publish/lookup, retained
reopen and failure cases over the Route prefix.
`TestNativeDescriptorPlatformInstalledLifecycle` in `tests/e2e/nodeinstalled` under the
`descriptor_platform_native` build tag is the installed gate against the real
platform systemd manager: the mandatory `platform check` ExecStartPre of
`ardents-descriptor.service`, `ardents-next node descriptor --retained-config`
as the shared fixed `ardents-node` main process, stop/relaunch/forward program
change/rollback refusal, and crash recovery through the bounded
`ardents-next node descriptor repair-retained` against real failed-unit manager
facts and per-unit cgroup quiescence. The repair abandons only the sole
unresolved node-duty participation fence after the original read-only manager,
stopped-policy and empty-scope proofs; spend obligations and publication floors
are never repairable, no root is initialized and no runtime starts. Descriptor
adds a causal mid-Publish-crash Store stage-recovery leg: a genuine signed floor
is committed through the real Store owner, the retained runtime is SIGKILLed, and
the reserved uncertain `.record-stage` is left in the records directory (a
bounded fixture of the crash shape, since the stand cannot deterministically
interrupt the serialized network writer mid-Publish). A plain retained start
refuses the uncertain stage; the bounded repair validates the committed floor
first and removes only the staging under the exclusive Store lease
(`reachability.RepairRetainedStoreStage`), then removes the producer; the
post-repair launch opens the Store cleanly and listens, and the committed
publication still resolves byte-exact. These are fixture-authority
component/acceptance evidence with one operator, not independent participants,
whole-host privacy qualification or bootstrap acceptance. The transitional
Descriptor orchestration retired in stage D (#604 FJD stage D, ADR-0125); these
retained repair/platform gates are independent of the removed package.

The four installed lifecycle gates identify each original launch through the
manager's InvocationID. Readiness requires an authenticated operation and a
matching InvocationID on both sides of the exchange. Source uses authenticated
`latest` and checks the signed `latest` and `by-digest` bytes. Forwarding opens
and joins a real stocked Prefix through the installed Entry. JOIN checks paired
duplex bytes and directional EOF through the installed member. Descriptor
requires a Publish ACK and byte-identical lookup. The three Route gates check
durable spend at the exact installed receiver. Native peers use separate roots
and genuine admitted TCP/TLS roles.

The installed JOIN readiness exchange sends 96 KiB each way.
A separate root-driver test, `TestInstalledJoinRefillAndReopen` in the same
`join_platform_native` profile, sends a deterministic 33 MiB body on TCP/TLS
and QUIC. Both drivers finish the two directions, wait up to one second in
total for funding attempts still attached to the original holders, and check
the responder's decoded JOIN CLOSE after the initiator starts retirement.
The driver records each holder's work and physical cleanup independently.
The bulk scenario also checks the increase in installed Spend and reservation,
zero reservation after close, and exact Spend bytes in the next invocation.
The tagged observations exist only in the installed driver build. The
`close-after-terminal` case of
`TestJoinedWriteUsesPaidFramesBeforeRefillAcknowledgement` holds the physical
ADMIT acknowledgement to exercise a pending attempt deterministically. These
checks cover JOIN. Service Terminal confirmation belongs to Connection.

A clean stop requires the successful manager result and the complete
joined-cancellation event from that unit and invocation's trusted journal
fields. A killed invocation's journal has no joined report. The journal
oracle separately refuses stale, missing and incomplete records. The native
Descriptor process owner check also holds a real State borrower to confirm
that completion and resource release wait for it.

The transitional JOIN orchestration native qualification is retired (#604
FJD stage D, ADR-0125). The former `join-installed-linux` profile, its
`make join-installed-check` lane, the `installation/join` package, the OLD-path
installed QA tests, the `join prepare-template`, `prepare-request`,
`prepare-plan`, `prepare-hosting` and `prepare-state` producers, the
`prepare-join-release-plan.py` public plan preparer and the
`TestJoinPreparationNativeActualBuildRecordsAndPublicPlan` build-records control
are removed. `ardents-node join ...` returns typed before-effect refusals. The
platform-led JOIN lifecycle replaces them: the canonical platform unit with its
mandatory `platform check` ExecStartPre gate, `ardents-next node join
--retained-config` and `ardents-next join repair-retained`. Retained native
evidence is `TestNativeJoinPlatformInstalledLifecycle` in `tests/e2e/nodeinstalled` under the
`join_platform_native` build tag (the installed gate), the `TestNativeJoin*`
workloads in `join-process-linux`, including `TestNativeJoinRetainedLifecycle`
(`node_process_native`). JOIN Release signing is preserved and cut over to the
static `ardents-next` program and `internal/host/systemd/infrastructure.service.in`; the
retained signing controls below remain required. The shared candidate builder
`build-forwarding-candidate.py` remains the build-scope reference; after the
Descriptor retirement its `ardents-node` cohort has no remaining role consumer,
and a new-path candidate build and release plan builder is a separate follow-up,
exactly as for Source (#604 stage 1.6), Forwarding and JOIN (#604 FJD stage D).

The transitional Descriptor orchestration native qualification is retired (#604
FJD stage D, ADR-0125). The former `descriptor-initial-stopped-linux`,
`descriptor-startup-linux`, `descriptor-publish-linux`, `descriptor-restart-linux`,
`descriptor-replacement-linux`, `descriptor-recovery-physical-linux` and
`descriptor-recovery-linux` profiles and their `make` lanes, the
`installation/descriptor` package, the OLD-path installed QA tests, the
`descriptor prepare-template`, `prepare-request`, `prepare-plan`,
`prepare-hosting` and `prepare-state` producers, the
`prepare-descriptor-release-plan.py` public plan preparer and the
`TestDescriptorPreparationNativeActualBuildRecordsAndPublicPlan` build-records
control are removed. `ardents-node descriptor ...` returns typed before-effect
refusals. The platform-led Descriptor lifecycle replaces them: the canonical
platform unit with its mandatory `platform check` ExecStartPre gate,
`ardents-next node descriptor --retained-config` and `ardents-next descriptor
repair-retained`. Retained native evidence is
`TestNativeDescriptorPlatformInstalledLifecycle` in `tests/e2e/nodeinstalled` under the
`descriptor_platform_native` build tag (the installed gate), the
`TestNativeDescriptor*` workloads in `descriptor-process-linux`
(`node-descriptor-check`), including `TestNativeDescriptorRetainedLifecycle`
(`node_process_native`). Descriptor Release signing is preserved and cut over to
the static `ardents-next` program and `internal/host/systemd/infrastructure.service.in`; the
retained `descriptor-forward-release-linux` signing lane and the
`descriptor-store-retained-linux` live Store history/repair lane remain
required. The disconnected read-only Node inspection wrappers retired after
their last production consumer. Their shared custody, floor and reader checks
remain production-live through SourceInspection, the live Store and bounded
repair.
The unused Spending, Hosting and Store inspections are retired; the active
receiving owner retains strict existing-history, burn and lease checks. The live
Hosting owner retains durable reservations and its original lease; Store retains
signed floors, custody and bounded repair.

`TestForwardingBuildRecordsAndSourceManifestRules` exercises the shared public
build producer's exact source byte/mode grammar, duplicate refusal and actual
compiled module projection without supplying a build or authority fixture. The
builder remains the build-scope reference for the retained JOIN/Descriptor
cohorts; the former Forwarding-specific safety-horizon plan preparer retired
with the transitional orchestration. These portable rules do not execute or
qualify Linux builds.

`TestForwardingTokenAuthorityNativeGenuineCustodyStateAndStock` is bounded
root-controlled `network-signing-linux` preparation, with no installed Issuer.
Actual new Custody creates a distinct encrypted Permission authority. Its
public receipt enters the actual canonical State/Record/Epoch/profile/key-material
producer chain. A separate real State owner accepts those signed bytes; Stock
and Issuer obtain fresh authenticated facts from that owner at every boundary.
Custody signs the exact Stock request through Allocation and encrypted successor
persistence, with exact-repeat bytes and an unchanged repeated generation.
Real quota, immutable canonical material, result persistence and blind Stock
completion produce three finite Forward tokens. Two presentations verify through
Receiving; wrong receiver and damaged bytes refuse. After original State closes,
the remaining genuine token and retained issuer response are unavailable.
The test supplies only a fresh in-memory password front-end to the existing
Custody owner, never a private authority, generic signer or terminal bypass.
No private fixture key is extracted, no old/Next backend is called, and no Route,
Hosting reservation, receiving spend, installed runtime, operational family or
bootstrap qualification is claimed by this credential-preparation case.

`TestRoleProfileNativeCanonicalEpochInventoryAndSignature` belongs to
root-controlled `network-signing-linux` offline preparation. Independently pinned
canonical provisioning command creates real State/Node keys, signed Records/Epoch, actual
Admission material, the public profile plan and its fixed State signature.
Independent Epoch/closedprofile verification matches exact signed Record
digests/generations and public keys; wrong State signer, bad reviewed hash or
changed unsigned bytes refuse before output/private-key access respectively.
Foreign schema, stale/future reference, wrong Network, State/Node authority
alias, mismatched issuer key, missing class, duplicate/unknown duty, actual
Epoch-domain contradiction and damaged signed proof refuse before an absent
private path is read. Original State-key custody remains unchanged; no private
fixture key bytes are read by the test. Its supplied Permission-authority public
test pin proves no private Permission signing. The single declared family has
only Rendezvous assignments: this is profile preparation evidence, not an
installed Forwarding duty, independent-family eligibility, State acceptance or
an installed/bootstrap qualification claim.

`TestRoleTokenMaterialNativeCanonicalInventoryAndRetainedRoot` belongs to
root-controlled `network-signing-linux` preparation with the independently pinned
provisioning command. Real canonical Node-key preparation supplies only its public signer;
the token-key command uses the genuine Admission material owner. Reopened public
inventory and class/hour SPKIs must match the exported bytes and receipt hash.
No private key bytes are read by the test. Repeated output refuses and preserves
original material identity/access/mtime and public bytes. The separate
`TestForwardingTokenMaterialNativeCancellationRetainsLeaseAndCloseFailure` holds
the real material lease across cancellation, proves competing Open remains busy,
then injects an actual original descriptor Close. Both cancellation and physical
Close failure remain reported; no public output appears, the original lease
physically releases and partial output refuses another initialization. These are
offline storage/preparation checks, not State, installed Issuer or bootstrap
acceptance. Pure flag tests reject ambiguous IDs, intervals, paths and options
before output creation.

The offline cases in `make network-signing-check` use the canonical static
`ardents` executable, verified against the supplied SHA-256 pin. Use the same
build for both operation groups. Provisioning takes
`ARDENTS_INFRASTRUCTURE_PROVISION_PROGRAM` and its `_SHA256` pin.
Release signing takes `ARDENTS_INFRASTRUCTURE_RELEASE_PROGRAM` and its
`_SHA256` pin.
`TestControlProvisioningKeysNativeRoleAndPurpose` exercises all six Node/State
key-preparation commands in Forwarding, JOIN and Descriptor. It checks distinct
public keys, exact role and purpose receipts, private file mode and inventory,
and refusal to reuse another role's or purpose's occupied output.
`TestControlReleaseKeyReceiptsNative` uses the pinned Release signer for
Source, Forwarding, JOIN and Descriptor. It derives the public keys from
each role's generated fixture files and compares the exact receipt bytes,
including the operation, threshold and digests. It checks that an occupied
output produces no second receipt.
The fixed-role tests live in `internal/domain/node/provisioning/infrastructure`.
The same selection executes the affected Forwarding Node, Epoch, profile,
token-material and token-authority chains. The Source cohort shares the
independently pinned command, with pure plan tests in `sourcegenesis` and the
non-root State acceptance control in the provisioning integration tests.

The shared Control mechanisms deduplicated in #718 (audit E1-4 candidates 2-3,
E1-3) keep executed portable coverage: `TestNodeCertificateHasOnlyExactNodeTransportProfile`
pins the one strict Node transport leaf profile and verifier against foreign
subject/DNS/IP/CA/usage/interval/key/corrupt certificates;
`TestUniqueOptionsGrammarPinsFlagCompatiblePredicate` pins the single
public-option grammar, including the bare-"-" terminator edge and the Epoch
repeatable set; `TestDecodeHex32RequiresCanonicalLowercaseShape`,
`TestDecodeIdentifierKeepsClosedProfileContract` and
`TestControlPublic32RejectsZeroAndNonCanonicalIdentifiers` pin the shared hex-32
core and the distinct closed-profile versus offline-preparation identifier
contracts. The role argument/plan refusal tests continue to exercise the same
shared decoders through their own schemas and validators.

`TestRoleEpochProvisionNativeCanonicalRecordsSignatureAndSelectedProof`
belongs to root-controlled `network-signing-linux` preparation with independently pinned
canonical Control. It generates separate actual State/Node keys and signed
Records through canonical commands, prepares/signs the exact Epoch and verifies
its actual bundle through new Epoch with selected materialization index1.
No private key bytes are read by the test. Wrong signer, bad pin and changed
unsigned bytes with a correct hash refuse before a missing private input is read
or output is created; original State key identity/access remains unchanged.
Deterministic controls cover foreign schemas, stale/future references, absent
target, authority/Node-key alias, seed/domain/input ambiguity and damaged signed
Records. Historical but still-valid signed Node declarations remain usable as
public facts. No State/Startup/installed or independent-family claim is supplied.

`TestRoleNodeProvisionNativeCanonicalKeyRecordAndCertificate` belongs to
the root-controlled `network-signing-linux` preparation profile. Independently pinned
canonical provisioning command creates its own protected Node key, prepares a public Record
from flags, signs the exact reviewed bytes and creates the matching closed Node
certificate. The test reads no private key bytes. New Epoch and the independent
X.509 verifier inspect actual public outputs. Wrong pins must fail before a
missing private path is read; a separately generated wrong key, repeated key
output and canceled birth refuse without new output. Deterministic controls
reject identity/purpose/time/Carrier/endpoint ambiguity and actual extra X.509
subject, SAN, CA, key, interval, usage or signature. This is neither membership,
State/Startup acceptance nor installed or independently operated qualification.

`TestForwardingLoadUnitReplyIndependentVector` reproduces the actual fixed
Forwarding D-Bus object response that the formerly Source-only physical reply
grammar refused during initial stopped installation. The Linux deterministic
systemd suite checks each original connection's closed vocabulary: reciprocal
Source/Forwarding refusal, other duties, foreign manager, unknown vocabulary and
every truncation. The fixed-purpose matrix independently encodes the accepted
unit objects and the rejected job objects for every read-only role. The portable observation package exercises exact
signatures, integer precision, duplicate-field refusal and bounded JSON. Loaded policy belongs to the platform-led
pre-start check; accepting a native frame cannot grant Start or reuse Source
startup authority.

`TestForwardingPreparationNativeInitialReleasePurposeAndKeyCustody` belongs to
the existing `network-signing-linux` offline native profile. After the #604
FJD stage D signing cutover it additionally requires independently pinned actual
static canonical `ardents-next` and offline Release programs through
`ARDENTS_FORWARDING_NEXT_PROGRAM` / `_SHA256` and
`ARDENTS_INFRASTRUCTURE_RELEASE_PROGRAM` / `_SHA256`. The test
uses the embedded unit template and runs the actual Forwarding key, public-plan and initial-signing
commands; verifies five distinct private/public keys, ordinary three-of-five
metadata signatures and exactly two target purposes; and refuses foreign plans
and a substituted actual Control executable. Original key/output descriptor
loss plus cancellation is exercised after signing, before a file and at commit.
No successful root escapes; partial output retains its inode and refuses fresh
retry. The fixture's two named builders share one controller and supply no
independent-build, operational, installed or bootstrap qualification claim.

`TestForwardingPreparationNativeForwardReleasePreservesRootAndRaisesFloors`
uses the same offline root/protected profile and two independently pinned
canonical programs. It invokes actual descriptor, key, public-plan, initial/
forward-signing and inventory commands for three successive versions, retaining
one exact initial Root and increasing each signed metadata version and reference.
Same-version predecessor and different-key controls must refuse before creating
metadata or diagnostic history. The controlled public build claims qualify only
this signing boundary; the former installed resource-only journey retired with
the transitional orchestration. Neither test starts a Node, selects an installed
generation, consumes a runtime root or supplies a recovery proof.

The `network-signing-linux` profile exercises actual public preparation in
`ardents-next` for the fixed roles. It checks canonical bytes, refusal of
changed or foreign inputs and durable output identity. The separate native
Control signing tests execute the fixed Release plan and signer, using the
new public preparation command for the actual predecessor inventory.

The native canonical signing fixture additionally constructs a deliberately
hostile threshold-signed Source metadata set. Its two genuine Release target
authorizations differ only in the generation target's no-new-work bound. The
maintained signer refuses that mismatched public plan before output birth;
test-only signing supplies the hostile metadata without adding a command.
The actual `AuthenticateCandidate` consumer first admits a healthy candidate
against retained floors, then refuses the hostile pair twice with `ErrBinding`.
Each target must independently authorize, so a bad signature, expired role or
wrong artifact cannot stand in for pair incoherence. Already admitted floors
remain unchanged through the repeated refusal. This is native component
admission evidence, not installed lifecycle or canonical command cleanup proof.

The offline Source signing test creates a real short Timestamp from the
retained distribution. It observes both canonical target decisions against
the same retained Release history with actual wall time before and after
expiry. Both targets authorize before expiry and refuse with
`release-expired` afterwards. Floors remain unchanged. This is offline
verification evidence; installed expiry has its own native profile.

`TestSourceArchivedManagerBindsOwnerAndOriginalBrokerAtLiveGuards` evaluates
the actual retirement/startup preconditions with detached contract-shaped
values. The archive's unique manager name must match the retained original
owner, while the separately pinned full broker/name identity remains unchanged.
A new broker reusing the same owner, and substitutions of original PID,
invocation, process/cgroup/event identities or join facts, must still refuse.
This pure regression supplies no live/native authority and does not replace
installed lifecycle evidence.

The offline native Source signing controls also exercise canonical timestamp
refresh and its unchanged Root/Snapshot/Targets bytes, fixed artifacts and exact
Snapshot reference. The actual Release verifier uses one retained diagnostic
history: both Source targets authorize before the short Timestamp expires,
refuse at an explicit later reference time, and authorize with only the next
Timestamp changed. A valid forward generation and an expiry beyond an unchanged
parent role refuse the timestamp-only purpose before dependent output births.
This controlled verifier-time check is separate from actual installed wall-clock
expiry, which still requires its exact accepted cohort.

`network-signing-linux` additionally runs Source's native read-only State
inspection tests: signed retained history, actual numeric ownership, existing
exclusive lease, copied-handle denial/join, live-original refusal, expiry,
missing/substituted semantic inputs and failed-acquisition descriptor release
without GC. These component checks initialize no installed Source and require
no installed bootstrap decision. Cross-compilation includes their exact binary.

Source infrastructure artifact tests independently encode the exact descriptor
and seven-file inventory, use real ordinary Release signatures and run a canonical
compiled consumer from the identical enrolled program file. Linux command cases
cover foreign actual executable, initial/candidate separation, retained no-update,
wrong pin/local binding/target/resources/metadata/expiry, canonical/physical
inventory refusal, rollback/conflict/reopen and original caller/Close handoff.
Existing Endpoint/v3 and Release consumer positives/refusals remain separate.
The existing `network-signing-linux` profile additionally selects
`TestNetworkSigningInfrastructure*`: genuine public preparation to the compiled
initial consumer, independent byte/digest oracles, original input/output mutation,
cancellation plus native Close failure, retained partial output and a fresh
healthy counterpart. Run that complete checked native profile with root-controlled
private TMPDIR; missing prerequisites fail. Release owner race tests retain
their genuine uncertainty/cancellation/floor-publication/reopen/physical-join
controls. No test installs or starts an infrastructure role. Test signatures and
independently supplied test pins are controlled fixtures, not operational trust,
bootstrap acceptance or independent security validation.

Forwarding resource discovery partitions out the separately registered Source
profile as well as the four other receiving profiles. Its exact nine-test
inventory and execution selector remain unchanged. Source's four native
resource tests still require their own exact discovery and actual execution in
`run-source-native.sh`; a role's PASS cannot qualify another profile.

The initial Network key inventory uses the same profile. The compiled-command
cases independently verify the State and Node key inventory, receipt and signed
State chain. Provisioning runs the original generation/encoding refusals,
retained-output reobservation, process cuts and non-root admission cases where
the key preparation transaction is implemented.

Node certificate provisioning uses the existing `network-signing-linux` native
profile and its `TestNetworkSigningNodeCertificate*` cases. The real initial
key, unsigned preparation and Record signer commands produce original inputs.
Independent standard-library DER/PEM/key/signature/interval/profile oracles and
causal wrong proof/purpose/key/Carrier/time controls examine the actual output.
The certificate purpose also runs the original input/refusal/partial-write and
killed-then-Wait-joined process-cut controls. Shared native writer/custody rules
are unchanged; their complete existing profile remains required.

`node-process-linux` includes `TestNativeNodeProvisionedCertificateBothCarriers`, and
`node-join-linux` includes `TestNativeJoinProvisionedCertificateBothCarriers`. Genuine
key/preparation/Record/certificate commands supply the exact original runtime
paths. The independent State fixture's canonical Record must match the actual
producer bytes. Signed State/profile and Admission/cohort authorities remain
isolated fixtures, not operational bootstrap or independent families. Actual
Forwarding traffic and JOIN duplex workload retain original process protection,
durable spend/resources and physical stop/join checks. Runtime credential and
transport mechanisms are unchanged. This proves no installed infrastructure,
operational ceremony, power-loss or anonymity qualification.

The QUIC receiver control holds one jointly bindable loopback endpoint with a
real TCP listener and a real UDP socket before the receiver starts, so the
Carrier selection can take neither protocol's port for the other. Exhaustion
of the loopback pair remains an invalid environment, never a skip or retry of
a Carrier assertion. No host exclusion or foreign workload is changed.

Source trust preparation uses the existing `network-signing-linux` native
custody profile, whose exact command selector also includes
`TestSourcePreparationNative*`. The genuine public-only command succeeds with
all three external private paths absent. Closed declarations and commitments,
explicit roots/name/purpose/pins, collisions and original public/native custody
have causal refusals. Finite output checks include final-byte/inventory mutation
after original-input I/O, independent Close/receipt failure, a real RLIMIT_FSIZE
partial write and original process cuts followed by Kill/Wait and non-adoption.
Original-reference expiry is checked before use and after held real input I/O.
A substituted plan with identical bytes or a public certificate with a changed
commitment refuses publication.
No failed attempt is erased by a restored healthy control. The independent
Source pin vector fixes the literal domain separator, zero byte and raw key;
real TLS controls separately check CA/name/server pin and CA/client pin, EKU and
validity. Offline observation does not attest runtime key access.
The public observation helper and its semantic tests compile only on Linux,
where their genuine preparer exists; the independent pin vector remains portable
with the runtime credential mechanism. No Windows production-deadcode allowance
or test-only accepting consumer is added.
`TestSourceCancellationJoinsOriginalNativeClose` holds the real original TCP
Close and requires cancellation retirement to wait for its actual completion;
normal retirement separately stops the callback without closing caller-owned
work. Fetch and serving consume this same private mechanism. A finite negative
observation is never used as evidence of physical completion.

`source-process-linux` runs `TestNativeSourcePreparedCohort` with two genuine
Source processes and a client that verifies signed LATEST and BY_DIGEST
responses. An invalid startup key refuses without affecting the other Source.
An invalid PEM written after launch cannot replace the loaded key. After a
process kill the retained producer prevents an unverified relaunch. The
fixture shares one controller.

`TestNativeSourceAuthenticatedDistributionAndJoinedRetirement` and
`TestNativeSourceKeepsStartupInputs` start the pinned Source binary directly.
They use real authenticated loopback TLS, check signed response bytes and
peer-local refusals, signal the original process, join it and reopen State.
Their driver uses no system manager. The full `source-process-linux` profile
also runs the separate supervised preparation and retained lifecycle scenarios.

`TestNativeSourceKeepsStartupInputs` changes each startup file or its ancestor
while Source is running and requires a new authenticated request to return the
original signed digest. The process must join on SIGTERM.
Component controls exercise startup access and identity checks, failure during
partial acquisition, live clock evidence and physical State closure.

`source-process-linux` also discovers and executes exactly
`TestNativeSourceRetainedLifecycle` in its own bounded process: one sequential
retained-invocation scenario over genuinely prepared State/participation roots
and an explicit first pin of the actual pinned command bytes. Preparation
composes the prepare-state owners once on vacant roots; repeated fresh
preparation refuses. The first pin runs the genuine enrolled executable through
the development authenticate-initial command (executable provenance binds
/proc/self/exe); the platform initialize-trust fixed-path composition keeps its
separate installed coverage. Each serving phase runs the genuine `source serve-retained`
command under the selected Source profile: cold retained opening refuses
missing history, the first launch claims the original producer and distributes
canonical signed bundles, requested stop joins completion and removes the
producer, relaunch is a new independent invocation over the same histories, and
a strictly forward signed generation authenticates against retained floors
while rollback/mixed metadata refuse without rewriting State or participation
bytes. A killed invocation supplies no completion evidence: the producer stays
retained and the next retained opening refuses before listening. The
command-level fixed-account preparation gate and fixed-path platform
declaration gates keep their separate coverage; no installed unit,
loaded-manager platform check pre-start or repair-retained manager qualification
is supplied here — those remain the separate native installed evidence gate
(`source_installed_native`, `TestNativeSourceInstalledLifecycle`). One fixture
operator, not independent participants.

The existing `network-signing-linux` profile also checks initial State/Node key
preparation through the real `prepare-initial-keys` command. It requires actual
Linux root, root-owned direct ancestors and a private 0700 protected TMPDIR.
Lower/upper counts have exact complete inventories and independent standard-library
PKCS8, seed/public, purpose, index and digest verification. Generated keys feed
the real public preparations, Record/Epoch/profile signers and State acceptance
on independent development roots; Admission authority is a separate fixture.
Wrong generated role/key and reviewed pin refuse before healthy commands.
Isolated failure seams cover generation, encoding, duplicate/inconsistent keys
and owned-buffer clearing. Native mutations, cancellation, contention, retained
physical errors, real partial writes and killed/Wait-joined original children
check incomplete-output refusal. Public receipt presence cannot convert failed
work to success. Shared physical writer changes renew preparation/signing checks.
Final readback follows original input reobservation; actual byte/inventory/link
changes at that boundary refuse, including through the existing signed-output
and profile consumers. Original cancellation and a separately failed physical
Close both survive the same refusal.
Linux declaration tests execute with their genuine production consumer; other
platforms check explicit pre-effect refusal. These controls qualify neither power loss, operational bootstrap,
independent custody/families nor installed execution.

The `network-signing-linux` profile (`make network-signing-check`,
`network_signing_native` tag) requires actual Linux root, direct root-controlled
ancestors and private 0700 TMPDIR on native. It exercises the genuine
initial Record/Epoch and closed-profile signing commands with isolated supplied keys, exact public
preparation commitments, independent signature transcripts and new State
acceptance on independent roots. The positive chain uses three distinct State,
Node and Admission keys and the actual profile-signing command. Independent
canonical profile bytes and the fixed-domain transcript are compared; wrong
purpose, pin, private key, public context and State Record/role/issuer inputs
refuse with healthy controls. Profile custody and process-cut controls exercise
the actual private operation; imminent actual expiry checks follow input I/O
and output I/O without changing the original reference or six-hour grammar.
Exactly one of two original profile-signing attempts wins fresh output custody.
Original input replacement/access/cancellation refusals and deterministic
exclusive output inventory, readback, file/directory sync/Close failures,
concurrency and killed/joined original writer children are separate controls.
Process cuts establish no power-loss qualification. Missing prerequisites fail;
ordinary gates cross-compile this profile and do not imply native execution.
Signature and native custody tests compile only on Linux with their genuine
production consumer. Canonical PKCS#8 byte-codec tests belong to the portable
`internal/encoding/ed25519key` package and run on Linux, Windows and macOS.
Other platforms retain explicit refusal before native signing effects; no
private signing helper is kept reachable only by its tests.

The `network-preparation-linux` profile (`make network-preparation-check`,
`network_preparation_native` tag) exercises the real three `ardents-next network
prepare-*` commands, exact canonical unsigned Record/Epoch/profile outputs and
independent Network fixture bytes. Isolated test-only purpose-specific signers
sign those exact outputs; actual new State accept-epoch/accept-profile and
inspection consume them on independent roots, with altered, foreign-key,
purpose-confused and signed foreign-record refusals followed by healthy controls.
Fixture families are not independent operators. These tests deliver no private
product signer, complete provisioning or installed qualification.

Portable plan tests reject duplicate/unknown/trailing/mixed declarations and
noncanonical key/identifier/time/number shapes. The unsigned writer
publishes the original bytes and refuses to replace them. Native Linux tests retain
original parent/file descriptors through cancellation, exclusive creation,
write/sync/close/readback, replacement/symlink/hardlink/inventory refusal and
independent physical failures. Five child-process cuts hold the actual native
writer at directory birth, file birth, write, close and directory-sync barriers;
the parent kills and joins each original child, preserves its prefix and proves
that a new invocation refuses adoption. This is process-interruption evidence,
not power-loss or hardware durability. Selected native execution of these cases
requires a private caller-owned Linux temporary directory. Windows retains portable grammar checks
and explicit native-effect refusal. An isolated
child's finite file-size limit produces a real partial write with retained EFBIG
and a non-adoptable prefix. Only that child changes its own limit. Ordinary
quick/full gates cross-compile the tagged tests; selection of the native profile
is a separate required execution, never inferred from that compilation.
The exact former unused-symbol allowances for new Network unsigned preparation
are removed: the new public commands are genuine production consumers. Remaining
local-participation diagnostic allowances confer no provisioning permission.

The registered `node-development-linux` profile invokes
`make node-development-check`: a finite three-iteration series of all five
complete original Node profiles, genuine non-test preflight, continued actual
prerequisite checks and shared own-job serialization. The runnable
[native recipe](../../scripts/node/README.md) owns source/artifact pins, external
evidence, scheduling and failure retention. Ordinary success and intentional
resource/evidence/caller/placement refusals remain distinct. It establishes a
bounded development baseline only; no installed, platform or capacity claim.

## Selected release Carrier coverage

`channel/native_refusal_test.go` independently decodes a real lower BYTES
prefix before retiring that lane during an incomplete upper frame. The upper
operation must remain failed without inventing a native cleanup failure from
successful lower output. Its paired control introduces an actual late native
write failure and requires that original cause in both lower and upper physical
results. Existing raw partial-write, deadline, close and late-failure controls
remain required; this mechanism fixture supplies no successful domain authority.

[ADR-0136](../adr/0136-return-quic-from-patched-official-source.md) returned QUIC
to the Carrier set of the nearest closed release on 2026-11-28, superseding
[ADR-0122](../adr/0122-select-tcp-only-closed-release.md) for the Carrier set.
The return is delivered in stages. The Carrier selection admits QUIC again
(#1081): the Route scenarios of the checked profiles run once on each selected
Carrier, with all applicable causal refusal, lifetime, resource, persistence and
cleanup cases, and no attempt selects the other Carrier in place of the signed
one. Until the both-Carrier qualification is accepted (#1082), no installed
role is qualified on QUIC and installed scenarios keep their TCP/TLS legs.
Historical both-Carrier receipts describe their original candidate. Mandatory
quick/full gates remain enabled. A changed source, profile or canonical artifact
requires new affected evidence; selection is not QUIC security qualification or
permission to change other protection parameters.

The predecessor Node file writer and its pipe and socket tests have been
retired. Lifecycle fixtures still observe events through their supplied
callbacks. The qualification reader and diagnostic timeline tests exercise
the retained `ardents-node-event-v1` journal input, including bounded Node
evidence and refusal of malformed records.

The receiving Carrier admission accepts exactly the two selected profiles and
refuses every other signed profile before socket acquisition or token
presentation. `TestRouteReceivesSignedQUICWithoutTCPFallback` starts an actual
receiving process for a signed QUIC duty: it reports listening while its UDP
endpoint is bound, the TCP port of the same endpoint stays free, and stopping it
releases the endpoint and every reservation. The removed QUIC adapter's earlier
deadline and role-observation receipts remain historical evidence of their
original source.
`TestRouteReceivesSignedQUICWithoutTCPFallback` acquires its TCP and UDP
sentinels on one jointly bindable loopback endpoint before the receiving
process starts; an occupied-UDP control verifies that the receiver leaves the
other protocol's port free. Carrier assertions and operations are never retried.

The signed-Network command fixture keeps its shared state in both checked
profiles. Only `document_worker_installed` adds receiving-root reopen controls and
their joined verification callbacks; ordinary tests have no dormant copies of
those fields. Both profiles retain genuine Network owners and their own checks.

`node/outer/retirement_queue_test.go` holds the return of a fully delivered
original frame while a sibling CLOSE remains queued, then closes the actual
pipe peer. Parent retirement must refuse that unemitted terminal without a
physical cleanup failure and still join the original writer. A late original
Write failure remains in the joined result. These scheduling controls establish
neither authenticated authority nor installed qualification.

The Descriptor original-caller post-commit fixture retains its actual committed
result until the original receiving context observes cancellation. Local caller
cancellation alone cannot establish that remote boundary: releasing the result
earlier can race real response output with CLOSE. The fixture still checks
durable Store bytes, irreversible spend, reservations through join and reopen;
actual physical deadline, write and unrelated cleanup failures remain failures.

Connection's `attachment_records_test.go` checks that joining one original
record owner waits for both its actors and retains both errors; a sibling's
completion cannot substitute. Incomplete stale/retiring actor fixtures refuse
before transport I/O and retain their own refusal without changing replacement
state. These controls supply no authenticated stream or successful recovery.
`stream_retirement_test.go` renews actual control-ledger transitions after a settled
Application result and refuses tail completion at every missing current proof.
This pure rule test supplies neither authority nor a decoded Route witness.
The installed delayed-observation refusal fixture retains the exact joined
logical Close result for its later cleanup comparison. A canceled original Job
can supply its own retirement refusal alongside cancellation; that is not a
successful Application result. After joining the original Source and Publication,
it also retains their complete work results for the same exact-result comparison.
Those errors are not normalized into success. The fixture separately requires
nil physical Stream and worker cleanup, immutable repeated Close, no late
plaintext and no completed-current worker. Unknown sibling failures still fail
the comparison.
The native `after-request-terminal-loss` case holds only the delivery of actual
authenticated request EOF to the original Publisher worker, interrupts the
original Rendezvous and resumes the same Text request/response over replacement.
Its reader/writer and control actors continue during the observation gate; it
does not assert that a particular receipt or confirmation was lost.
Route channel's active nested-deadline test delays the return of an actual lower
Write refusal, then applies deadline, interruption and original-bound updates
while its upper writer remains selected. No physical output or upper cleanup
failure may be invented. Separate raw-connection tests preserve real owned
deadline failures through ordinary, interruption, bound and control-bound uses.
These mechanism fixtures provide no successful domain authority or Service.
`deadline_effect_test.go` holds original initial/deadline/interruption/bound and
control-bound physical calls. Local sealing must remain available; late return
must not restore a longer bound. Close waits for the held effect and original
writer and retains its actual late failure. These are framing mechanism controls,
not Network/Service authentication or native platform qualification.
The issuance draft tests consume an actual signed Network view, refuse changed
profile/network/issuer/receiver/duty and expired or extended horizons, then
withdraw actual fixture clock availability after drafting. Fresh Stock must
refuse before reserving a batch or changing its finite allowance. The detached
Prefix binding in that refusal case supplies no successful transport or Job.

`publication/durable/generation_flush_unix_test.go` controls an original native
directory flush on a genuinely reserved Credential. The local commit comparison
must succeed while that write is held; original reservation/root retirement
must deny it before the write is released, while Close still waits for the
original writer. These Unix-family cases run with the durable package in
`route-prefix-linux` on Linux and execute natively on macOS after the lease
seam re-tag (#880, #691); they establish neither an accepting Instance nor
installed Connection readiness.

Instance's `binding_observation_linux_test.go` reobserves a genuinely accepted
native root and reserved Publication floor, refusing canceled callers, changed
floor bytes and a replaced Instance inode. Its held original observer controls
only retirement ordering: local denial precedes its join, and original private
material remains until that join. These cases provide no qualified Publisher,
accepting registration or successful Service Connection.
`binding_linux_test.go` additionally checks concurrent consumption of one actual
floor/private state and refusal of foreign Binding retirement even when private
backing bytes and the lifetime are shared. These original-pointer and persistence
controls grant no accepting stream or new qualified Job.
Stock's `observation_retirement_linux_test.go` holds actual fixture observations
before token consumption and before/after blind-signature verification, while
real issuance and presentation journals remain in use. Close must deny immediately
and join the original observation; a late result cannot return a token or deposit
verified stock. Fixture authority facts here do not establish signed Network or
successful Route admission.

`TestFundedSourceBootstrapAndAdmittedIssuanceBothCarriers` exercises the production
cold Source funding composition against actual signed Network, approved holder,
blind issuer, receiving Admission and Hosting/Route owners. Exactly two finite
bootstrap batches precede fresh admitted Source channels and an ordinary issuer
exchange on TCP/TLS; quota and original physical retirement remain
checked. The fixture's second bootstrap batch funds three issuer Control
presentations and a signed-inventory Descriptor Store Control. Actual Publisher
composition seeds four issuer Controls within its original finite permission.
The next retained prefix checks one two-recipient Forward batch
without an intervening Control refill, with separate real admissions and exact remaining
quota, instead of issuing each missing Forward token in a separate exchange.
Both funded physical openings complete while a separate Stock preparation and
the command issuance gate remain held; their original tokens need no new batch.
JOIN preparation then requests only a genuinely missing signed recipient and
retains exact quota, original Source and cancellation checks. These are Stock
and transport controls, not successful Instance authentication.
Its signing/permission infrastructure and cleanup observer are fixtures,
not a qualified worker or installed Startup. Stock preparation tests separately
check original coordination, copied/canceled handles, ordered multiplicity,
foreign profile refusal and no allocation/presentation refunds.

The retired installed installer profiles are superseded by the platform-led
launch, replacement and two-host journey qualifications documented below.

`TestExecutionSignedInstalledResources` in the deterministic Release profile
builds the canonical linux-amd64 participant and Text programs on the test host, combines the seven maintained
packaging resources with independently encoded signed Enrollment/Release inventory,
and executes genuine initial generation byte authentication. A coherent signed
candidate advances the same retained Root and history; the older signed snapshot
must then refuse as a candidate. Its ephemeral signing
and builder facts are fixtures. It does not start a manager, supply a completion
peer or establish installed startup, containment or independent release custody.
Changing the actual Text binary with the original pin and signed inventory must
refuse Enrollment verification against the original signed inventory.
The ordinary metadata fixture retains its separate synthetic static-byte scope.

`TestInstalledSourceInputsRetainGenuineNetworkAuthority` exercises the new command's
bound Source credential projection against two genuine State-owned TLS servers,
signed Epoch bytes and a live clock-observation file. Epoch acquisition alone must
refuse runtime authority. A real compiled `network accept-profile` consumer commits
the signed profile under the same retained participant root before an independent
reopen observes authority. A later automatic wave accepts a signed successor from
both original servers and must refuse reuse of the old profile. All infrastructure
has one fixture controller; declaration labels establish no independent families.
The credential projection's callback isolates that mechanism and supplies no
Installation lifetime. This proves neither a completion exchange nor accepting
installed startup, Execution effects, Service readiness or privacy qualification.

The installed Stream qualification activation and Execution seam use
`stream_worker_installed` on Linux amd64. The [worker lifecycle profile](../../tests/qualification/worker-lifecycle/README.md)
specifies the real manager prerequisite, original test entry points and artifact pins.
The normal installed compile gate builds both Stream test binaries. Ordinary
Execution and its Text installation profile select only the Text worker.

`make execution-lifecycle-check` selects `TestInstalledExecutionLifecycle`
under the shared fixed-worker profile driver, including its original
selected-snapshot Publisher operation and sole Text protocol reader. Its
ordinary Reader case checks the original invocation, immutable local context,
one-use Connection claim and original-caller cancellation through physical
descendant join. Setup-only invocations must refuse Reader authority. The
driver requires the exact ordinary Reader subcase to have executed and passed;
these local operations grant no Service Connection or readiness. Build its test binary
with `document_worker_installed` from `internal/domain/execution/runtime` and
install it at `/usr/lib/ardents/qualification/execution-runtime.test` in the
dedicated manager. The driver requires independent binary/unit digests through
the existing `ARDENTS_TEXT_LIFECYCLE_SHA256` and
`ARDENTS_TEXT_LIFECYCLE_UNIT_SHA256` inputs. Both local surfaces must execute
and pass with genuine installed workers, for joined preparation and a live
single-use operation. Retirement must interrupt the operation before waiting
for its join; original worker cleanup follows. The snapshot case also obtains
the sealed original Administration-context identity from its qualified operation.
Job retirement must deny operation effects while that context remains retained;
joined Job cleanup cannot close its context-completion signal. The original
generation's joined close must complete it. Detached operations and a foreign
operation refuse. These checks identify lifetime ownership, not replay acceptance.
A joined-borrower error control
and attachment-loss cases on both surfaces must execute. Loss interrupts the
operation, withholds completion until its join, preserves the failed result and
permits a fresh preparation only after successful original physical cleanup.
The joined-borrower error control requires synchronous denial of both live
local surfaces, retained first failure
and refusal of late completed-current provenance. Compilation establishes no
runtime result. This profile does not establish accepting Installation startup, live
Service work, the escape/network/recovery matrices or whole-host qualification.

`TestCleanupCollectedUnitQueryCannotReloadItsName` exercises the private worker
manager-query mechanism with a collected name's actual empty `ay` shape and
separate original-cgroup observations. Original invocation unavailability must
wait for removal proof and cannot authorize Stop by name. Its typed query and
kernel-observation fixtures establish no installed authority or native join;
genuine native lifecycle and Route profiles remain separate obligations.

The `startup_manager_native` manager mechanism case
`TestInstallationNativeFreshStartupProperties` requires actual fixed Endpoint
and both activation objects on its selected manager. Under the actual service
UID it reads the six fixed service and socket interfaces, then compares original signatures
and stable required values with independent busctl observations. It attests
read-only mechanism behavior, not a running installed Startup. Independent
binary vectors exercise nested lengths, duplicate dictionaries, truncation,
foreign sender, exact integer/byte projection and scalar-only reference refusal.
Its separate registered `make startup-manager-check` requires the independently
pinned root-owned systemd test binary and fresh qualification unit, a non-root
original Endpoint MainPID, both fixed activation objects and the dedicated
Ubuntu24/systemd255/cgroup-v2 manager. It does not add manager prerequisites to
the separate filesystem-only `installation_native` profile.

`make connection-nonce-check` selects `TestInstalledConnectionNonceTCP`
from the pinned tagged command binary. The genuine accepted capsule's CLOSE is
held while the original Rendezvous is physically stopped, then released.
Both roles must refuse authentication, retaining the original Jobs and Source
failure. After Publisher physical retirement, read-only inspection requires the
accepted nonce still retained. Original unused workers cancel/join without a
successful Reader result. An exterior control deleting accepted reservations on
release must fail the nonce oracle. Both Carrier PASS records are mandatory;
its result, join and tls subcases on each Carrier are all mandatory. The
`closed-peer-write` control also requires a real TCP write failure after observed
peer EOF; read errors, deadlines and unrelated joined leaves must refuse its
expected-interruption classification. `ErrDeliveryInterrupted` is accepted only
inside the genuine canceled `DeliveryResultFailure` after successful RESULT,
never as a raw supplied sentinel. These remain failed joined outcomes.
The TLS case holds
the original client's first TLS record read after ClientHello output, then stops
the same actual Rendezvous. Thus JOIN completed but neither authenticated
Attachment is returned; certificates, keys and signers remain genuine.
The RESULT case revokes the original Reader while the accepted capsule's CLOSE
writer is held after the Publisher's decoded successful RESULT. No authenticated
Attachment is returned. Publisher's independent Job remains live; its unused
authentication wait is canceled separately. Original Publisher and worker
cleanup receipts must prove join and retain any physical interruption in Close.
Receiving Close likewise retains its original error on repeated calls. Only
the deliberately induced cancellation, closed connection, EOF or exact write
reset causes are expected; unrelated joined error leaves still fail the test.
This is a component scenario, not acceptance of two installed Endpoints.

`make connection-withdrawal-check` selects `TestInstalledConnectionWithdrawalTCP`
from the pinned tagged command binary. Genuine initial Publisher bytes provide
a positive oracle before actual Publication Withdraw. Original Publication
physical borrowers must join while both original Jobs remain live; subsequent
Publisher bytes and stream acquisition refuse. Reader must refuse without
authenticated EOF, new bytes or caller-buffer mutation, retaining its logical
failure and independently clean physical join. Root and both Carrier PASS
records are required under the unchanged driver bound. This component does not
qualify remote instantaneous revocation of already delivered bytes or two hosts.

`make connection-refresh-check` selects `TestInstalledConnectionRefreshTCP`
from the independently pinned tagged command binary. After genuine initial Service
authentication, the original Publisher refreshes its accepting Publication.
Independent Store lookup and verification require an accepted Descriptor with the
same Publication digest, profile and Target, revision advanced by one and a new
slot and recipient key. The original Connection then loses its actual Rendezvous
after response bytes arrive and recovers the same request with its original
workers and previously issued finite rights. Exact snapshot bytes, clean terminal
outcomes and original physical joins remain required. The separate profile keeps
the driver's 1500-poll bound and requires the root and both Carrier PASS records;
its accepted and pending-ack subcases on each Carrier are all required. The
pending-ack case holds the actual Store response after its signed record is
written. A genuine Route capsule addressed to the new recipient must return
SubmissionRefusal status1 while both original Streams remain live; only releasing
the actual ACK permits refresh and subsequent recovery. A causal exterior
control admitting the pending pair before ACK must fail this refusal oracle.
This does not establish two installed Endpoint acceptance.

`make connection-request-recovery-check` selects
`TestInstalledConnectionAcceptedRequestRecoveryTCP`. Before starting the
Route, the driver verifies the independent pins for the installed
`ardents-next` and `ardents-custody` executables. The original Endpoint unit
receives the same pins in `ARDENTS_RECOVERY_INSTANCE_SHA256` and
`ARDENTS_RECOVERY_CUSTODY_SHA256`. The commands issue a Credential through a
real no-echo terminal and accept it on the original Instance. The profile interrupts
the live original TCP/TLS Rendezvous at the first response write from the
confined Publisher, after EOF on the unused sending direction. It checks one
fresh JOIN pair against genuine receiving admission, the exact 65,536-byte
file, independent Publisher terminal settlement, and joined original
Reader and Publisher workers within five seconds of the fault. The Rendezvous
releases its Hosting reservations at both joins. Pinned original cgroups and
systemd unit collection are checked independently. This is a single component
episode.

`make connection-stream-check` selects `TestInstalledConnectionStreamTCP`
from the independently pinned tagged command test binary at
`/usr/lib/ardents/qualification/execution-command.test`. Both Carrier cases
retain the original qualified Reader and snapshot Publisher, one authenticated
logical Stream and one Application request. A test observation pauses only
after an actual Stream Read returns the first response bytes, outside owner
barriers. The original receiving Rendezvous is then physically stopped and
reopened with the same duty, durable roots and owners. The response must match
the original snapshot exactly; Source, operation and workers join before the
private result is consumed. The driver requires the exact root, Carrier and
before-request-loss, before-request-terminal-commit-loss,
responder-parent-loss, source-parent-loss,
publisher-source-parent-loss, response-loss, after-request-terminal-loss, caller-observation-loss,
close-observation-loss and both Publisher observation-loss variants' PASS
records under its unchanged bound.
The request-Terminal commit case holds the original Publisher's direct
Responder authority observation after actual TLS body I/O, before that read
returns to the canonical decoder or commits the Terminal. The fixed Text
request sends one Data record then Terminal; only the second complete body is
selected. Architecture checks bind the scheduler's body-read and post-read
source sites so a source move cannot silently change the fault boundary.
The same real Rendezvous is joined and reopened before the observation resumes.
Original worker/result checks still require one exact snapshot and full
Terminal completion. Any original receiving peer-retirement failure remains
the same repeated Close result; unknown or mixed failure leaves still fail.
This supplies no record, synthetic EOF, authority or accepting result.
`make connection-authority-check` exercises both roles and Carriers after
genuine authenticated bytes, with Application Read held at a real completed
Network observation. The fault stops the exact original worker through its
existing non-root unit permission, closes a separate actual local Network State,
or waits for the originally selected safety deadline. Late bytes and EOF refuse,
caller memory stays unchanged, and original physical cleanup remains checked.
Network and time faults must not replace or revoke the Job themselves. These
are qualified component scenarios, not two independently installed Endpoints.

`make connection-control-delivery-check` selects twelve scenarios across
both senders, all three Terminal controls and TCP/TLS. In `before-receive`,
the actual immutable ticket announces its pending Write, the opposite original
reader holds with its matching accepted flag still false, and the coordinator
waits for physical Write completion before retiring the real Rendezvous. Bytes
may already be buffered by TLS; no claim of kernel-level nondelivery follows.
In `after-finish`, the original writer observes its own completed-write flag and
the opposite reader observes its accepted flag before the same physical fault.
Both schedules retain one qualified Application request and joined result.

`make connection-control-received-check` selects twelve separate scenarios:
both senders, all three Terminal controls and TCP/TLS. The original
writer is held after physical Write and before `finishWrite`; the opposite
record reader must independently observe its own accepted generation-one
control fact before the real Rendezvous is retired. That reader alone mutates
the inspected receive flags, and replacement joins it before ledger replacement.
The original qualified workers then complete the same Application request.
This checks peer acceptance before local write completion; it does not prove
a written-but-undelivered cut or full installed qualification.

`make connection-control-check` selects the separate
control-write matrix below. `make connection-reopen-check` separately selects
`TestInstalledConnectionDurableReopenTCP`: after genuine qualified
Text transfer and physical joins, it reopens the same Network, receiving,
Hosting, Descriptor Store and Publication roots. Actually accepted tokens
remain spent, refusal returns a real temporary Hosting reservation, accounting
cannot decrease, the exact Descriptor and Publication generation survive,
and the consumed Instance cannot supply a new Credential. This is orderly
owner reopen, not process-crash or two-manager installed qualification.
The control-write matrix is the
`TestInstalledConnectionControlWritesTCP` profile. It requires every
role, Terminal/receipt/confirmation kind and before-write/after-write case on
TCP/TLS. The receipt cases move here with the same assertions, alongside
the other control kinds; the Stream profile keeps its other cases.
The original 12-case control matrix plus its independent-progress regression
use a twenty-minute test timeout and
`RuntimeMaxSec=1260s` in its pinned qualification unit. Its driver allows 12600
polls at 100ms intervals, matching that runtime rather than the short lifecycle
profile's 1500 polls. This includes race-instrumented execution; individual
scenario and protocol deadlines remain unchanged.
The control write cases select the serialized writer's own immutable
generation-1 control ticket during its existing direct Source or Responder observation.
The scheduler pauses before TLS Write or after actual Write before the writer's
ledger commit, and never reads concurrently updated receipt flags. Data ACK
interleaving cannot select a different record. Replacement joins that writer
before changing its ticket owner; source-site guards bind both write boundaries.
The independent-progress case holds the original initiator Terminal writer,
delays that Reader's genuine Data ACK observation by 1200 milliseconds, and
waits for its next physical input after ACK commit before losing the actual
Rendezvous. Thus the peers retain different authenticated progress anchors.
Recovery must complete the same request while enforcing each original local
cutoff and the unchanged sealed capsule/JOIN deadline. The driver requires this
additional PASS; source-site guards also bind its record-commit and next-input
observations. It supplies neither a record nor an accepting authority.
These cases do not establish every receipt/confirmation delivery boundary.
The Stream before-request-loss case loses the original Attachment before the Text request; response-loss
loses it after genuine response bytes have reached the original Reader.
The Responder-parent case stops both real role-3 Interior candidate receivers
after initial Service authentication and reopens the same duties with their
original receiving roots and owners. The selected original physical parent
must join before a fresh generation serves the same logical Text request.
This scenario independently signs and issues a finite second set of four
role-3 Forward tokens before startup, within the unchanged Publisher allocation
cap; no grant or token is replenished after failure.
The Source-parent case adds two genuinely signed role-1 Interior members and
real receivers before startup. Original exclusion sets leave two eligible
Interior candidates for each role: Publisher and Reader keep disjoint pairs
while both still select two Entry candidates normally. Stopping both Reader
Interior receivers therefore loses its actual selected Source without retiring
Publisher. A finite second Source-token set is signed and issued beforehand;
the same logical request must finish after old physical join and new opening.
The Publisher Source-parent variant stops its separate pair instead. Its original
Publication and logical Connection remain retained while the old Source and its
dependent Responder join. Fresh generations use the same selected legs and
finite Stock issued before startup, including the additional Source and Responder
tokens; no loss permits issuance allowance enlargement or a replacement Job.
The separate caller-observation case first reads genuine authenticated bytes,
then delays return of an actual successful Network observation for that
Reader's Application Read. Test-only stack observation selects the synchronous
Read rather than an unrelated background actor; it supplies no authority or
result. While that observation is withheld, an ordinary empty Write must still
enter the same Stream's original local gate without emitting bytes. Canceling
the original Reader must cancel the logical Stream
without waiting for that observation. Its later return must expose no new
bytes or successful outcome; concurrent and repeated Close retain the same
joined cancellation result. This direct Stream refusal case does not claim a
completed Text Job or a complete authority-loss matrix.
The Close variant retires only the Connection while the same original Reader
Job remains live. A late Read must still expose no bytes; cleanup cannot revoke
or complete that Job. The fixture subsequently cancels the unused worker's own
original caller and requires its genuine physical join.
Publisher variants delay its own original Source's genuine observation instead,
using the same local-gate and late-byte oracle. Caller loss and Connection Close
remain separate; its original qualified Publisher worker and private Publication
resources must physically join without a manufactured Application completion.
An interrupted record actor may return after logical cancellation but before
the lifetime watcher obtains Stream state. That later return cannot replace the
original cancellation cause. The exact actor results and actual lower physical
cleanup failures remain retained independently, including late write failures.
This component does not
establish the complete replay/Terminal/authority matrix or two independently
installed Endpoint managers.

`make execution-route-check` selects `TestInstalledExecutionRouteTCP`
from the tagged `internal/domain/endpoint` test binary installed at
`/usr/lib/ardents/qualification/execution-command.test`
and requires `service-authentication` on each selected Carrier. The separate
`service-setup-handoff` control cancels Publisher's individual setup caller after
both genuine authentications, crosses the original capsule setup cutoffs, then
performs the actual Text exchange and original physical joins. Reader's setup
caller has already been canceled by its successful authentication return. The
control preserves the original Work Safety deadline; the authority profile's
earlier deadline and the stream profile's parent-loss controls remain separate
refusal evidence.
The installed Reader and Publisher console scenarios invoke the same
`session.RunExecutionHolder` entry point as the CLI adapter, with typed
execution plans inside the pinned non-root MainPID. The independent compiled
Command refusal scenario exercises the CLI entry point.
The authentication component
uses the genuinely qualified original snapshot Publisher and ordinary Reader,
command Publication composition, synced Descriptor Store, independently
verified signed destination, finite Stock, original Source/Responder JOIN and
coalesced exact-Instance Service TLS authentication. It opens no Application
stream before genuine recovery composition. After authentication it explicitly
cancels the unused Reader, requires retained cancellation and refuses successful
Text completion; independent physical cleanup must still join without error.
Its single installed manager does
not establish two separately installed Endpoints, authenticated replacement,
text-byte exchange, Terminal completion or complete Service acceptance.

The same independently
pinned unit/binary inputs and original non-root Endpoint MainPID prerequisites
apply, with private temporary roots and loopback TCP/UDP. Publication ACK
subcases on TCP/TLS also invoke the production holder
composition under a genuine selected-snapshot operation. An authority-observation
gate holds all receiving observers after the actual public record changes;
the genuine Store and transport still produce the eventual ACK. Independent
physical record verification requires an unacknowledged initial pair to refuse
Link, and the old current to retain Link while replacement waits. Matching
actual Store bytes and joined exchange are required after release. These Link
observations do not prove capsule selection, worker/Network-loss refusal or
elapsed refresh/overlap timing. The profile requires both initial and replacement
subcases explicitly.
The `publication/delivery` case requires independent Source permission and
Stock, an actual verified Store Descriptor and HPKE capsule, and the original
qualified console Publisher on TCP/TLS. Its `accepted/concurrent` child
submits identical sealed bytes concurrently using separate actual role channels,
tokens and request nonces; exactly one matching RESULT/CLOSE succeeds and the
other receives the exact joined refusal. Its `replay` child submits identical sealed
bytes and requires only the exact typed refusal, with strict physical cleanup.
Its `retained-replay` child waits for the original capsule's actual eight-second
deadline, then submits a freshly sealed valid capsule with the same delivery
nonce. The exact refusal must survive original delivery-user retirement.
An external causal control removes only accepted-history commitment: initial
delivery and immediate replay still pass, while the later valid replay accepts
and must fail the maintained assertion. This is not full registration-expiry+60s
or worker-loss history qualification. Four finite Control rights remain within
the original two bounded bootstrap batches; no per-operation allowance grows.
The separate required `publication-delivery-close` case first acknowledges
current and predecessor through actual Store exchanges. Its `retained-replay`
child holds receiving CLOSE after the real Publisher RESULT until the original
capsule deadline, then uses the current recipient for a freshly valid same-nonce
refusal and distinct-nonce success. Original emitted-successful-RESULT failure,
interrupted child and all physical causes remain visible through owning
withdrawal and repeated Close. Peer EOF requires Transport's original read
evidence; raw, local or foreign/mixed failures cannot pass that classification.
The failed and replay Sources have separate genuine User permissions, each
bounded to its original [4,4,0] allocation and two bootstrap batches. Failed
Source cleanup stays failed after join; no Stock refund or original-caller
renewal supplies the replay oracle. Removing only accepted-history commitment
must make the same-nonce delivery accept and fail this assertion. This case
does not establish full registration-expiry+60s or worker-loss history.
The signed fixture includes a separate Rendezvous duty and issues four later
admitted Forward rights for Responder peers without expanding Bootstrap.
These required scenarios do not establish a native pass by compilation, Service
TLS, JOIN, Application bytes or the complete replay/loss/timing matrix.
The separate `publication-withdraw-ack` case first obtains a genuine current
pair, then withdraws while replacement Store output is held. Withdrawal must
join original Publisher borrowers and deny Link before the receiving gate is
released; the late flight refuses and cannot restore Link. The independent
Store retains its actual signed replacement record despite lost readiness.
Both original current/initial and pending/replacement subcases are mandatory
on each Carrier. The cancellation-order regression previously retained EOF
from the pending Registration's idle reader; current WITHDRAW and both Prefix
closes stayed clean. No failed physical output is converted to success.
The separate `publication-caller-ack` case cancels the original Publication
construction caller while the replacement response is held. It requires Link
refusal before release and after the failed flight joins, unchanged actual Store
proof, physically joined original workers and stable repeated Close. Cleanup
of the local Invocation must retain the deliberately canceled outcome; every error leaf must be exactly
`context.Canceled`. EOF, physical errors and mixed trees fail. The Invocation
must refuse completed-current provenance. Both phases on TCP/TLS remain
mandatory; this supplies no worker-loss, Network-loss or capsule-delivery proof.
After actual caller cancellation, a remote receiving fixture may retain a peer
write failure. Its repeated Close must return that exact original failed result;
the fixture records only that result, rejects unrelated or mixed causes and
does not relax the local Invocation's cancellation-only cleanup requirement.

The `publication-worker-ack` case stops the exact original Publisher worker
through the real manager while caller and Network remain live. Its held response
cannot restore Link. Invocation's read-only `CleanupResult` becomes available
only after original operation, callbacks and descendants join; full Close retains
the worker-use failure separately and denies completed-current provenance.
Its initial `accepted-history` subcase completes genuine incoming RESULT/CLOSE
before worker loss. After original Publisher, opening users and worker join,
`retained-history` observes that private accepted nonce. A live context retains
it; a failed original terminal cleanup also retains it. Successful context
retirement remains the only erasure boundary. Read-only private observation
after writer join supplies no new runtime authority or successful substitute.

`make publication-timing-check` separately selects
`TestInstalledPublicationElapsedTCP` in a disposable Ubuntu guest. Set the
guest's UTC before starting the fixed artifact, then let its clock run through
the fifteen-minute test deadline and 920-second unit bound. TCP/TLS must execute
delayed initial ACK, automatic creation+300s refresh and bounded overlap
subcases. Original finite Stock and Registration bounds remain unchanged.
The [profile owner](../../tests/qualification/publication-timing/README.md)
defines independent timing brackets, real capsule success/refusal controls,
exact retry, required evidence and physical join. It changes no ordinary
execution-route limit and establishes no full Service or privacy qualification.

The `publication-network-ack` case commits a genuinely signed conflicting
profile under the same authenticated Epoch after actual Store persistence.
Original caller stays live; genuine State refusal denies Link before and after
the held exchange joins. Both phases on TCP/TLS are required. Receiving
uses a separate genuine State root which independently verifies the same signed
Epoch/profile and stays current after Publisher conflict and exchange join.
A shared-State causal control fails that observation on TCP/TLS. Signing
and clock infrastructure still have one fixture controller. The held-record
oracle does not prove successful late ACK decoding at Source after authority loss.
Deliberate loss retains failed Network/peer outcomes through repeated Close.
Only actual observed State causes and native peer categories are recognized;
raw EOF, foreign or mixed unknown failures cannot pass by matching a message.

The required `publication-decoded-network-ack` case separately pauses Source's
genuine post-decode currentness observation through test-only call-stack
scheduling. Its actual successful Store RESULT precedes Publisher-only signed
conflict; no cached observation is supplied. Independent receiving State remains
current. The original failed exchange must retain `DescriptorAcknowledgedFailure`
with its cause, deny Link and physically join; initial and replacement phases on
TCP/TLS are required. This proves late processing of a decoded ACK, not
successful decoding of an ACK first arriving after Network loss.
Disabling only the original successful-RESULT provenance makes the replacement
oracle fail on TCP/TLS while the other native cases remain passing.

Retained TLS reads preserve their exact result while privately observing EOF on
the original completed TLS channel before local physical Close. Channel uses that
observation only for diagnostic peer retirement after its original dedicated and
orderly-role EOF decisions. No failure becomes clean completion or joined cleanup.
Real TLS peer/local-close controls and a plain pipe control verify the boundary;
disabling only that observation makes the real peer control fail. This is not
Service authentication or whole-host qualification.

The production live
holder must obtain genuine signed permission, bootstrap real stock, retire
bootstrap, spend through fresh admitted Prefix/issuer channels on TCP/TLS,
join physical owners and reopen Hosting without retained reservations. It
also stops the independently observed sole original reader while a spent Prefix
remains open. TCP/TLS must interrupt and join the holder without console
EOF or caller cancellation as the trigger; no later issuer operation may occur.
An additional worker-loss-io case on each Carrier delays the genuine ordinary
signed RESULT after real admission/spend and signing, then stops the original
reader. The holder must refuse completed output, join all borrowers and return
reservations; the ordinary issue and admission still occurred. The fixture
supplies no successful authority or tokens and joins its input/output actor.
The clock-loss-io case independently joins the clock observation updater and
retires its file while the genuine signed RESULT is held. The holder must refuse
that RESULT while its caller is still live; only then does fixture cancellation
retire the remaining local console and worker. Independently reopened State
must refuse specifically because clock confidence is unavailable. The separate
caller-loss-io case cancels the original production caller while RESULT is held.
Neither case cancels the verification context or resets an operation deadline.
Before stopping fixture listeners, the native scenario observes actual receiving
Hosting reservations and bootstrap returns until the original borrowers have
joined, within that same operation context. Holder-local join alone is not a
remote join receipt. Listener Close must not introduce a second local interruption
into the peer-loss control; all retained terminal-error assertions still apply.
After physical receiver join, every original receiving owner closes and reopens
its actual durable root. Each previously accepted token must still verify under
current signed authority and refuse specifically as already spent, with the
new real Hosting reservation returned exactly once. These checks run in all ten
cases, including late signed RESULT after worker, clock or caller loss; expiry or unavailable
authority cannot stand in for the replay refusal.
The deliberate-loss cases retain a failed receiving terminal result when the
actual Carrier reports exact peer retirement during physical output; repeated
Close must return that same result after Done. Every cause must have the native
peer-retirement classification, and unrelated or local failures remain test
failures. Positive joined retirement still requires a clean result. A retained
negative-case physical error is never reported as clean receiving shutdown.
Exact joined, worker-loss, worker-loss-io, clock-loss-io and caller-loss-io
identities on each Carrier are mandatory driver checks.
This establishes no accepting Installation startup, Service bytes or privacy claim.

The genuine issuer lost-RESULT/holder-reopen test deliberately cancels after
actual signing. It observes receiving reservations under the original Route
deadline before fixture Listener Close, requires Done and the identical repeated
Close result, and retains a failed terminal result only when every physical cause
has the adapter's exact peer-retirement classification. Its durable issuer retry,
unchanged histories and refusal to reconstruct holder authority remain required.
A selected BYTES write interrupted by that cancellation is failed physical
retirement, not clean receiving shutdown; local and unrelated failures still fail.

The same execution-route profile requires its `publication` case on each Carrier.
Production holder composition imports the selected snapshot into an original
qualified Administration worker, obtains genuine Publisher permission and Stock,
registers the actual Introduction channel and publishes its signed Descriptor to
the real receiving Store. Pending and withdrawn Links refuse. Exact retry,
explicit replacement with independent slot/key, third-recipient refusal,
physical worker/receiver join, independent Store reopen and consumed Instance
restart are mandatory assertions. External fixture Authority approval and blind
issuance provide signed public inputs, never a successful operation or ACK.
This case does not exercise private capsule/Connection acceptance or the real
300-second refresh and 60-second overlap timing boundary. Compilation alone
does not establish its native result.

`make execution-recovery-check` selects the separately pinned runtime binary's
Root `TestInstalledExecutionEndpointDeath` controller outside the Endpoint
unit. Its independently pinned temporary unit selects only the non-root
held-workers actor. Both local surfaces retain genuine qualified operations
and independently observed hostile parent/child/grandchild trees. Root matches
original manager tuples, kernel event/proc descriptors and the Endpoint pidfd,
then sends SIGKILL to that original MainPID. No Endpoint Go cleanup or Root
worker Stop may supply completion. Original Endpoint and worker scopes and
all pinned processes must disappear, with the exact failed signal/9 outcome
retained. Explicit fresh start repeats this proof with different Endpoint,
worker, local generation and Job commitments. Exact initial/restart controller
PASS receipts are required; the killed actor cannot pass. The ordinary worker's
absent hostile descendants fail the environment control. This is local physical
lifetime evidence, not logical Service recovery, installed product acceptance,
power-loss or whole-host qualification. The [profile owner](../../tests/qualification/execution-recovery/README.md)
retains its artifact, privilege and environment requirements.

Ardents separates deterministic Module checks, local process behavior,
artifact profiles, and explicitly selected qualifications. A historical result
is evidence about its exact candidate; it is not an entrypoint for current
code.

## Disposable development stand lifecycle

New local component, preparation and installed controllers must use one stable
native staging root, `/var/lib/ardents-development-work`, under the existing
shared exclusive development lock. Components allocate its fresh `active` child;
preparation and installed cases allocate their original `cases/<case>` path and
one separate active reservation shared with the component lane. A retained active
slot blocks another allocation; a new case name, retry or source identity must
not allocate another stand beside it. Historical controllers
and their qualified source/receipt bytes remain immutable and are not templates
for allocating new per-run Docker bind roots.

`scripts/node/run-filesystem-component.py` implements this lifecycle for the
existing isolated Go filesystem-component lane. Invoke it with Python3.12
`-I -S`, an external evidence directory and `intentN`, inside
`run-development.py exclusive`. It consumes that directory's original
`intentN-work.sh` and `sourceN.sha256`; the script uses
`/testtmp/active/tmp` for native temporary files. Source and evidence are read-only
stable mounts; the one native staging mount is `/testtmp`. The existing shared
compiler-cache volume and all profile/test/source checks remain required.
Docker Desktop may retain that permanent integration bind after `--rm`; it does
not retain a separately mounted root for every completed case.

The controller joins its exact container, checks process descriptors/maps,
mount namespaces, retained container configuration and loaded unit references,
preserves and verifies discovery files outside Git, then removes only those
known files and empty original directories. A failed test, changed original,
unknown leftover or unavailable join/reference check retains the occupied slot
and an explicit result. No recursive deletion or automatic recovery is allowed.
The caller must still run the shared compiler-cache retention after the attempt;
maintenance results do not replace the test result.

Preparation and installed controllers call `scripts/node/reserve-native-stand.py`
with the original external evidence directory and `preparationN` or `installedN`
inside the same exclusive invocation, before copying rootfs/source/artifacts.
This uses the component controller's actual `native_stand.py` lifecycle; a
reservation remains occupied after the command returns and across process exits.
The returned case path is original from birth, rather than a renamed or extracted
earlier stand. It supplies no installed permission. Raw native state and histories
remain on that original path after completion. Releasing its separate active
reservation requires complete original process/manager/child join proof and a
checked private archive and manifest preserving bytes, ownership, access,
timestamps, links and extended attributes, plus fresh reference checks and exact
duplicate-binary disposition. A finalized case is retained history, not another
active stand or a root available for adoption.
Archived native numbers describe the original observation; extraction cannot
recreate original inode/lease authority or authorize recovery. Unknown state,
active references and all Windows QA histories stay protected. A directory name,
inactive unit, process exit or old passing receipt is insufficient disposition.
Missing lifecycle preparation blocks a new campaign; it is not a passing skip.
The component controller supplies no installed admission or bootstrap acceptance.

Qualification preparation captures its complete explicit immutable input map
once with `scripts/node/prepare-native-inputs.py INPUT_MAP_JSON INPUT_MAP_SHA256
EXTERNAL_DESTINATION`, using root Python3.12 `-I -S` inside the same exclusive
wrapper. `qa_archive.preserve_inputs` physically restores every body and its
access/owner/time/xattrs, rechecks unchanged originals and synchronizes the
content-addressed archive before publishing its verification receipt. Hardlinked
or indirect immutable input paths refuse. This one private input pack supplies
the shared bodies for subsequent case archives; large binary copies must not
be recompressed into a new complete payload archive for every case.
The archive, manifest, verification and disposition paths also require successful
directory synchronization, including newly created destination directories and
their parent entries. Unsupported or failed synchronization is a refusal before
duplicate deletion or active-slot release, not a skipped durability check.

After a genuine original controller finishes, the qualified recipe invokes
`scripts/node/finalize-native-stand.py EXTERNAL_EVIDENCE CASE TERMINAL_JSON
TERMINAL_SHA256`. The closed `ardents-native-case-terminal-v1` record contains
`schema`, `case`, `reservation_sha256`, `test_exit`, `original_scope_joined`,
`original_resources_joined`, pinned `controller` and `result` path/SHA pairs,
the complete `immutable_inputs` path/SHA map, `input_closure` directory and
verification-receipt SHA, and exact `disposable_binary_paths`. Its original
in-case `ardents-native-case-result-v1` binds that same case, reservation and
controller SHA, actual exit and original joins. A new qualified controller must
derive those fields from its actual owner/manager/child completion checks;
neither file presence nor this QA schema can create a missing domain join.
Installed execution still requires its separately accepted exact bootstrap
receipt before the controller runs.

A nonzero original test result remains a failed result. If both original physical
join facts are proved and the independently pinned result matches its exact exit,
the finalizer may archive that failed case and retire only its declared verified
duplicate binaries. The complete original result and exit remain in the archive;
qualification for QA disposition grants no product acceptance or retry. Unknown
join, exit mismatch, active references or incomplete archival keep the reservation.
A later case requires a fresh reservation; the original failed root is never
adopted, reset or reused.

The finalizer independently matches the original reservation, result, current
input bodies/native metadata and restored immutable pack. It archives the full
case through `qa_archive.preserve`, including native provenance and state, and
physically verifies restoration before calling `qa_duplicates.execute`. Only
declared regular, independently born ELF copies with an exact
retained immutable input keeper may be unlinked, including small auxiliary binaries.
Unknown ELF files,
foreign/linked paths, missing keepers, changed inputs, unknown joins or active
references retain the slot. For a multi-root maintenance disposition, all
keepers are checked before and after the batch; each root freshly checks the
keepers for its actual unlink targets. A two-root native fixture observes real
SHA reads for each matching keeper at all three boundaries. Input pack and case archives remain private evidence;
they grant no installation, runtime or extracted-inode authority.

After exact disposition, all other entries remain unchanged except the
immediate parent directory's expected unlink metadata; the original metadata
remains archived. State, histories, links and QA files stay at their original
case paths. Only after durable archive/disposition proof does the finalizer
record `case-history/<case>.json` and release the active reservation. The allocator
checks the case/history bijection, original native identities, referenced proof
hashes and fresh physical references before another allocation. Unknown or
orphan cases never become idle by choosing another name. It creates no per-case
Docker mount or compiler cache and performs no global deletion or process stop.

After a native environment changes its device numbering, finalized QA history
may acquire separate current evidence custody with
`python3 -I -S scripts/node/reobserve-native-history.py EXTERNAL_EVIDENCE`, under
the same exclusive development wrapper. This is an explicit read-only acquisition
over finalized case trees, with new root-only observations outside those trees;
it never rewrites original reservations, terminal results, native numbers,
archives or case-history records. Active or unknown cases cannot use this path.
The observer verifies original full QA and input payload commitments, the exact
original joined terminal and disposable-binary set, disposition, complete retained
entry set, every remaining byte, inode, link, access, owner, timestamp and xattr.
Only the device number may differ; the already recorded unlink parents retain
their original narrow size/mtime/ctime exception during acquisition. The new
snapshot captures those parents' actual complete metadata too. A separate
immutable per-case requirement prevents a missing snapshot or a later boot
from selecting the earlier directory-only check, even if the old device number
recurs. Snapshots are named by case, kernel boot and observer-source hash;
an observer upgrade acquires a fresh successor while preserving all earlier
snapshots and requirements. Subsequent
allocation rechecks this exact current snapshot and its original archive
commitments, current kernel boot, original history hash and observer bytes.
Unknown entries, changed evidence or stale observations refuse allocation.
This supplies current custody of forensic evidence, never original runtime inode
continuity, an active lease, join, recovery, fixture qualification, bootstrap
acceptance or retry. A previous fixture whose native stand identity changed
must be freshly built and qualified; its old identity cannot be rebound through
this observation. New installed execution requires its own completed receipt
and separate Product Owner acceptance as usual.

`scripts/node/check-qa-retention.py EXTERNAL_EVIDENCE` checks this tooling on a
fresh private fixture under root Python3.12 `-I -S` and the existing exclusive
wrapper. Before case allocation it checks real STORED/DEFLATE reads and refuses
BZIP2, LZMA, Zstandard, unknown methods and encryption from literal ZIP headers;
a failure-only decompressor sentinel proves refusal precedes decoding. All
archive/disposition readers use that same closed payload-method check.
The fixture runs actual auxiliary controllers, sequential case finalization,
shared-pack reuse, retained state/native identities/hardlinks/symlinks/xattrs,
component/case exclusion and causal unknown-join, failed-exit, held-reader,
foreign-path, corrupted archive/proof and unavailable-directory-sync refusals. Two actual nonzero
controller exits retain their exact results and state through verified archival,
reject forged zero exits and unknown joins, and require a fresh next-case reservation. Expected failure QA is
archived before the exact disposable fixture teardown. These are tooling
fixtures, without a product installation, accepted bootstrap or installed
Forwarding recovery qualification.

## Qualification evidence

A Qualification Evidence Bundle is an immutable, content-addressed record for
one exact candidate and its declared conditions. It retains precommitted
inputs, complete raw observations, invalidations, and deterministic verdict
outputs so the result can be recomputed. A selected log excerpt or ordinary
test report is insufficient. Public retention and change-impact requirements
remain NET-14AJ and NET-14AK in the
[requirements registry](../product/functional-map.md#accepted-requirements-registry).
An internal audit uses the separate [audit method](deep-audit.md) and cannot
substitute for independent review.

## Integration profiles

[Quality](../../.github/workflows/quality.yml) runs on pull requests and manual
dispatch. The required `go` status checks selection and every expected job.
A failed selector, unknown profile or missing required result blocks delivery.
The [selector](../../scripts/quality.py) uses both sides of renames. The most
demanding changed path determines the profile.

| Profile | Scope | Required checks |
| --- | --- | --- |
| `docs` | Root README, AGENTS, CONTRIBUTING and CONTEXT, Markdown under docs, scripts and GitHub issue templates | Whitespace, new empty documents, unclosed fences and newly broken local inline links including Markdown headings |
| `tools` | `scripts/dev.py` and its command test, standctl client, host and sync test, with optional docs | Documentation checks plus the corresponding command and repository architecture tests or standctl's local sync suite, both when applicable |
| `full` | Product, builds, dependencies, CI, check selection, unregistered files, deletions, file type or mode changes and empty comparisons | Documentation checks, profile tests, affected groups and qualification scripts as selected, full core and four race groups, Windows and macOS portable checks |

Open the run summary for the profile and required results. For a failed
group, open its individual job to identify the failing step. A cancelled
job with no steps supplies no test result. On an unchanged candidate and
base, use **Re-run failed jobs** after diagnosing a runner failure. A test
failure still needs investigation. Keep the failed attempt as evidence.

The full profile runs two independent Ubuntu jobs on separate runners.
`static` runs `make check-core-static` (build, analyzers and ordinary unit
tests). `runtime` runs `make check-core-runtime` (focused race checks,
clocked units, process tests and Linux packaging checks in order). Both
must succeed. Local `make check-core` still runs both in sequence. The four
race shards and portable jobs remain separate.

Run `python3 -I scripts/test_quality.py` to exercise selection and the final
status decision. Preview a committed diff with
`python3 -I scripts/quality.py "$(git rev-parse origin/dev)"`. Markdown checks
compare tracked trees, including incoming links from unchanged documents.
They cover ordinary inline paths and ATX headings. Remote URLs and rendered
Markdown are outside this check.

On a PR the base is the integration commit's first parent. Verify its second
parent against the submitted head. For a direct fast-forward dispatch
`quality` on the candidate before updating `dev`. Verify the logged base matches
remote `dev` and the successful run matches the exact candidate. Recheck both
refs immediately before delivery. A divergent branch requires a fresh candidate.
Dispatch on `dev` itself runs the full baseline. For a direct update without
Actions, keep the existing fallback of running `make check` on the exact
candidate and verifying the applicable focused checks. Always confirm the
integrated revision and tree. A different tree requires a new gate.

## Ordinary checks

The Endpoint's in-process `roleNetworkFixture` declares accepted State,
qualified workers, placement and owner use as component models. Up to sixteen
Node lifetimes share one test process and the runner's cgroup with independent
workers and compilation processes; that cgroup cannot attest an isolated Node's
resident memory. The existing Node `ResourceMeasure` seam supplies the same
bounded owner-use model as the separate role-observation component. Actual
Custody, Admission, TLS/Route operations and durable Hosting traffic/reservations
remain real. These tests establish no native placement, pressure or owner-use
qualification. Native profiles retain real measurements, including refusal when
a process disappears during a sample; runtime guards and limits are unchanged.

`TestSourceInspectionNative*` in `network/duty` and `network/state` belongs to
the root-controlled `network-signing-linux` profile. Duty uses real participation
history and leases to verify that unjoined Node producers and missing history
refuse, Source exposure remains intact, and held readers and physical Close
finish before the lease returns. State uses independently signed history and
an original held clock read to verify cancellation, synchronous denial and
joined completion. The tests exercise the production Source inspection; they
do not establish installed retirement, replacement or recovery qualification.

`TestIntroductionRepairRootsNative` in `network/state` is a separate owner
selection in the same root-controlled `network-signing-linux` profile:
`go test -race -tags network_signing_native ./internal/domain/network/state -run '^TestIntroductionRepairRootsNative' -count=1 -timeout=3m`
(also run by `make network-signing-check`). It binds the real root-owned
`/var/lib/ardents/roles/introduction` parent chain and validates the complete
ordered writable-root set the `node introduction repair-retained` command
supplies (network, participation, spend, hosting, introduction), which already
contains the State and local-role roots. The positive command-shape path must
proceed; a duplicate root and a nested root pair must each refuse while every
root remains individually valid (0700, euid/egid-owned, root-owned no-world-write
ancestors, pairwise disjoint). This pins the E1-1 regression where the adapter
re-appended the State/local-role roots and refused every invocation before any
lease open. It is a bounded root-check regression, not installed recovery
qualification: a full Introduction repair platform gate mirroring
`join_platform_native`'s repair leg against a real failed unit and per-unit
cgroup quiescence remains separate Linux/systemd evidence.

The root-controlled `network-signing-linux` profile runs the live Hosting budget tests
for retained reservations after restart, corrupt and pending history refusal,
fresh Sample refusal on uncertain storage, exclusive lease and cross-process
reservation termination. These controls exercise the actual Budget owner; they
do not claim the retired inspection's numeric-principal read-only observation or
installed replacement/recovery qualification.

The root-controlled `network-signing-linux` profile also executes the active Spending
retained-opening tests. They use actual persisted spend and an exclusive lease
to check missing, damaged or foreign history refuses without initialization or
repair, failed opens return their lease, an empty retained header grants no fresh
root fact, and a committed token cannot be spent again. They do not claim the
retired read-only inspection's numeric-principal or installed-recovery proof.

`TestReceivingHeldForeignWorkDeniesBeforeJoin` and
`TestReceivingOriginalAttemptCancellationAndRefill` hold Receiving's original
authority/reservation boundaries across Close, cancellation and concurrent
admission. Genuine token verification and retained spend reopening distinguish
pre-spend refusal from irreversible post-spend burn. They check late cleanup
causes, no late Grant, original refill deadlines and exactly-once reservation
transfer. Their supplied authority facts and reservation callbacks qualify only
the Receiving boundary. They run in the ordinary deterministic profile on
Windows and Linux, with race checks for the concurrent paths.
`TestReceivingCloseDuringVerificationDeniesReservation` separately holds the
actual VerificationGate after the original observation's committed time-floor
advance. Close must seal admission before that gate is released; the continued
attempt must reserve and spend nothing and publish no Grant. This is a local
effect-admission oracle, distinct from holding a neighboring owner callback.

Linux `TestNetworkReceivingHeldForeignWorkRetainsOriginalCustody` in the existing
`cmd/ardents-next` deterministic owner instead uses signed Network State, actual
tokens and genuine Hosting reservations. Accept/Refill each hold observation or
reservation across original cancellation/Close. A separately held refusal
release proves that capacity and the spend lease remain retained until physical
callback join, including its late failure. Original spend bytes and predecessor
capacity remain unchanged. Linux is required by these actual durable owners;
the scenario starts no installed role and grants no bootstrap, installed,
availability or EOF-repair qualification. Existing signed successor/post-spend
and joined socket-work tests retain their separate coverage.

Installation's staging, selection, Unix completion and staged-recovery filesystem
scenarios, including generation-file birth refusal cases, run independently in
parallel with distinct temporary installation roots, writer leases, original
journals, sockets and file descriptors. Their
scenario-local subcase scheduling is retained; no shared manager/account effects
are made parallel. They use one actual initial generation staging per case to isolate the sealed
provenance reader, without unrelated predecessor/fixed-resource setup. A separate
positive checks the complete original birth inventory; all nine foreign/missing
record cases perform their stated mutations. They neither mutate a shared
manager/account nor substitute native authority. Pure reload configuration matching consumes detached typed
request/selection fixtures and performs no durable setup; separate provenance
and reopen probes retain actual filesystem observations. All cases, assertions
and native terminal bounds remain in the selected profile.

Native start-intention checks cover exact durable bytes/private inode, same-inode
resync, cancellation before and after visible journal write, and socket mutation
after journal I/O. Terminal recovery checks exact optional intent/socket binding,
foreign schema/digests/noncanonical bytes and hardlinks, retaining historical
no-intention compatibility. These filesystem probes establish no manager Start,
accepting invocation or delivered ACK.

Original replacement-group prefix and conflict subcases also run independently
in parallel. Each constructs its own physical preimages, journal directory and
retained record group; no manager or account effects occur. The prefix counts,
mutations, resync checks, original-byte assertions and native timeout are retained.

Writing-generation prefix, invalid-prefix and staged-journal refusal subcases
also run independently in parallel. Each creates and retains its own candidate,
journal, lease, selection inode and original descriptors before its stated mutation.
Their reader fixture stages one real generation; the previous selection is a
detached expected byte image, without unrelated predecessor installation or
archival. It supplies no inspected predecessor, Release proof or manager fact.
Production successor staging and original predecessor custody have separate
checks. They share no live state or manager/account effects; complete inventories,
exact birth checks, refusal cases and the selected native deadline remain unchanged.

The genuine issuer exclusive-work, signed-State-loss and receiver-cancellation
scenarios in `internal/domain/node/receive/issuer_control_linux_test.go` and receiving
Registration in `route_registration_linux_test.go` run in parallel.
Each constructs its own authenticated State, Admission/Hosting histories, holder
and reserved listeners; they share no live authority, roots or transport. Their
subcases remain sequential within each scenario, with unchanged operation bounds,
join assertions and the command package's five-minute terminal timeout. This
schedule avoids adding their independent complete matrices serially to that
package's elapsed time; it neither filters checks nor qualifies installed work.

Issuer transport scenarios in `internal/domain/node/receive/issuer_control_linux_test.go`
and `route_process_linux_test.go` start with genuine permission but no offline
token stock. Actual holder commands obtain two bootstrap batches, refuse a third,
join bootstrap and establish fresh admitted channels before ordinary issuance on
TCP/TLS. Compiled receiving processes retain genuine new Network,
Admission and Hosting roots; their joined termination and zero outstanding
Hosting reservations are asserted. Linux is required by those durable owners,
not by bootstrap, selection rules, role framing or issuer exchange mechanics.
Portable `route/issuer` tests reject malformed operations before issuing and
contradictory envelope/payload outcomes and padding. Its shared Exchange and
Serve are used by the maintained Prefix and Receiver; generic role presentation
does not own the purpose-specific issuer protocol.
Prefix refusal tests check original cancellation before any authority or Stock
effect through both ordinary and typed BootstrapPrefix lifetimes: a refused
request leaves parent readiness intact, and Close joins physical work and
returns capacity. Done reports readiness retirement, not a physical join.
Native Stock tests use genuine blind issuance with explicitly supplied
authority facts to isolate final lifetime and post-verification observation loss.
They do not establish Network authenticity. A causal guard-removal trial must
fail these controls; retained failures are evidence, not passing skips.

`TestRouteIssuerSignedOutputBlocksPhysicalTLSUntilCancellation` uses genuine
signed Network, permission Stock, issuing Admission and Hosting with real role
TLS over an unbuffered pipe. The peer leaves RESULT unread after actual signing;
original cancellation must join that blocked write with both its physical timeout
and cancellation cause, while Hosting remains held until physical cleanup.
Independent Stock signature verification under the canceled completion guard
refuses deposit. This is an inner TLS output control, not a complete outer
TCP/TLS or QUIC operation or successful network Stock delivery. The genuine
TCP/TLS holder and receiver scenarios establish the maintained consumers.

`TestRouteSingleBootstrapIssuerJoinsTCP` isolates one genuine issuance
followed immediately by bootstrap retirement. It reuses the same genuine roots
and receiving owners as the full holder sequence, asserts one issuer operation
without private receiving Admission, joins every receiver and checks all three
bootstrap reservations return. No ordinary prefix or additional batch is needed
for its late-CREDIT failure oracle. The scenario has no timing delay or tolerated
physical write failure; a green setup or verified Stock result alone cannot pass
its retirement assertions.

Portable channel retirement controls send canonical lower EOF/CLOSE over a
pipe and gate real CREDIT completion. They distinguish clean peer termination
from raw closure, refusal, original cancellation and a missing terminal; EOF
alone cannot pass. A deliberate removal of the peer-terminal wait must fail
those controls. Shortening the actual lane horizon also interrupts an already
partially emitted CREDIT within that bound and retains its physical failure.
These mechanical tests grant no successful TLS, Network or Admission authority;
the genuine holder and compiled consumers above supply that integrated evidence.

`TestReadCreditRetirementPreservesConsumedBytesOnlyForCleanPeer` holds an actual
sibling frame in physical output while a consumed byte queues CREDIT. Exact
peer CLOSE(0) cancels that unstarted credit without turning the consumed byte
into a read failure; CLOSE(1) still refuses. Independent accounting charges
the incoming CLOSE and no canceled CREDIT. The sibling stays usable. This
portable framing control grants no TLS or Admission authority, and existing
started-write controls still require every physical CREDIT failure to survive.

`TestRoutePendingBootstrapLimitLeavesOrdinaryChildUsableOnSameCarrier` runs
over authenticated TCP/TLS and QUIC. After outer ACCEPT the client sends
lane-zero kind 17, verifies its exact echo and charges both frames (40 bytes)
to Carrier setup before the first OPEN. The exchange grants no credit.
Four pending restricted children hold genuine Hosting reservations. One
presents a genuine token without a paid window and must be refused before
receiving Admission. The test checks peer lane termination and local TLS
shutdown EOF. An ordinary sibling on the same Carrier negotiates its own
funded Forwarding window and presents a distinct token. The test checks exactly
one Admission call, then verifies all reservation returns after joined cleanup.
`TestBootstrapDutyAndAdjacencyRetainClaimsUntilJoin` separately checks refusal
of a fifth restricted child. The mixed Carrier test provisions stock offline.
Network stock acquisition remains the separate permission-only holder/compiled
issuer scenario above.

- `make route-check` runs only the new Network, Admission, Hosting,
  Publication, Connection, Reachability, Enrollment, Release, Installation and Route
  plus Execution local rules, installed preparation and physical mechanisms
  owners, with Linux race execution. The Node E2E step runs the compiled
  Prefix, receiving and JOIN scenarios over both selected Carriers and checks
  the UDP-only QUIC listener before startup effects.
  Packages execute sequentially because genuine Hosting measurements count
  whole interfaces: concurrent packages would spend one another's loopback
  headroom between Observe and Reserve. All package tests, internal concurrency
  and the unchanged five-minute package bound remain mandatory.
  Focused architecture checks enforce isolation and registered profiles.
  Connection includes its genuine initial recipient binding and isolated v3
  transcript/send/recovery/Terminal mechanisms. Their inclusion does not supply
  missing Service TLS, authenticated stream or installed acceptance.
  Missing Linux, counters, loopback, race compiler or durable filesystem
  prerequisites invalidate the profile. Repository quick/full gates are
  separate and remain required before integration. The bounded behavior and
  evidence limits belong to the [new Route owner](../technical/successor-route-prefix.md).

`TestNestedCloseParentRetirementBeforeOutput` queues a lower CLOSE or holds its
selected observation before physical output, then retires the original parent.
Nested cleanup must preserve the parent's original failure without inventing
a physical write failure, new output or debit. The same portable oracle runs
on Windows and Linux. `TestNestedCloseStartedPhysicalClosedErrorRetained`
requires the equal native closed-connection error from a partially written CLOSE
to retain its exact lower physical owner. These are framing controls; actual
Descriptor State/caller retirement uses genuine command composition on both
selected Carriers.

- `make unit` runs the local subset of the deterministic package inventory.
  `make clocked-unit` runs the packages listed in
  `tests/profiles/clocked-unit-packages.txt`, including the retained Linux
  Endpoint setup, in a disposable environment with managed guest time. Both
  targets give each package 15 minutes. Exceeding that bound fails with the Go
  runtime's goroutine dump.
- `make e2e` runs the process package inventory in a disposable environment
  through the same guest clock runner.
  After the Source command cutover, retained old Endpoint/Node client regressions
  use genuine old State/Source owners over independently prepared fixture roots,
  with actual TLS serving and joined Close. They import no new runtime and do not
  execute a replacement old Source command. Their results establish those client
  boundaries, not canonical Source process/Guard/installation qualification.
  The compiled retired selector has separate pre-effect plan/diagnostic refusal
  coverage; installed Source has its separately admitted native profile.
  `network/source` also exercises a finite one-contact inspection over actual
  mTLS, wrong server pin, original caller cancellation and unchanged two-source
  acquisition refusal. Canonical Control tests invoke that real inspection using
  generated credentials and original native files, then refuse a non-private
  client key before another contact. These transport/command controls provide
  no installed invocation or State authority. TCP Close controls retain an
  injected late failure only after actual native closure, separately from peer
  TLS reset and successful original cancellation; State guard-removal checks
  retain the original root through joined cleanup.
  Canonical Control's `network_signing_native` tests named
  `TestSourcePreparationNative*` are a separate offline root-controlled profile, not
  ordinary root unit execution or installed Source qualification. Build the
  canonical Control with the standard command flags and its test binary with
  `-race -tags network_signing_native`. The outer controller retains the shared
  development lock, complete source manifest, original binaries and their hashes.
  Supply `ARDENTS_INFRASTRUCTURE_RELEASE_PROGRAM` and its `_SHA256` plus a root-owned
  0700 protected `TMPDIR` under protected direct ancestors, then execute the test
  binary with `-test.run '^TestSourcePreparationNative' -test.count=1
  -test.timeout=3m`. Require all five discovered tests: exact descriptor/inventory
  bytes through the actual pinned command; original input cancellation/physical
  failure and no output adoption; and original output substitution/hardlink/extra
  file/sync refusal; and the fixed initial Source Release purpose with real fresh
  keys through the canonical Source-specific key producer, an independent PKCS8/
  public-key/receipt comparison, actual canonical CLI, coherent new-Release verification and original key
  failure retention. The latter additionally requires independently pinned
  `ARDENTS_SOURCE_NEXT_PROGRAM` / `_SHA256`: after the #604 stage 1.6 signing
  cutover the signed program is the static `ardents-next` binary and the template
  comes from `internal/host/systemd/infrastructure.service.in`. The signer refuses a substituted
  Control ELF before signing. Missing root, filesystem, command pin or test is invalid
  environment. The unsigned byte fixtures authenticate no Release and start no
  Source. `network-signing-compile-check` cross-compiles this separate Control
  binary as well as the existing provisioning owners; compilation supplies no
  native execution result.
  The fifth case runs actual canonical key birth, public-flag plan preparation and separately prepared/hash-bound
  Record/Epoch signing, then invokes genuine State acceptance in an OS child with
  numeric UID/GID199 and no supplementary groups. It requires a separate
  root-owned 0755 native fixture parent in
  `ARDENTS_SOURCE_STATE_FIXTURE_PARENT`; no private-key directory is made readable
  to that child. Prepared State replay refuses and participation remains absent.
  This numeric-UID fixture is not an installed Source account/unit or Startup /
  Guard/serving qualification. Secret native readback copies are explicitly
  retired after checking, and actual original file descriptors remain retained
  through all key users and physical Close.
  The former sixth install-input case is retired with `source prepare-install-inputs`
  (#604 stage 1.6, ADR-0125); the platform-led Source lifecycle owns installed
  input preparation.
- `make quick-check` runs the unit inventory, including architecture and
  formatting checks, plus vet, the four named command builds, module tidiness,
  the canonical artifact representation proof and `quic-go-source-test`, the
  unit tests of the dependency source `third_party/quic-go` (ADR-0136). The
  architecture suite proves that the source equals the published module with the
  retained patch. `make format-check` remains
  available as a focused architecture and formatting check.
  On Linux, run ordinary `unit`, `quick-check` and `check` as an unprivileged
  user: caller-owned enrollment and chmod-denial controls require that identity.
  Root is an invalid environment for those rows. Root-only Installation profiles
  run separately under their explicit selectors; they do not replace this gate.
- On Linux x86-64, `make headless-check` builds the exact Network command
  inventory, checks the enrollment-v6 artifact, runs bounded Endpoint
  enrollment and Service ceremony process
  evidence, then rebuilds and tests the headless command candidate in a
  fresh temporary tree containing no Browser/Application implementation.
  The selected native harness supplies Source-acquisition and Node-role
  evidence. It also proves that canonical command bytes are unchanged when
  the same owned source is represented as a Git repository or as a VCS-free
  extraction.
- `make check` runs unit, process, race, command build, formatting,
  Staticcheck, and vulnerability checks. On Linux it also runs the Ubuntu
  package installation check. The standalone target runs the strict serial
  race suite after the core checks. Full CI runs the same core checks and the
  four disjoint portions of the race inventory on separate Ubuntu runners.
  Each portion keeps serial execution, shuffle, race instrumentation and the
  timeout. All portions and the core job must pass on the same revision. The
  shard containing diagnostic command tests installs their Go parsers.
  Staticcheck, vulnerability and dead-code analyzers run in the core job.
  The Make jobs restore the Go caches in the paths they actually use.
  Full CI runs core and race gates in parallel with `-short` omitted,
  covering the entire unit inventory and its fuzz seeds. The
  `scripts/select-pr-checks.go` full-gate matrix removes selected unit groups
  already covered by those required gates. Selection compares the actual merge
  candidate with its first parent and verifies the second parent is the PR head,
  so later base changes do not select unrelated upstream work. It retains
  process and unlisted packages, race-instrumented process tests and independently
  bounded special scenarios. Direct selector execution still runs all selected
  groups.
  Declaration selection and transitive race requirements reach a monotone closure
  independently of package visitation order, including already selected consumers.
  Package and dependency loading errors fail selection before a matrix is
  published. A deleted Go package without a current owner selects the repository
  architecture check; changed surviving consumers retain their narrow checks.
  Independent selected jobs all finish and report their failures. Follow the
  [integration profiles](#integration-profiles) for the exact candidate.
  Protected `main` requires an up-to-date PR and its `go` status for all users.
  Verify that protection before relying on the PR gate. Merging the checked
  tree does not start another run.
- `make staticcheck` also runs `standalone-staticcheck`: each maintained ignored
  Go entrypoint in `scripts/` is analyzed separately with `GOOS=linux`,
  `GOARCH=amd64` and `CGO_ENABLED=0`. The select-pr entrypoint uses its two
  source files together. This cross-analysis can run on a Windows host and
  does not execute or qualify Linux release operations.
- Focused Linux race checks retain raw command, stdout, stderr, and exit status
  outside Git. They may compose existing owner tests for a bounded lifecycle
  fact, but do not turn that composition into an end-to-end qualification.

The process profile runs the maintained Endpoint and Service suites. The
[Node native profiles](../../scripts/node/README.md) run the actual Node
commands and check their role, scope, resource admission and joined cleanup.

The full Ubuntu CI job has a 60-minute orchestration budget for the sequential
complete gate, including cold compiler caches and the race suite. The Go test
timeouts and required checks remain unchanged; cancellation is an incomplete
gate, never a passing result.

The duplicate legacy Endpoint installer and its root-only component tests are
retired. The active `ardents-next` command owns Enrollment and Release
verification. Remaining native installation components
retain their explicitly selected root profile and do not inherit qualification
from the retired package.
The selected prerequisite test fails under a non-root UID; an ordinary
unprivileged run cannot supply Root filesystem evidence. In Docker explicitly
select `--user 0` and the profile environment variable rather than inferring
privilege from the image name. Enrollment's caller-owned package test retains
its separate unprivileged profile. Root filesystem checks do not qualify a
system manager, cgroup containment or an admitted installed Ubuntu journey.
The completion-channel component also requires writable `/run` and permission
to spawn a child with kernel UID/GID 65534 and cleared supplementary groups.
The child connects through the Root-owned directory and socket, while actual
kernel permission refusals prevent private-intent reads and directory writes.
Unavailable credential-switch privileges fail this selected profile. This is
local Unix credential/access evidence, not systemd namespace qualification.

The two-Node lifecycle process test retains TCP port reservations throughout
State and plan preparation. It releases each reservation immediately before its
Source or Node starts, while other addresses remain owned. This prevents its
own ephemeral allocator from assigning a Node address to a Source. The ordinary
child bind still has a release-to-bind gap in which an external process could
claim that address; bind failures remain failures without a retry or waiver.
These reservations do not qualify installed networking or systemd/cgroup use.

- The retained text Publisher setup keeps its real 4-by-64 authenticated
  loopback composition in the ordinary Linux profile. Its race counterpart
  checks the same 256 workload bindings, retained identities, concurrent Reader
  ownership, and ready barrier at an in-memory stream seam; race-detector
  slowdown is not a wall-clock throughput verdict for the loopback fixture.
- Its serial race inventory gives each package an explicit 15-minute terminal
  timeout. This keeps the race-instrumented Linux Endpoint's cryptographic
  fixtures inside the checked profile without inheriting Go's shorter default;
  exceeding the bound remains a failure with the runtime's goroutine dump.
- `make heapdump-capture` and `make heapdump-role-map` read existing
  receipt-bound files through the `tests/diagnostics/heapdump` harness. For a receipt
  bound to a retired source revision, give `ARDENTS_HEAPDUMP_SOURCE_ROOT` the
  absolute directory of an independently retained source archive. The verifiers
  still compare every recorded source digest and keep the report formats tied
  to the original capture. These reports are point-in-time observations.
- `make fuzz` mutation-fuzzes the selected State target for a bounded
  30 seconds. State owns canonical Epoch/Node Record framing and checks
  successful parser digest/key/raw invariants. The command fails if the named
  target is absent or fails, and does not claim coverage of every untrusted
  grammar. The deterministic architecture profile independently
  checks the selected inventory, its declarations, the Make entry point, and
  the exact mutation commands. It does not mutation-fuzz under an ordinary
  deterministic profile.

Ordinary checks do not build or run Docker and never install tools implicitly.
`make check` also verifies pinned tool versions and the dead-code inventory.
Its vulnerability check uses the [Go vulnerability database](https://go.dev/doc/security/vuln/)
and requires network access unless the needed data is already cached. On Linux,
it additionally runs the stream-network fixture command test and `package-e2e`,
which uses root to exercise `dpkg` and `setpriv`; missing privilege invalidates
that selected profile. Since the per-user Portable Endpoint cutover (#617 S3.5)
the deb profile proves the package payload shape and that install/upgrade/
remove/purge retain user state outside package ownership, and that the retired
`enroll-installed` route refuses before effects; it no longer exercises Portable
re-enrollment. Dedicated
Rendezvous qualifications have their own targets and prerequisites. Local
setup and hook installation belong in [CONTRIBUTING.md](../../CONTRIBUTING.md#local-setup).

## Dependency security evidence

The [dependency acceptance rule](dependencies.md#maintenance-and-vulnerability-acceptance)
covers current and future components and their continued support.
`make vuln` currently runs `govulncheck ./...` for the selected environment;
it does not by itself cover every target, tests, build tool or delivered
artifact. State exactly which of those were inspected. Review source and
test closures for the applicable `GOOS`, `GOARCH`, `CGO_ENABLED`, build tags
and Go version; use `-test` when assessing test dependencies. Inspect the exact
built artifact and its package/tool/environment inventory when qualifying
delivery. Cross-target source analysis does not execute that target's tests
or qualify its artifacts.

Record the full finding classification, including imported-package and
module-only findings, and the dated non-applicability evidence required by the
register. The pinned scanner's
[official documentation](https://pkg.go.dev/golang.org/x/vuln@v1.1.4/cmd/govulncheck)
(accessed 2026-09-07) describes build-specific coverage and limitations around
reflection, `unsafe` and binary call information. Structured output modes can
return success despite findings, so exit status alone is not a verdict for
such reports. Source checks, exact-artifact inspection, primary advisory review
and the relevant behavior tests provide complementary evidence; none proves
the absence of unknown vulnerabilities or continued upstream maintenance.
Required `make check` gates remain binding.

The successor [privacy/anonymity map](privacy-anonymity-map.md#verification-and-test-environment-map)
defines additional evidence obligations for a selected new scheme. These are
design and qualification requirements; no new execution profile or automated
anonymity verdict exists merely because the map names them.

The selected installed protected Endpoint and its context, token-journal, protected
publication and read component tests compile on Linux. Run those behavior
checks in the existing Linux deterministic/race profiles; a Windows unit pass
does not execute or qualify them. Windows retains the pre-existing Endpoint
journey and an explicit unsupported protected Application command refusal. Shared State,
Custody, Node and protocol consumers keep their own platform contracts. The
[measured Linux Endpoint test cost](https://github.com/dianabuilds/ardents-network/blob/4764ae1c567e93180f3aa643b2544abfdb2a67dc/docs/development/endpoint-test-cost.md) records one
development baseline and the deliberate workload and Permission-hour waits;
it does not change this checked profile. The Endpoint-originating Route
bootstrap/prefix client and its stream, credit,
JOIN and network-issuance tests also execute in the Linux profiles. The
Endpoint role-network fixture names its selected Carrier, resolution, Publisher,
and JOIN roles explicitly; it substitutes accepted State and worker qualification
while starting the actual Node runtimes, Custody allocation, token stock,
Route forwarding, and role TLS. Its reserved-window variant is used only when
the child observation process inherits a Permission hour selected by its parent.
On a failed test, the fixture reports the last 16 bounded state events per
Node after their cleanup attempts. Periodic resource samples cannot displace
the transition history; the retained fields are time, kind, state, Carrier,
and reason, without resource samples or assignment material.
Receiving Node checks that do not require that client remain on both platforms. Codec
round trips, private-capsule cryptography and network tests that construct
Endpoint operations execute with the Linux client. Shared outer-handshake
admission and receiving-listener address/certificate fixtures remain separately
available to the platform-independent Node tests.
The Linux Node deterministic/race checks run actual TCP/TLS forwarding
open success, refusal, cancellation, and concurrent same-key one-HELLO cases.
The Linux parent-reader regression holds one downstream HELLO, then proves a
distinct selected TCP child and lane-zero control progress; its pending CLOSE
variant observes the first carrier close before accepting that result. Route
queue bound and Node Stop/invalidation tests remain separate owner evidence,
not one end-to-end lifecycle qualification.
Portable session checks retain blocked-HELLO/ready-unrelated progress and
independent waiter/creator cancellation ownership.
### QUIC return-path reply-budget evidence

The Product Owner's 2026-10-15 methodology decision for
`ARDENTS-QUIC-2026-09-21-RETURN-PATH-REPLY-BUDGET` permits composite evidence;
active native/OOB attack reproduction is not the sole admissible method.
This changes the proof method, not the RFC 9000 per-unvalidated-address bound,
the selected TCP/TLS plus QUIC Carrier set or the dependency acceptance rule.
The [finding disposition](dependencies.md#existing-quic-finding-return-path-reply-budget)
still requires a supported fix or enforceable reviewed non-applicability for
all affected admitted uses. The method itself supplies neither.

For a fixing candidate, retain and review all of the following:

- The actual supported upstream correction and exact maintained source,
  module, toolchain, configuration, build and canonical artifact identities.
  Establish that the built Ardents actually includes the reviewed correction;
  release notes or a similar patch title alone are insufficient.
- Deterministic causal regressions of the real dependency component at its
  actual send-admission boundary, using the independent RFC 9000 oracle and
  a control distinguishing original and corrected behavior. Cover cumulative
  per-address allowance before output and validation transitions. A separate
  behavioral model, copied implementation or first-party counter is no substitute.
- The session test of the retained correction,
  `TestReturnPathBudget` in `internal/domain/route/transport/quic`, runs in the
  required profile: the production shared listener and client configuration
  behind a user-space NAT that rebinds the client. Withheld replies model a
  spoofed victim. The oracle counts UDP payload bytes on the wire against the
  RFC 9000 bound, and the client's own trace supplies the one frame-level fact,
  when it answered path validation. A 32-byte packet yields at most 96 bytes,
  a 404-byte packet permits the 1200-byte expanded probe, an idle keep-alive
  PING yields at most 75 bytes, and no datagram reaches 1200 bytes before the
  PATH_RESPONSE. The experiment of R-172 keeps the discriminating control
  against the unpatched official releases, which answer with 1200 bytes.
- A complete caller table with source/build identity, server/client role,
  TLS/ALPN, configuration, socket/backend and supported platform. Group only
  callers whose relevant behavior is demonstrably equivalent. Prove the common
  mechanism once per equivalent group, retain controls detecting a divergent
  listener, and cover each distinct path separately. Retained predecessor and
  new isolated Route consumers have separate closure; no migration bridge or
  automatic predecessor repair follows from their inventory.
- Closure over actual output accounting, including padding, retransmission,
  segmentation, backend fallback and other send paths. Explain why these paths
  preserve the reviewed component's admitted byte count and destination. An
  unexplained backend or bypass remains unresolved; a source-only assumption
  or successful ordinary handshake cannot supply its missing proof.
- Ordinary source-matched native checks of genuine authority, Receiving/Hosting,
  original process/producer/TLS custody, real TCP/TLS and Service consumers,
  finite bounds, cancellation, late work and joined physical resource return.
  Preserve role-specific authority/spend/lifetime checks and affected race
  coverage even when a shared transport mechanism is proved once.

For non-applicability, retain the dependency owner's complete enforceable-boundary
argument and real causal regression instead of assuming an upstream repair.
Every admitted caller/platform/backend still requires explicit coverage.
Preserve failures, historical observations and exact supersession of any earlier
method. Label inspection, component execution, ordinary native integration and
direct wire/OOB measurement separately. The composite proof does not claim a
direct native packet measurement; absent measurements stay absent. Changed
dependencies, artifacts, configuration, callers or backend assumptions invalidate
affected receipts. Full required gates, the normal commit hook and scoped verified
delivery remain mandatory; passing this method's prerequisites does not close the
finding. It authorizes no active attack reproduction, host change or privileged
experiment.

## Reachability audit

Receiving Store native tests in `internal/domain/reachability/store` exercise actual
Unix-family/Windows roots and lease/directory sync, independent signed Descriptor
inputs, full retained conflict/capacity/reopen cases and original operation join.
The Store lease mechanism is the shared `linux || darwin` flock adapter
(`store/lease_unix.go`), so the macOS lane executes the same lease code against
real APFS state: contended flock, `SameFile` identity after lock replacement and
the actual rlimit partial-write recovery (`store_lease_unix_test.go`,
`store_write_unix_test.go`).
`store_lifetime_native_test.go` delays only a real publication's foreign
observation: Lookup must progress, Close must deny and retain the original lease
until that observation returns, and pre-effect denied work must leave no floor.
Original root/records/marker/record loss permanently refuses after restoration;
fresh explicit reopen revalidates exact signed bytes. Windows can physically
block retained-object rename with sharing violation, or retained-directory rename
with access denied; the positive control requires original custody and exact
proof to remain healthy. Unix-family hosts perform and detect every actual object
loss.
`store_lease_unix_test.go` separately replaces/restores the actual lock path and
closes the actual original lease descriptor, checking permanent denial and the
same retained physical Close error across concurrent callers. These cases are
component native/race evidence, not command protection, power-loss, full rollback
or installed qualification. Receiver consumes the real custody check at its
existing Descriptor effect/result boundaries; TCP/TLS composition remains
separately required.

`make deadcode` runs `golang.org/x/tools/cmd/deadcode` for the maintained
Windows and Linux production builds, then for their test executables, with the
selected native build tags enabled (`network_signing_native`,
`document_worker_installed`, `installation_native`, `node_process_native`,
`startup_manager_native`, `network_preparation_native`,
`endpoint_platform_native`, `endpoint_launch_native`, `endpoint_pair_native`,
`source_installed_native`, `forwarding_platform_native`, `join_platform_native`,
`descriptor_platform_native`, `heapdumpcapture`). The test pass additionally selects
`stream_worker_installed` on Linux amd64. The analyzer only compiles the
program; it does not execute the native stands. Including the native tags lets
native-tagged test coverage count, so a function exercised only by a native test
is not reported as unreachable. Compile-counted coverage is not executed proof:
a native test keeps code alive in this analysis whether or not a make lane runs
it. Executed proof comes only from the selected make legs below (or an explicit
manual run); the platform-installed gates are compile-checked-only via
`make platform-installed-compile-check` and are executed solely by a manual
root-driver run on an admitted host.

Production results must match
[`tests/profiles/deadcode-allowlist.json`](../../tests/profiles/deadcode-allowlist.json)
exactly: an entry names every retained symbol, its classification, rationale,
owner, and deletion condition. The native-tag test result must match the
registry's reviewed `test_dead` allowlist exactly; the linux-amd64 `test_dead`
allowlist is empty. A function fully-dead under native tags is admitted only as
a reviewed platform-native allowance (for example a Linux-native composition
whose native test executables Windows excludes), never as unreviewed test-only
dead. Prefix, package, or count-based exceptions are not permitted.

For the single S build, Windows excludes the installed Endpoint, Node JOIN
receiver and worker activation. The registry separates those Windows-only
production entries by owner. Portable tests reach the shared pairing and
record-writing mechanisms. The receiving JOIN constructor is exercised by the
Unix Receiver tests, so it also has an exact Windows native-tag test entry.
The Linux native-tag test allowlist remains empty. The common fixture entries
include the managed terminal constructor, the previous JOIN wire forms and
the pairing constructor used by fixtures with their own currentness checks.
`TestInitialCapacityRetainsReturnsUntilJoin` exercises admission, refill and
exactly-once returns on the portable pairing boundary.

Most retained production entries are intentionally unwired closed-alpha
tracers with deterministic behavior evidence, or retired legacy runtime awaiting
the gated cohort removal (#564/#565); this is not a claim that they are a
selected product path. A newly reported symbol fails the gate until its owner
either removes it or reviews it with a concrete retirement condition. An absent
listed symbol also fails the gate, so the registry cannot silently accumulate
stale exemptions. `make check` includes this audit.

Retained Receiving/Spending openings have exactly two Windows production
allowances: the original Node retained Forwarding consumer reaches them on
Linux, while portable history tests cover both platforms. Missing/damaged
history, lease return and fresh-root refusal remain checked behavior; the
allowances grant no Windows native or installed acceptance. Hosting's native
file-birth effect is Linux-only. Forwarding's detached input-plan projection,
first-start snapshot convenience wrapper and native manager identity projections
reside in their native tests; they are not production Interfaces. The analyzer,
Linux production comparison and reviewed native-tag test-result requirements
apply as described above.

Service Connection's portable implementation has exact Windows allowances only
for functions reached by genuine Linux Reader, Publisher and installed command
composition. Linux production remains fully checked against its own inventory;
both platforms' native-tag test analysis must match the reviewed `test_dead`
allowlist (empty for linux-amd64). Independent
Instance proof vectors exercise the same wire verifier used by both initial
response owners, and active streams consume the stream-only record parser.
Physical Source fixture constructors and scalar manager-vector wrappers remain
in test scope. Reader transfer fixtures invoke the maintained retained-completion
contract with immediate release; they provide no Execution or Service authority.

The new Route prefix has a real Linux command caller. Its TCP/TLS
mechanisms and common Carrier behavior tests are portable; actual adapter
execution on Windows does not qualify durable Route roots or an installation.
Portable Route rules and canonical framing retain their portable tests.
The outgoing Issuer frame, its copy reservation and the Stock request copy
have exact Windows production allowances because Windows refuses both holder
openings. Linux reaches them through Endpoint funding. The portable frame
test compares the entire OPERATION against independently constructed bytes.
The Unix Receiver cancellation test sends the same production frame.

The migration also records the
predecessor Network's tested unsigned preparation, local participation and
diagnostic/wait contracts as awaiting their genuine production composition,
with individual retirement conditions. Those entries do not qualify Node or
provisioning integration. The signed-State builder remains test composition.
The uncalled standalone direct-role listener and bootstrap decoder were removed;
the shared receiving listener is the actual Route caller.

The dedicated Initiator closure audit removed the production-dead Entry
admission engine, receiving relay grammar, and direct credential/reachability
OHTTP adapters. The User Route closure oracle additionally requires the
uncalled Open/Attach owner, private reachability exchange, and exclusive relay
and Introduction sender files and declarations to remain absent. It also names
the shared Attachment evidence and current Introduction receiver surfaces that
must remain. Endpoint and Node behavior tests may use bounded test-local
reciprocal fixtures; those fixtures do not restore production reachability.
Shared credential-relay codec leaves and the standalone reachability Relay
remain exactly classified under their current consumers in the deadcode
registry.

The old Node-leg dial, TCP/QUIC client adapters, and client confirmation
entrypoint are absent. The retained reciprocal decoder remains in its exact
reviewed grammar group. Current closed TCP/TLS tests prove exact peer
rejection, cancellation before handshake, caller-owned lifetime after a
completed handshake, and unchanged Carrier profile bounds.

After the old cross-platform Rendezvous listener was removed, the generic
Node command still reached the closed server-side Carrier and admission
closure. ADR-0101 retired unused admission-timeout helpers and moved the
DutyView projection into test scope. ADR-0104 then replaced that getter with
one copied `state.NodeDuty` value. The generic Node command is now retired
(#562). The deadcode registry classifies the predecessor Node functions by
their remaining platform-specific test consumers. Current accepting Node
coverage belongs to the successor role and lifecycle profiles.
Additional shared framing leaves are unreachable only in the Windows
projection and remain in its platform allowance because Linux production
still has retained Route consumers. That allowance does not permit removing
or reconnecting shared mechanics in the one-engine retirement slice.

Node's original Linux Forwarding consumer similarly reaches its portable
producer, path and counter rules. Their exact Windows entries are listed as
native-composition reachability, with behavior tests retained. They grant no
Linux production exception or Windows runtime qualification. Local retirement
notice tests preserve foreign, wrapped physical and cancellation cleanup causes.

The same exact platform classification covers new Installation's portable
assembly, inspection and typed manager rules reached by genuine Linux
platform staging and startup consumers. Windows refuses their
native effects. Their individual Windows entries grant no Linux allowance,
successful installation or runtime qualification; both test projections must
still be empty. The native custody representation is Linux-only, while portable
request and byte rules retain the same sources and behavior controls on both
platforms. Assembly separately refuses complete stored observations without
fresh private Release proofs.

The same platform rule covers the live Publication holder's exact Linux closure:
qualified snapshot operation, private Instance binding, durable generation,
Descriptor production and original REGISTER receipt. Windows retains native
refusal before snapshot file I/O; the command obtains that refusal from Execution's
own Publisher launch method. These entries confer no Linux allowance, and both
test projections must remain empty. The public verifier's newly reached Windows
functions are removed from its older exact platform entry.

The headless command inventory declares the two-command Endpoint and Authority Custody artifact lane;
the text-worker inventory declares its separately owned Application lane under
`tests/profiles/`. Architecture tests check actual transitive dependency
graphs, the explicit [`ownership.json`](ownership.json) registry, exact
qualification/artifact-lane ownership, and every maintained package and suite.

The AAI2 retirement closure receipt has source `go list -deps -json`, profile
`GOOS=linux GOARCH=amd64 CGO_ENABLED=0`, and command `./cmd/ardents-next`. Its scope
is limited to repository-owned production Go files in that one Linux command
dependency closure. The architecture gate rejects the removed
`internal/application/interfacev1/connection` dependency and every exact
`RunParticipant` identifier while requiring the selected AAI4 Connection and
Administration dependencies to remain. A temporary local module with the
forbidden import and symbol proves that the gate fails on their return. This is
not an all-platform, all-command, supply-chain, privacy, or release
qualification.

Canonical command builds use the non-overridable
`-trimpath -buildvcs=false -ldflags=-w` policy. Distributed command artifacts
omit DWARF while retaining symbol tables and Go stack/profile metadata.
Installation still freshly compares every byte of the exact signed artifact;
omitting debug sections reduces that repeated work without changing its
integrity, authority or deadline checks. Source-level debugger use requires a
separately built development artifact; it cannot substitute for the pinned
installed command. The public Make proof builds the two headless artifacts
(`ardents` and `ardents-custody`) from two independent normal
clones, a linked worktree, and two independent VCS-free ownership extractions,
including the Endpoint source dependencies owned by the selected protected text
Connection and Administration Interfaces and text-application without changing
their ownership or the artifact lane,
then requires byte-identical
outputs without implicit `vcs.*` settings. Source revision and builder
provenance remain explicit authenticated release-metadata,
attestation, and receipt inputs; command bytes never infer those facts from the
builder's clone or linked-worktree representation.

## Preliminary Gate A1 regression coverage

The current deterministic and race inventories retain the accepted preliminary
Network authority/lifecycle repairs:

- the alpha-corpus diagnostic cannot accept or create an Endpoint floor, while
  the separately enrolled acceptance command remains the sole floor mutator;
- the enrollment package, Windows behavior tests, and both alpha-bundle scripts
  share the canonical `.exe` control-artifact identity;
- revoked, draining, or closed Connection admission reaches no State, Entry,
  issuer, Route, or Introduction work; pending capability expiry does not end
  active Endpoint work; Connection and Administration budgets are separate;
  and active sessions are canceled, drained only under a permitted finite
  non-extendable bound, and released once;
- Node rejects old-generation Entry and Transit Grant admissions immediately
  after a successor and reports terminal cleanup faults without publishing
  `WITHDRAWN`; and
- concurrent caller and Route Attachment close join one exactly-once cleanup
  and return the same terminal result; and
- Entry close cancels acquisition, joins and terminalizes active attachment
  cleanup before releasing its root, including concurrent and failure cases.

The command tests exercise the retired `accept-alpha-corpus` and
`inspect-alpha-corpus` refusals before effects. These are regression checks
for the repaired candidate, not completion of the formal deep audit or
authorization to begin its later security, concurrency, or wire tracks.

## Current profiles

Compiled process suites follow the operation under test:

| Suite | Process boundary |
| --- | --- |
| `tests/e2e/admissioncli` | Offline Admission and Issuance CLI, independent pins and retained roots |
| `tests/e2e/routeprocess` | Real Route exchanges, causal refusals and retained spend. The independent Forwarding and Node clients check the exact lane-zero kind 17 echo before ADMIT and after ACCEPT before OPEN, respectively. |
| `tests/e2e/nodeinstalled` | Installed Source and Node role lifecycles on the admitted host |
| `tests/e2e/endpointcli` | Compiled Endpoint CLI and distributed bundle |
| `tests/e2e/endpointinstalled` | Installed Endpoint, two managers and Service exchange |

`TestRouteNodeBootstrapRestrictionsAndPendingLimit` opens three authenticated
TCP/TLS Node Carriers. A 49-byte OPEN and an unknown restriction each require
EOF without any response bytes or change to Admission or Hosting. The third
Carrier holds four pending restricted children on lanes 1, 3, 5 and 7.
Only lane 9 receives the capacity refusal. Lane 1 then completes TLS and
must close on private ADMIT without spend. Ordinary lane 11 must still gain
Admission with its own token. Receiver shutdown must release all reservations.

On TCP/TLS and QUIC the paired JOIN cases check both TLS shutdowns for
EOF with no trailing plaintext. TLS CloseWrite expires the underlying write
deadline, so the fixture restores the original absolute deadline for JOIN
CLOSE. Only the paid Connection case verifies both Terminal exchanges and
drained replay before the initiator calls CloseAfterTerminal. Both cases
require successful stream and parent retirement.

`tests/e2e/node` retains the Node command and the standalone Admission cycle
shared by the Hosting integration test. `tests/e2e/endpoint` holds the native
Endpoint driver used by the installed suite and Endpoint owner tests.

`join-process-linux`, invoked by `make node-join-check`, uses three independently
SHA-256-pinned canonical command and `node_process_native` command/resource race
artifacts built from the checked source. The root driver stays outside measured
leaves. Actual Linux systemd/cgroup-v2/proc/PSI, exact JOIN CPU/memory/PID/FD/Go
limits, private durable roots and TCP/TLS are mandatory; missing
prerequisites fail. Exact discovery rejects zero/missing/extra/duplicate tests.
Each declared independent command workload group keeps three minutes and the
separate resource group ninety seconds. No profile raises native limits or
protocol allowances. It covers original duplex/EOF/CLOSE/reopen, mismatched
secret/context/unpaired refusal, undercoverage before spend, original caller/
process/clock loss after real I/O, partial startup, held actual State and
pre/post-spend effects, concurrent copied Close, signed successor/conflict/expiry,
key/producer/process loss and unavailable completion retaining original owners.
Existing Route pair/Receiver tests retain independent canonical bytes, withheld
second RESULT, third/duplicate arrivals, queued/partial I/O and late physical
failure coverage. Native development controls do not establish installed,
capacity, privacy or independent-security qualification.

`introduction-process-linux`, invoked by `make node-introduction-check`, runs
independently pinned canonical Node command and command/resource race binaries
under the original Introduction envelope in the Node owner. The driver remains
outside measured leaves and rejects missing/extra/duplicate or zero discovery.
Actual manager, cgroup-v2/proc/PSI, private durable filesystem and TCP/TLS
are mandatory; absence fails. Process workloads retain three minutes and native
resource controls ninety seconds; declared independent workload groups execute
sequentially under those same bounds. The native matrix includes direct original
caller/Stop and held genuine State observations, signed successor/conflict/expiry,
original process evidence/memory loss, History/lease loss, real pre/post-spend and durable claim-before-ACK holds,
concurrent copied Close, late native failure, partial startup and
bounded unavailable completion with retained producer conflict. The isolated HPKE holder supplies only its
declared bounded transport recipient role, never a qualified Job/Instance or
Service/readiness result. Native and full issue acceptance require their exact
source-matched receipts and all causal/lifecycle controls in the selected issue.


`descriptor-process-linux`, invoked by `make node-descriptor-check`, independently
runs the original Descriptor command under `ardents-descriptor-process-v1`, with
the exact selected sole-process Linux cgroup-v2 envelope in the Node owner.
`scripts/node/run-descriptor-native.sh` stays outside the measured leaves and
requires independently SHA-256-pinned canonical command and command/resource
race binaries built with `node_process_native` from the checked source. Actual
systemd, proc/cgroup/PSI, private durable roots and loopback TCP/UDP are mandatory;
missing prerequisites fail. Its exact discovery rejects zero/missing/extra/
duplicate undispatched tests. Resource workload remains 90s and original process
workload 3m; complete independent workload groups may execute sequentially under
those same bounds. Forwarding retains its exact seven-resource dispatch and
Issuer its separate three; Descriptor-specific tests are never relabeled as
another role's receipts. Selected development evidence is not installed,
capacity, platform, privacy or independent-security qualification.

Descriptor's CPU-pressure control also requires installed `taskset` and manager
support for bounded transient helpers. Three separate helpers run with an eight-
second manager lifetime, 50% CPU each (150% demand on one pinned CPU), 32MiB memory, two tasks and NOFILE64,
DynamicUser, NoNewPrivileges and PrivateTmp; exact own-unit stop and driver join
provide ordinary cleanup. Manager expiry bounds them even if the driver exits.
They remain outside the measured Node leaf; selected Node limits are unchanged.

`TestNativeDescriptorPartialStartupRefusalsBothCarriers` runs the canonical
command against wrong profile, unknown field, nested roots, wrong role or TLS
key, missing Hosting and foreign Store/Receiving inputs. Every refused process
joins before separate fresh startup with corrected declarations. Unaccepted
foreign input bytes remain unchanged, no Receiving spend history is created,
and any acquired participation producer has been released. Only the fixture's
unaccepted foreign files are removed; accepted durable records are never reset.

`TestNativeDescriptorUndercoverageBeforeSpendBothCarriers` supplies genuine
Stock/Prefix/Forwarding transport to the canonical Descriptor command with work
one byte below the required Control coverage. Refusal must leave Receiving
history and Store records unchanged. After original command join a separate
invocation with full coverage uses the same durable roots and performs real
publication and exact lookup. No token refund or accepting weaker path is added.

`TestNativeDescriptorOperationBoundariesBothCarriers` schedules only returns of
genuine State observations on the actual request stack. It observes full native
Hosting reservation before spend, irreversible Receiving journal growth before
Store mutation, and the post-write Store observer after real record/directory
commit. Original caller denial refuses ACK, retains the full Control reservation
and original roots through delayed physical join, then independently reopens the
Store to verify absent pre-mutation proof or the exact committed proof. Signal
files coordinate the test driver; they provide no accepting authority or storage
result. These causal cases do not simulate power loss or qualify crash recovery.
The same original-work controls cover Stop, a genuine signed successor and loss
of original process protection before Receiving spend. A post-commit native Store
loss introduced only after original caller denial must retain caller provenance
plus Reachability failure, keep the reservation until join and preserve the
committed proof after separate validated reopen. Scheduling markers never claim
an accepting observation or synchronous revoke on behalf of Node.

The Linux Reachability owner control
`TestStoreNativePartialWriteRetainsOriginalFailureAndPriorFloor` runs in a
separate child and applies a real kernel file-size limit after a genuine prior
commit. It requires an actual one-byte interrupted stage, permanent original
failure after restoring the limit, retained lease until Close and a separate
validated reopen retaining the exact prior floor. A fresh explicit publication
is separate from revival of the failed owner. This tests partial-write failure,
not a successful Sync or power-loss durability.

`TestStoreProcessCrashAtActualPersistenceBoundaries` is a Linux amd64 owner
control requiring native tracing of its own child, including every original Go
thread. It stops after actual stage Write, stage Sync, Rename or directory Sync
syscall returns, kills that process and joins all traced threads before opening
a new Store. Full recovery must retain the prior proof before Rename or the
exact higher revision after Rename, discard only its validated interrupted stage
and refuse revision rollback. The measured filesystem remains mounted; this
establishes process-crash recovery, not power-loss or hardware durability. A
missing selected tracing prerequisite is a failed environment, never a skip.

`TestNativeDescriptorUnavailableCompletionRetainsOriginalProducerBothCarriers`
occupies the real participation journal during canonical command cancellation.
The bounded unavailable report cannot release the command-owned State or exit
ahead of original cleanup. Failed producer cleanup remains failed after actual
manager/process join; process absence and a separate reopen cannot erase or
adopt the unresolved identity/family conflict. These cases exercise the command
projection separately from retained work/reservation join in the operation cases.

`issuer-process-linux`, invoked by `make node-issuer-check`, independently runs
the actual original Node Issuer under `ardents-issuer-process-v1`. The root driver,
three separately hash-pinned artifacts, actual sole-process native envelope,
missing-prerequisite refusal and race build requirements below also apply.
Its workload requires actual bootstrap, verified Stock, fresh ordinary issuance
and spending newly issued tokens on TCP/TLS. Separate original State
return scheduling controls check held key/quota/result roots and participation
through physical join, late canceled startup and authority/freshness refusal.
The Issuer resource controls exercise actual descriptor loss, Go placement and
resident-memory pressure under the distinct profile. Zero-test discovery fails.
This profile grants no installed, throughput or whole-domain qualification.
The command test artifact runs two mandatory sequential workloads, lifecycle
and issuing operations, each with the same three-minute process timeout; the
resource artifact retains its independent ninety-second timeout. Exact discovery
rejects missing, extra or duplicate command-test names before execution. All
declared cases run once under the identical native envelope. This routing keeps
new operation/partial-write coverage within a separately bounded process; it
does not change any case deadline, retry, native setting or protection threshold.

`forwarding-process-linux`, invoked by `make node-process-check`, is the bounded
new Forwarding development lane. A root driver stays outside every measured
Node cgroup. Each canonical Node process uses its original sole-process leaf,
the fixed process limits in the Node/resource owner and genuine signed-State,
token, participation and Hosting owners. Both selected Carriers are required.
The driver independently pins the ordinary command and the `node_process_native`
Node owner, Node e2e and resource test binaries by SHA-256, rejects missing inputs and zero-test
discovery, and retains physical manager/process completion. Test binaries may be
built with race instrumentation; that evidence must name the actual build.
The Node e2e binary owns partial-startup refusal and unavailable-completion
scenarios for all five roles, and the retained process lifecycle for Forwarding,
Descriptor and JOIN.
Forwarding's resource process requires the exact Forwarding discovery enumerated
in `scripts/node/run-native.sh`. Receiving-role-specific resource controls belong
to their separate original resource processes.
Each profile's resident-memory control runs in its own original process:
the first can leave actual native or Go memory pressure for a following control.
`ARDENTS_NODE_NATIVE_COMMAND`, `ARDENTS_NODE_OWNER_TEST`,
`ARDENTS_NODE_E2E_TEST` and `ARDENTS_NODE_RESOURCE_TEST` name the four absolute external artifact paths for Forwarding;
their corresponding `_SHA256` variables are independent expected digests.
Missing Linux, systemd, cgroup/PSI, privilege, artifact, durable filesystem or
loopback is an invalid environment. This lane establishes no supported Node host,
installed operation, independent controller, capacity or privacy qualification.
The Node owner binary runs the original authority controls of all five roles
and the workload drivers for Descriptor, Introduction, Issuer and JOIN.
Each driver launches its original Node process from the pinned owner binary.
`TestNativeNodeOriginalAuthorityAndJoinBothCarriers` runs the original native
composition on each selected Carrier. A signed QUIC member reaches
`node.ListenForwarding` under the actual native process Guard and serves its
duty like the TCP member; nothing rebinds its signed profile. The producer
root and receiving history behave identically on both Carriers. This tests
the real Node seam on both Carriers; it supplies no installed startup or
bootstrap acceptance.
If the existing Ubuntu24.04 native host lacks Make, its explicit bootstrap is
`make tools-install NODE_NATIVE_HOST_TOOLS_ONLY=1` from the existing Windows
checkout or the exact root Ubuntu host. The dependency owner pins the one
authenticated package; ordinary gates do not install it. Prebuilt artifact
execution requires no second Go installation on that driver host.

`hosting-budget-linux` runs `make hosting-check`: isolated durable Hosting and
test-only Admission/Hosting I/O composition and compiled command lifecycle with race checks on Linux amd64.
It covers shared persisted samples, deadline/cancellation handoff, independent
concurrent owners, join-before-release, genuine token spending and replay refusal. The pinned Go 1.27.5
bookworm image already selected for diagnostics can provide this component
environment with read-only sources and caches outside Git. It requires actual
proc/sys counters, loopback, flock, rename, fsync and a race-capable C compiler;
non-Linux or missing prerequisites fail. This is not provider invoice,
installed Endpoint, network-role or C0 qualification evidence.

[`tests/profiles/profiles.json`](../../tests/profiles/profiles.json) is the
checked registry. Every active profile has one real Make entrypoint and exact
prerequisites. Missing Docker, binaries, privilege, platform, host input, or
artifact is an invalid environment, never a skip or passing result.
The architecture gate checks a declared timeout against that Make target's
recipe and its target dependencies, so another profile's timeout cannot satisfy
the registry entry. For literal local package arguments with a top-level test
filter, it also checks that a test declaration matches on a maintained platform
with the recipe's build tags. Running the profile verifies its host
prerequisites and test outcomes.

The maintained local profiles are:

- `installation-native-linux`, invoked by `make installation-native-check`,
  selects `TestInstallationNative*` under the `installation_native` build tag
  in Endpoint launch, plan and generation and platform cgroup, process and
  systemd. Endpoint Plan checks custody of the original root-owned request,
  including mutation, access, cancellation and origin reobservation. Endpoint
  Generation checks exclusive birth and sealing, original inode and exact bytes,
  inventory and access refusals, snapshots and physical Close. Endpoint launch
  checks root startup refusal before effects. The platform tests exercise cgroup
  and proc imitation refusals, process credentials and cancellation, bounded
  manager-command output, and manager-reference framing and joined I/O.
  The historical profile and test selector names remain; they do not identify
  a current Installation domain. The profile requires a root driver and
  `ARDENTS_INSTALLATION_NATIVE_ROOT` naming an existing direct root:root
  temporary parent with trusted non-writable ancestors outside the repository,
  an executable filesystem, and permission to chroot and drop to UID/GID 65534.
  Missing prerequisites fail. These component tests do not establish a real
  manager replacement, installed startup, confinement or Service qualification.
  Ordinary quick checks cross-compile the tagged tests into the external cache;
- developer, deterministic, process, package-e2e, headless-network, race, and fuzz;
- the former `qualification` aggregate and its `endpoint-portable-ubuntu` /
  `endpoint-replacement-ubuntu` lanes are retired with the per-user Portable
  Endpoint command surface (ADR-0125, #617 S3.5): their process tests drove the
  now-retired enroll/headless/user-unit/replace/rollback routes. The surviving
  `tests/e2e/endpointcli` process regressions cover the read-only `enrollment-check`
  diagnostic through the successor enrollment verifier (byte-identical output
  contract), the retired persisted-input form, and the Ubuntu deb package payload and retention shape
  with the retired `enroll-installed` refusal. The enrollment-pinned
  alpha-control inspection regressions retired with the reader itself
  (ADR-0127, #647); the corpus-intake refusals stay covered by the
  offline provisioning and Release signing tests. Successor platform-led Endpoint
  qualification is a separate selected composition;
- `service-credential-response-linux`;
- the retired two-Endpoint alpha-control runner is no longer a contributor
  route. Its historical receipts remain in their existing evidence locations;
  its last source revision is retained in Git as `6ac9cba0856a7a0b92f2e8a4e11b246625f6716d`;
  current enrolled-bundle and retired-route refusal regressions stay with
  `headless-evidence` and its owned package tests;
- `text-worker-network`, invoked by `make text-worker-network-check`, exercises
  genuine installed `ardents publish`, `ardents link` and `ardents read` against successor
  Reader and Publisher on one installed Endpoint. It requires empty, 64 KiB and
  4 MiB documents and a fresh read after elapsed refresh and predecessor refusal.
  The stream-withdraw case exchanges bytes in both directions, holds the
  automatic registration withdrawal and joins it through fresh Administration.
  Each case obtains the Service Credential through pinned `ardents-next` and
  `ardents-custody` commands. Network provisioning uses the signed fixture.
  `publication-timing` checks the original creation and ACK timing brackets;
  the Instance owner tests retain joined recipient key erasure coverage.
- `text-worker-policy`, the root-driven installed authorization matrix invoked
  by `make text-worker-policy-check`; it does not qualify the complete host.
- `text-worker-lifecycle`, invoked by `make text-worker-lifecycle-check`, selects
  `TestInstalledExecutionRepeatedLaunch`. It requires twelve original qualified
  launches per Text surface, actual cgroup/process join and collection of each
  worker unit. The driver pins the current runtime binary and temporary unit and
  requires all twenty-four exact launch receipts.
- the fixed stream-qualification worker's deterministic scheduled-byte corpus is
  checked locally for all 256 byte values (including NUL and invalid UTF-8), exact
  verification across unequal fragment boundaries, wrong-offset/corrupted-byte
  refusal and a workload-verdict failure after one-byte truncation. This is
  binary-corpus conformance for the pinned laboratory caller, not an installed
  profile result or support for arbitrary Applications.
- `execution-tree`, invoked by `make execution-tree-check`, observes original
  hostile worker descendants and joined cleanup across both local surfaces.
  It requires independent Publisher snapshot progress after victim retirement,
  manager cleanup after original EOF and subsequent unit collection.
- `execution-escape`, invoked by `make execution-escape-check`, runs the separately
  pinned installed P6/P7 escape matrix through the current Execution owner on both
  local surfaces. The fixture records independent host listeners, effective unit
  policy and joined original cleanup.

Profile, target, directory, build-tag, environment-variable, and test names use
domain language. Historical wire, persisted, release, and artifact identities
remain unchanged where their exact bytes are a compatibility obligation.

There is no generic live or soak profile. Selecting VPS, hostile-load, soak,
platform-matrix, release, or Firefox runtime qualification requires a new exact
product claim, environment, fixture, and Product Owner decision.

## Candidate boundaries

The C0 Network candidate is exercised by the deterministic/process/race lanes,
`headless-check`, and the selected Network qualifications. Protected AAI4 byte streams and the separate Administration v1
Interface remain covered at their selected seams. The deleted AAI2 package and
vectors are neither a generic Endpoint workload nor compatibility surface. No
Browser command, Browser implementation, Browser artifact, or Browser
qualification is part of the current candidate.

ADR-0067 retires the completed release-seed and fixed State-genesis ceremony
commands, their deterministic writers, and their separate artifact/process
profile. R-119 through R-121 retain the exact historical result; current test
inventories contain no compatibility exception or hidden replacement route for
those writers.

[ADR-0091](https://github.com/dianabuilds/ardents-network/blob/c58268d72f1eaeae173144e76d32d50986de2a77/docs/archive/adr/0091-retire-uncomposed-legacy-artifacts.md) retired the
`tests/compatibility/browser-endpoint-v4` non-executable source tree that
ADR-0061 had retained pending an explicit supersede or retirement decision.
Completed experiments, the former `reference-c2` fixture, and the retired
compatibility tree are available only from Git history and accepted research
records.

## Historical qualification provenance

Earlier RC candidate verdicts and exact evidence limits are retained in the
[archived testing snapshot](https://github.com/dianabuilds/ardents-network/blob/c58268d72f1eaeae173144e76d32d50986de2a77/docs/archive/development/testing-before-consolidation.md#historical-qualification-provenance).
They are not current profile results and cannot be aggregated into a later C0
claim. Required current profiles and candidate bounds remain in this owner.

## Ownership

Unit and single-Module integration tests live beside their implementation.
They replace real time or external I/O only at the owning seam and do not start
Docker. Cross-process tests live under `tests/e2e/<behavior>/`; they build real
named commands, observe public behavior, create fresh temporary fixtures, and
clean every owned process and file. `cmd/` contains no test files; command
behavior is exercised through the compiled process at its test owner.
Platform-specific implementations stay with their owners rather than in
`cmd/ardents-next`; an architecture check rejects OS- and architecture-specific
file names, build constraints and direct runtime OS/architecture selection
there. Review still checks command bodies for other platform-dependent behavior.

Publication durable success/reopen/failure tests execute on Linux and Windows,
where the native lease and directory-flush adapters exist. Other developer hosts
execute a pre-effect refusal test instead; this does not qualify native storage
or replace those required supported-platform runs. Portable Installation byte
authentication fixtures carry an explicit linux-amd64 target architecture,
independent of the test host; command execution retains actual host checks.
Custody terminal success, interruption and dependent Service Credential process
scenarios likewise execute on Linux and Windows, matching the actual terminal
reader implementations. Other developer hosts check the reader's refusal before
its ready callback or any read, and a compiled Custody process in a real PTY
must refuse without prompting or creating a record. They cannot supply
successful terminal issuance evidence. The supported-platform process scenarios
remain required.

Every maintained Go package belongs to the deterministic inventory. Every
maintained repository file—including source/test, command, build and CI input,
documentation, packaging, profile, qualification, and retained evidence—plus
every qualification and artifact lane matches exactly one ownership rule.
Environment-owned `.codex-*`, `.git`, and editor state are not repository
inputs and are excluded from the walk. Every Go-bearing `tests/e2e` suite root
belongs to exactly one process profile. A new package, file, or suite cannot
enter through a negative filter, wildcard exception, or directory naming
alone.

Non-executable compatibility provenance lives in Git history and accepted
research records, not in the working tree. Compatibility evidence must name
its former observer and deletion/reactivation condition and does not belong to
a maintained package inventory.

## Validity and reruns

Tests must start on demand at any wall-clock time. The current UTC hour,
remaining time in a Permission window and the next UTC hour are never test
prerequisites. Tests of expiry, refill or any calendar transition control time
within the fixture while preserving the same authority, deadlines and evidence
requirements. An installed test must preserve its stated behavior and artifact
identity when its fixture controls time.

For exact-binary profiles, `scripts/test-ubuntu-vm.py` starts one disposable
Ubuntu amd64 guest from a SHA-256-pinned qcow2 image. The prebuilt test
payload contains its original command, compiled test drivers, source snapshot,
checksum manifest and a `run.sh` that verifies the manifest and runs the chosen
profile. QEMU/KVM or QEMU/TCG runs a private overlay with restricted networking.
Cloud-init stages the input and schedules the test driver as a separate guest
systemd unit. The script records the original driver output and exit code on
the serial console, then shuts down the guest and discards its overlay. For example:

```sh
python3 scripts/test-ubuntu-vm.py --image /external/ubuntu.qcow2 \
  --sha256 "$UBUNTU_IMAGE_SHA256" --payload /external/native-test-inputs \
  --utc 2027-01-02T03:05:00Z --log /external/native-test.log
```

The guest begins the driver at the selected time. Pick a new guest for another
clock position. A driver that runs Make targets needs the repository toolchain,
its selected check tools and dependency cache in the guest. Build those
prerequisites before running the isolated payload. Within that guest:

| Checks | Command |
| --- | --- |
| Clocked unit, process and complete inventories | `make clocked-unit`, `make e2e`, `make check`, `make test-race` |
| Route, Admission and Custody | `make route-check`, `make hosting-check`, `make admission-check`, `make issuance-check`, `make custody-check` |
| Pinned native Node processes | `make direct-network-check` and the registered `node-*-check` entry points |
| Installed Endpoint qualification | `make text-worker-network-check`, `make execution-route-check`, the registered `connection-*-check` targets, and `make publication-timing-check` |

`make unit` and `make quick-check` remain local checks. They run the
clock-independent unit packages. The full gate adds `make clocked-unit` and
the process profile, retaining the original package inventory and selectors.

These targets use `scripts/test-guest-clock.py` before a group requiring
hourly permissions. The clock runner accepts the disposable Ubuntu guest
launched above or a GitHub-hosted Linux, macOS or Windows VM. Run cross-host profiles on
guests on the two required physical hosts with their original reachable
transport and manager prerequisites. The local single-guest driver covers
loopback and that guest's manager.

GitHub-hosted Quality runs clock-sensitive groups in its disposable Linux,
macOS and Windows guests. It sets the guest's UTC before each group, preserves the original
selectors and timeouts, and restores the guest time after the group. Platform
prerequisites and ownership stay in the original test drivers. Expiry transitions
within tests use injected clock observations or the `testing/synctest` clock.
The controlled UTC position is a property of the fixture environment.

An environment-dependent run has four possible outcomes: product assertion
failure, harness defect, invalid environment, or nondeterministic/unowned
result. None is green until resolved.

Rerunning is diagnostic evidence and never erases the first failure. There is
no automatic retry, permanent quarantine, skip allowlist, or flake budget. A
timeout must leave enough observed state to distinguish product, harness, and
environment.

## Route mechanism and composition tests

`channel/eof_retirement_test.go` pins a real half-written canonical directional
EOF meeting peer/local CLOSE, continued sibling work, refusal retention,
earlier original timeout and late physical failure. A separate held real
deadline operation proves zero new EOF output after decoded peer CLOSE.
These portable pipe controls supply no successful Network/TLS/Admission facts;
the actual original Node JOIN native workload separately carries duplex bytes,
both EOFs and typed CLOSE through genuine TCP/TLS parents.


Prefix's bounded lifetime-borrow test drives an actual pipe generation through
quiet idle events, original caller cancellation and a held user join. It checks
that live ownership prevents idle retirement and that original readers/resources
remain retained until the user joins, including its terminal failure. Its virtual
clock controls mechanics only; real elapsed 300s refresh and 60s overlap still
require genuine Publication evidence with unchanged clocks.

Receiving Introduction pipe/accounting tests separately check original byte
debits, writer-waiter capacity, retained channel-local nonces and a matching
refusal RESULT/CLOSE with a held physical writer. Original retirement waits for
that writer and preserves its late failure after earlier cancellation. They
provide no durable slot claim, admitted channel, qualified Publisher or successful
recipient authority; genuine TCP/TLS submission remains separate evidence.

Route tests state which guarantee they establish. Mechanism tests control
physical I/O, scheduling or completion; they supply no successful Network,
Admission, Hosting or Service authority. Genuine composition tests call those
new owners through the real command composition and TCP/TLS.
Neither category substitutes for the other.

| Rule owner and causal guarantee | Current tests and execution scope |
|---|---|
| Channel framing lifecycle: queued cancellation preserves siblings, partial output retires its physical owner, original deadlines deny later output, readers/writers join before capacity return | `internal/domain/route/channel/session_lifecycle_test.go`; portable controlled physical I/O. The mechanics move with the channel owner; current location grants no Linux dependency |
| Nested framing retirement: only the exact lower lane's unchanged output witness and clean peer CLOSE can establish an unnecessary unemitted control; partial output and raw EOF retain failure | `internal/domain/route/channel/framing_retirement_test.go`, `credit_retirement_test.go` and dedicated JOIN relay controls. Session and relay use the same portable physical-output mechanism; the nested TLS oracle uses standard TLS with the lower transport authentication configuration, without importing a concrete adapter |
| Scheduler fairness: control alternates with ready data and data proceeds by lane order | `internal/domain/route/channel/frame_schedule_test.go`; portable, independently inspected output order |
| Principal memory: failed memory claims consume no child slot, exact 1024-child ceiling, shared control/child memory and concurrent exactly-once return; stale returns cannot release a replacement | `internal/domain/route/channel/budget_test.go`; portable actual Budget interface, with no successful authority or reservation fixture |
| OPEN: immutable setup/original caller bounds, monotonic IDs and cancelled waiter isolation | `internal/domain/route/channel/open_lane_test.go`; portable framing checks, no receiving authority |
| Parent allowance: complete ADMIT/ACCEPT debits, replacement preserving concurrent usage, causal pre-effect refusal | `internal/domain/route/channel/parent_allowance_test.go`; portable channel checks, no successful spend fixture |
| Parent exchange: original caller refusal, exact wire debits and replacement, capacity refusal before output, concurrent child progress and invalid/missing ACK retirement | `internal/domain/route/channel/parent_exchange_test.go`; portable real pipe and controlled I/O. `prefix/presentation_test.go` separately checks the actual upper presentation composition refuses malformed token length or forbidden purpose before output on Windows and Linux; it supplies no successful authority |
| Dedicated input: prepared refusal starts no reader, accepted bytes survive retirement, raw EOF cannot replace inner CLOSE and peer refusal remains visible | `internal/domain/route/channel/join_input_test.go`; portable framing. Actual paired RESULT-before-data ordering remains with the upper JOIN pair tests |
| CREDIT retirement: queued controls remain unemitted; started controls retain original cleanup bounds, late failures and capacity until join | `internal/domain/route/channel/credit_close_test.go` and `credit_retirement_test.go`; portable actual pipe output and controlled completion, without authority substitutes |
| Dedicated framing termination: local CLOSE still requires the peer's inner CLOSE; incoming CLOSE interrupts payload output and joins its result before release | `internal/domain/route/channel/dedicated_close_test.go` and `peer_close_writer_test.go`; portable physical I/O, including raw EOF and refusal controls |
| Paired JOIN terminal race: an opposite seal preserves an already started valid CLOSE and its refusal status, while denying payload and new input | `internal/domain/route/join/relay_test.go`, `TestJoinRelaySealKeepsAlreadyStartedOppositeTerminal`; actual pipe header barrier. The same receiving pairing and relay sources execute on Windows and Linux without native dependencies |
| Retained selection rules and store behavior: exact original profile/duties, observation expiry floor, context-local choice retention and conflict exclusions; closed Entry/Interior store lifecycle, retained-history loss refusal, generation guards, installation seal/borrow retention and standalone-owner retention | `internal/domain/route/selection/entry_set_test.go`, `leg_test.go`, `rendezvous_test.go`, `closed_sets_test.go`, `closed_adjacent_domains_test.go`, `generation_store_test.go`, `interior_store_test.go`, `interior_refusal_test.go`, `installation_test.go`, `installation_history_test.go` and `selection_owner_test.go`; actual execution on Windows and Linux, opening real stores through the platform owner-only floor (Windows protected-DACL enforcement). Supplied-fact Network models test local rules and store behavior, not authenticated intake or transport. Physical lease corruption, foreign-uid and Mkfifo identity controls keep separate native tags |
| Network observations consumed by Route: profile/member expiry during durable reads, older caller time cannot revive a duty, and concurrently published Epoch/profile/member facts cannot mix generations | `internal/domain/network/state/closed_runtime_view_test.go` and `membership_transition_test.go`; actual new State storage and signed-generation controls. These scenarios verify particular input guarantees; migrated source and earlier acceptance do not establish general absence of Network defects. Route's genuine command tests separately reobserve authority around transport and irreversible effects |
| Introduction snapshot format: independently specified canonical bytes, exact binding/generation, sorted distinct hashes, original expiry/time floor and damaged/rebound refusal | `internal/domain/route/introduction/slot_snapshot_test.go`; portable format tests. Actual durable History consumes this same codec; its Unix-family lease/sync/reopen controls remain in `slot_history_unix_test.go`. Codec success supplies no durable ACK or registration authority |
| Original Introduction native custody and short denial: root/lease/snapshot loss and restoration, identical native substitution and same-inode byte restoration permanently refuse; Stop returns during held actual durable replacement while Close retains lease until writer join and separate reopen retains the late claim | `internal/domain/route/introduction/history_custody_unix_test.go`; actual independently leased Unix-family (Linux and macOS) roots, original staging/snapshot descriptors, kernel root-move witness (Linux inotify, macOS kqueue EVFILT_VNODE) and write/sync/rename/readback through the shared durablefile directory-relative anchor. Replacement-boundary controls substitute identical bytes after actual Rename or move/restore the root before pin publication; the failed original retains its cause and visible durable claim through separate strict reopen. Scheduling changes only a real transaction's return; no accepting storage or authority fixture. Full receiving/holder TCP/TLS regressions prepare Registry before Receiver and close it after physical join. Process-crash and power-loss evidence remain distinct obligations |
| Native Introduction partial write and actual process-crash boundaries | `introduction/history_write_unix_test.go` changes only its child kernel file-size limit, requires an actual one-byte retained stage, original permanent failure/lease retention and unchanged prior floor. `history_crash_linux_amd64_test.go` traces every original child thread and kills only after actual Write, Sync, Rename or directory Sync return. Before Rename strict reopen refuses and preserves the stage; after Rename independent reopen retains exact canonical claim/time floors. Linux amd64 tracing is mandatory for this control; missing prerequisite fails. These controls neither simulate successful storage nor qualify power loss/full rollback |
| Role channel binding: reobserve original duty/profile without cached approval or replacement; refuse changed HELLO identities, purpose and absolute bounds, preserve observation errors and known Node/key/family exclusions | `internal/domain/route/role/authority_test.go`, same source on Windows and Linux. Supplied-fact observations qualify the binding rule only; actual signed intake, admitted REGISTER and paired JOIN remain genuine command scenarios |
| Shared holder handshake: negotiated exporter required before presentation; original caller cancellation after presentation refuses ADMIT even while derived physical context remains live; refused bytes are cleared and original initial-frame accounting is retained | `internal/domain/route/role/presentation_test.go`, same actual TLS refusal oracle on Windows and Linux, without an accepting Stock/Grant substitute. Genuine Stock, receiving spend and reservation transfer remain separate command tests |
| Portable directed-pair pool: canceled waiters do not cancel the original dial; Close joins late dial and preserves late physical failures/returns | `internal/domain/route/receiver/carrier_pool_test.go`; same actual physical lifecycle tests execute Windows/Linux. Receiver listen/admission composition still depends on native roots |
| Prefix pending setup: Seal interrupts original setup and refuses late handoff; still-held setup transfers once to an exact-generation borrow; repeated completion does not return published physical work before join | `internal/domain/route/prefix/setup_test.go`, deterministic scheduling with actual pipe parents. Explicit Close joins readers before resource return; separate `prefix/retirement_test.go` retains its stronger autonomous idle Done ordering. The same portable tests execute on Windows and Linux and grant no Network/Admission/registration authority |
| Exact Source/Responder pair handoff: either original Seal refuses; both generation locks remain held through the bounded local transition | `internal/domain/route/prefix/borrowing_test.go`, portable pipe parents and an explicit held-lock barrier. Mutex waits cannot use `synctest.Wait`. The same Prefix owner tests pin parent-before-stream locking and original-caller refusal after role-lock waits; acquisition tests separately pin their original caller and opening join; genuine context/paired JOIN remains command composition |
| Role lane setup shared by every role terminal: the physical Interior parent receives the exact recipient duty, purpose and bound for each purpose, and an ended setup closes only the lane whose interruption it armed; a refused role handshake returns no connection, while a refusal after TLS returns the retained connection still open and unpresented for its owner to close | `internal/domain/route/prefix/role_lane_test.go`; portable actual pipe parent and real TCP/TLS with the same dedicated framing on both ends. Issuer, Descriptor, Introduction/Submission and JOIN call the same two mechanisms; successful Network observation, HELLO acceptance and each terminal's own exchange remain with their genuine consumers |
| Prefix terminal setup: an already stopped AfterFunc cannot block later JOIN or Registration physical retirement; a running callback must join before physical cleanup and capacity return, preserving the late Close failure | `internal/domain/route/prefix/join_channel_test.go` and `prefix/introduction_channel_test.go`; real context callbacks with controlled physical completion on Windows and Linux, without successful authority or RESULT. Both terminals and physical Prefix opening use the same once-owned stop/join. Acquisition cleanup tests in `join/context_linux_test.go` retain late failure before opening completion with the concrete native Context owner; actual admitted REGISTER/WITHDRAW, paired JOIN and compiled consumers remain separate TCP/TLS scenarios |
| Joined inner/lower retirement: authenticated terminal precedes original lower-lane retirement and control return; raw EOF and original/cleanup expiry retain failure, with idempotent joined return | `internal/domain/route/join/stream_test.go`; actual nested framing over pipes on Windows and Linux. Prefix terminal owns the lower lane/control hold; Joined owns the inner session and terminal wait. Native Context selection is not part of this mechanical fixture; genuine admitted paired consumers remain separate TCP/TLS scenarios |
| Exact JOIN acquisition: original Source binding, Source-before-Responder-before-stream locking, original caller refusal after lock waits, and physical opening joined before returning either borrow | `internal/domain/route/prefix/borrowing_test.go` pins exact binding and locking; `internal/domain/route/join/acquisition_test.go` pins caller and join/return lifetime; identical local lifetime controls on Windows and Linux, without successful Network/admission/RESULT substitutes. Client exchange and joined stream are portable. Genuine stocked Responder replacement refusal and two-sided compiled JOIN exercise the same free acquisition operations through real Linux command composition |
| Receiving Introduction exchange: original canceled caller refuses before channel processing, and plain stream without negotiated exporter cannot read REGISTER or write RESULT | `internal/domain/route/introduction/receiving_test.go`, portable refusal-only owners on Windows/Linux. Genuine REGISTER/WITHDRAW and compiled consumers invoke the same Registry exchange with signed Network, real stock/spend/Hosting and independent durable History on TCP/TLS; receiving composition joins connection before Grant/capacity return |
| Original Prefix caller at terminal setup/observation: actual cancellation with delayed derived propagation refuses before a new setup/Network read; cancellation during a failed read preserves both errors and retains parent capacity until physical join | `internal/domain/route/prefix/introduction_channel_test.go`, `TestRegistrationRetiredPrefixCallerRefusesBeforeEffects`, and `prefix/borrowing_test.go`, `TestPrefixOriginalObservationRechecksCallerAfterRead`; portable real pipe parents and refusal-only observations on Windows/Linux. Registration caller and original Prefix caller are independent. The unchanged successful signed-authority/presentation/receiving scenarios remain genuine command composition |
| Prefix Introduction opening refuses an already retired original caller before Network observation or Stock presentation; a failed original observation completes its pending setup without retiring live parents, which return capacity only after physical join | `internal/domain/route/prefix/introduction_channel_test.go`; portable actual pipe parents and failure-only callbacks. Successful authority, irreversible spend and REGISTER/WITHDRAW ACK remain genuine TCP/TLS command scenarios |
| Introduction capacity ownership: one independently leased History transfers to one Registry; a duplicate cannot acquire a second pending counter, exceed 1024 positions before spend or change retained bytes | `internal/domain/route/introduction/registry_unix_test.go`, `TestRegistryHistoryCannotAcquireSecondPendingCapacityOwner`; actual durable root and pending claims without Admission spend. The ownership rule is independent of the native file mechanism |
| Portable History terminal rules: absent retained storage cannot publish a Registry or claim; an original verification failure prevents further capacity/commit and joined Close preserves original verification/release errors exactly once | `internal/domain/route/introduction/slot_history_test.go`; failure-only private storage controls never acknowledge a root or commit bytes. Positive durable and uncertain-write scenarios remain on the actual native file adapter |
| Terminal error provenance: every aggregate leaf remains visible and a physical close may use only its own owner's actual write witness | `internal/domain/route/channel/credit_retirement_test.go`; portable tests of `session_retirement.go`, including nested physical owners. Common classification imports only transport; native QUIC recognition belongs to its adapter |
| Original parent cancellation denies new child deadline effects before the framing retirement callback runs; physical join still retains the exact late writer failure | `internal/domain/route/channel/session_lifecycle_test.go`, `TestSessionLifecycleOriginalCancellationDeniesDeadlineBeforeRetirementCallback`; prepared physical reading isolates the unscheduled callback, an actual started writer remains gated through socket close, and deadline/child-close controls execute on Windows and Linux. Live Registration expiry tests qualify the admitted composition separately |
| Inner role TLS: exact server key/certificate times, TLS 1.3 and accepted ALPN, absence of client identity, matching authenticated exporters and actual ordered bytes; invalid original bounds refuse before output | `internal/domain/route/transport/tls/role_test.go`; portable real TLS over pipes. Shared authentication also serves the QUIC handshake; this test establishes no successful Network observation or Admission right |
| TCP transport ownership: shared listener classifies direct and mutual Node identities before payload, both carry actual ordered bytes, and a wrong selected profile refuses before dial | `internal/domain/route/transport/tls/listener_test.go`; portable real TCP/TLS, using the same production listener and dial as Route. Certificate fixtures establish only the stated transport mechanics |
| Shared TLS original accepting lifetime: canceled/closed callers dispatch nothing, queued carrier remains available to a genuine waiter, and held physical Close retains late failure and repeated result | `internal/domain/route/transport/tls/listener_completion_test.go`; causal cancellation, real pipe/held-Close and original accepting-loop controls, alongside `listener_admission_test.go` genuine TCP/TLS concurrency/capacity controls. The latter waits for an observed actual first socket read after deadline/capacity admission, without a scheduling sleep. No authority, deadline extension, larger handshake limit or installed JOIN qualification |
| Native TCP output admission: a record refused by an already closed original socket performs no native write; a started write interrupted by Close retains its original physical failure | `internal/domain/route/transport/tls/native_output_test.go`; actual pipe sockets and independently counted underlying writes. Common `transport/write_refusal_test.go` denies the marker for raw or mixed failures and prevents peer classification. These are mechanism controls, not qualified authority or complete TLS/Route acceptance |
| Nested physical output: an exact unstarted lower refusal remains failure without advancing either session's physical witness; the selected writer publishes counts and failure before becoming inactive | `internal/domain/route/channel/native_refusal_test.go`; actual nested framing owners with a failure-only lower connection, no successful authority. An independent pipe reader observes the first byte of a partial direct frame before a later native refusal; that earlier output and raw/mixed physical failures remain physical. Retained Close results remain failures. Genuine native TCP/TLS composition is separate evidence |
| Introduction recipient reobservation preserves the exact original cancellation, physical failure and mixed cause without inventing a duty mismatch | `internal/domain/route/prefix/introduction_channel_test.go`, `TestRegistrationRecipientObservationRetainsOriginalFailure`; failure-only observations exercise the same member-check owner used by actual registration. Successful signed authority and ACK remain genuine command scenarios |
| Handshake failure category: a refused peer cannot hide an unrelated listener or cleanup failure in a joined error | `internal/domain/route/transport/handshake_failure_test.go`; portable complete-tree classification, with original error causes retained. Receiving composition uses this category to decide whether its listener remains usable |
| Closed TLS key exchange: the four Route TLS constructors negotiate the hybrid with both groups offered, the classical group alone, and refuse P-256, P-384, TLS 1.2 and a foreign ALPN before completion; a client offers exactly the closed pair and no side resumes; the one group atom returns exactly that pair on a fresh slice | `internal/domain/route/transport/key_exchange_negotiation_test.go`, `key_exchange_test.go`; portable real TLS over pipes against an independent peer that pins its own literal. The Service TLS sites share the same atom; `internal/architecture/tls_key_exchange_policy_test.go` keeps one production literal owner. These controls establish no Network observation or Admission right |
| Shared actual-adapter contract: TCP/TLS classifies direct/Node arrivals, exchange ordered bytes, bound handshake capacity and join readers interrupted by physical Close | `internal/domain/route/prefix/adapter_contract_test.go` and `adapter_retirement_test.go`, external tests on Windows/Linux. The actual opening/composition owner hosts this external contract matrix and imports the real TCP/TLS adapter; lower transport imports neither, including in its tests. Prefix and receiver select the exact profile at their real opening/listening operations; the former carrier package has no runtime or test facade |
| Actual public refill and paired JOIN: signed/current Network, durable Stock/spend, real Hosting and TCP/TLS | `internal/domain/node/receive/forwarding_refill_linux_test.go`, `tests/e2e/routeprocess/route_join_linux_test.go` and their real command fixtures; Linux durable composition prerequisites remain explicit |
| Prefix original-generation retention: idle retirement of a stopped terminal borrower waits for its physical join before parent readers and resource return, preserves its late failure and repeated result | `internal/domain/route/prefix/borrowing_test.go`; controlled borrower completion with actual parent pipe readers. No successful authority or Registration is supplied. The actual Prefix mechanics and these tests are portable on Windows and Linux; Prefix is the actual generation owner |

The additional managed variant of `TestRoutePairedJoinCarriesPaidBytes`
requires `ARDENTS_TEST_MANAGED_PAIR=fresh`, a single selected Carrier
per invocation and a fresh isolated Linux pair as specified by
[Hosting](../technical/successor-hosting-budget.md#fresh-managed-period).
Give the test the consumed-readiness stop pipe on 4 and its private
419364864-byte work port on 5. All ten receivers inherit the stop signal.
The recipient sends its 32 KiB reply only after reading request EOF.
Both the ordinary and managed cases require complete acknowledgement.
`TestCrossedEOFUsesReceiptToArmLine` checks the simultaneous case.
`TestCancelBlockedTerminalWait` interrupts a stalled group drain.
The launcher waits for physical exit and checks the reopened journal.
Exercise both transports separately and inject loss of the guard during
Data. Require a failed transfer and full retained coverage on loss.
Ordinary loopback coverage remains required. Neither profile authenticates
a Service. `TestPhysicalUsersDrainAndJoin` covers the 1/16/64 consumer
barrier independently of the number of network transfers.
`TestLinePlanProtectsGroupCompletionInsideFixedLimit` checks that changing
the group size preserves the same physical ceiling and rejects even one
extra egress byte at the boundary. For concurrent Carrier checks, record
the aggregate work and terminal limits, accepted bytes and quota state
separately. Include an undersized terminal control. On exhaustion require
failure with full coverage retained in the reopened journal. A successful
single-user close gives no bound on concurrent transport traffic.

These are behavior-owner links, not a second task ledger or an installed
qualification claim. Test filenames follow their rule owner when extraction
changes its package. A mechanically injected failure establishes the named
ordering guarantee; it cannot establish successful authenticated admission,
publication readiness or recipient acknowledgement.

`route/capsule/envelope_test.go` independently encodes the accepted private
offsets and checks exact 344/360/474-byte bounds, overflow, fixed domain/header
transcript and actual HPKE tampering refusals. Instance's
`capsule_opening_test.go` opens the static RFC9180 base-mode selected-suite
sequence-zero vector from CIRCL v1.6.5's pinned RFC corpus, matching Go's published
key/encapsulation/info; this is suite evidence, not live authority.
`recipient_lifetime_test.go` retains an original failure-only user across Close
and requires key/capacity erasure after its join. Genuine signed Network,
host-generated Instance and TCP/TLS REGISTER composition in
`internal/domain/node/receive/publication_registration_linux_test.go` exercises the same
borrowed fixed opening and exact foreign-binding refusal. Candidate Rendezvous,
Connection and Work Safety fields in that scenario remain unaccepted input;
this evidence establishes no replay commit or successful downstream delivery.
The same genuine control shortens the recipient's local cutoff while original
registration, signed Descriptor and capsule expiry remain valid. A later limit
cannot extend it; new openings and retained candidate reads must both refuse
without waiting for physical retirement. Actual root close separately interrupts
the original opening and retains custody until that user returns. The short
cutoff control proves the refusal mechanism, not real elapsed overlap timing.
The genuine Registration `caller-cancel` case joins Close immediately after
canceling its original caller, before waiting for the asynchronous retirement
signal. TCP/TLS must retain that cancellation and the same repeated Close
result; successful owning withdrawal remains a separate positive control.
Receiving JOIN matching, setup/HELLO bounds, the two actual RESULT writes before
data, capacity retention, cancellation and both-side interruption live in
`internal/domain/route/join/pair_test.go`. Relay credit, forbidden refill,
full header/setup debits and selected CREDIT cleanup live in `relay_test.go`.
Both groups execute on Windows and Linux. They isolate physical post-admission
mechanics and supply no accepting Network/Admission/Hosting authority.
`receiver/join_failure_linux_test.go` additionally checks that the real
Receiver retains deadline and partial-terminal failures through JOIN's public
interface; its native receiving dependencies justify Linux composition.
Genuine TCP/TLS admitted and compiled JOIN scenarios remain in
`cmd/ardents-next` and the full new-domain profile.

Original WITHDRAW caller cancellation has two genuine TCP/TLS controls in
`internal/domain/node/receive/introduction_registration_linux_test.go`: cancellation just after a
live caller observation with its callback delayed, and cancellation while its
callback stop completes after the real Registry ACK. Both require canceled
operation and retained Close results, exactly one callback stop, joined cleanup
and unchanged genuine registration/spend counts. The ordinary successful
WITHDRAW remains a separate positive control. These cases use signed State,
real Stock/spend/Hosting roots and receiving Registry; their native dependencies
justify Linux execution. They do not supply successful authority or ACK.

## Test design and retirement

Platform-specific tests require a concrete mechanism justification in their
owning source or technical owner: name the native operation or guarantee, the
behavior being checked, and why the common test cannot exercise it. A filename,
an inherited build tag, or the current platform of an enclosing package is not
that justification. Common framing, queues, credit, byte accounting,
cancellation and joined lifecycle use the same behavioral oracles on Windows
and Linux. A test isolated only because these mechanisms are coupled to a
platform adapter must move with their portable owner rather than retain that
coupling as an accepted platform requirement.

Native socket-error controls may distinguish Winsock from POSIX errno values.
Durable integration tests may require the selected exclusive file lease,
permission checks and directory-sync/rename guarantees. Keep such mechanisms
with their actual owners and do not replace unavailable guarantees with a
successful in-memory fixture. Portable component execution, cross-compilation,
full new-domain integration and installed qualification remain separate evidence.

Stateful Modules own injectable wall-clock, monotonic duration, entropy, and
private fault seams at the smallest real owner. Fixed sleeps are not readiness
or eventual-consistency oracles. Every goroutine, process, listener, file, lock,
timer, and fixture has one owner, cancellation path, join, residue assertion,
and cleanup-failure path.

The fixed stream qualification uses a qualification-only Run seam: its report,
observer callbacks, sampling cleanup and joined streams never belong to an
ordinary text Job. Its cancellation oracle delays an old Run's completion
until a replacement exists, then proves the completion remains on the old Run
and that the first sampling cleanup error is immutable.

Two tests are duplicate-removal candidates only when requirement, owning seam,
oracle, transition/fault, platform/format, and independence role are all the
same. A seam migration moves behavior tests to the new Module Interface,
retains only higher-level tests that prove a distinct fact, and retires obsolete
fixtures and runners in the same change.

Security vectors are deterministic. Shuffle and randomized schedules publish
their seed. Fuzz/property coverage belongs beside each retained untrusted
decoder and canonical encoder. Race coverage is required wherever a Module owns
goroutines, callbacks, locks, mutable admission, cancellation, or durable state,
and must assert terminal join and state invariants in addition to race-detector
cleanliness.

The protected Endpoint's durable Entry Set owner and its persistence and
class-specific adjacency tests compile on Linux, matching their sole production
consumer. Legacy Entry Invite validation and retained admission-history
decoding remain portable; receiving-admission checks were retired with the old
Initiator closure.

Holder-request construction and its end-to-end Custody allocation tests run on
Linux with the protected Endpoint client. The shared request decoder, proof verifier,
Custody command and authority storage remain portable; independent authority
creation and allocation-journal tests stay in the portable profile.

The closed blind-token client batch and result round-trip tests run on Linux
with the Endpoint that retains the opaque pending state. Issuer request parsing,
signature checks and fixed result encoding remain available to receiving Nodes.

Private Descriptor issuance round trips and Store tests that produce those
proofs run on Linux with the Publisher. Independent receiving Gateway and wire
checks remain portable. Protected context and coalesced initial-authentication
tests run with the Linux protected Endpoint; shared stream lifecycle tests remain
portable, including the common receipt-consumption representation.

Snapshot construction/response tests are portable and execute in the portable
deterministic inventory; published-Link client round trips execute on Linux with
their document command consumer. Shared document-read and raw published-Link
server framing tests remain portable; their failure checks are unchanged.

The Text worker INIT/READY, frame, credit, reader/Publisher bridge and
multiplexer controls and the Stream qualification initialization, bridge and
workload controls are portable and execute in the portable deterministic
inventory on Windows and macOS (P1-04/AR-P-01, #691 T10). The Linux-only
controls remain bound: the AAI4 listener transfer control uses the selected
Linux Connection server, the snapshot file-import controls use the no-follow
Linux importer, and the inherited-descriptor audit, escape and hostile worker
artifacts keep their native tags and stands. The unsupported-platform worker
entrypoint and snapshot import refuse explicitly; portable codec success
grants no installed-worker, confinement or publication authority.

The public Source X.509 and Release metadata projections execute in the
portable deterministic inventory. Hosting reservation tests exercise the
native lease and platform interface counters.

P1-B batch 2 (#787, #691) de-tagged the next dependency layer unlocked by batch
1: the Node first-failure and admission public-observation projections
(`node/failure_projection.go`, `node/admission_projection.go`), the whole
`endpoint/funding` composition (source/preparation/prefix/issuance/parents/
observation/reservation), and the `endpoint/session` pure route reservation
helpers. Each file was re-verified pure at the integration candidate: zero native
mechanism and every composed symbol portable. The Node failure-projection test
was split — the four pure projection/copy tests run in the portable deterministic
inventory on Windows and macOS, while the physical first-failure join test stays
Linux because it composes the Linux forwarding lifetime
(`failure_projection_linux_test.go`). The funding Stock-preparation coordination
test (`preparation_test.go`) and new portable admission-projection and session
reservation-helper behavior tests also execute on the windows/macos lane. The
funding/session/Node command consumers remain Linux, so the newly portable
symbols carry reviewed windows-production-dead deadcode allowances (and, where no
portable test reaches them, reviewed platform-native test_dead allowances). The
session `OpenPrefix`/`OpenBootstrap`/`OpenJoinContext` compositions keep their
Linux tags and unchanged `!linux` typed refusals (`route_other.go`) because they
open native selection/Hosting durable roots; de-tagging that boundary is a later
batch. The enrollment infrastructure inventory (native process/`Stat_t` seams)
and the introduction receiving registry (native slot-history seam) were re-checked
and remain Linux-bound non-leaves. The Node forwarding admission/observation
files stay Linux because they compose the Linux `forwarding` lifetime and
`route/receiver.Channel`; `cmd/ardents-next/source_linux.go` stays Linux
because it composes the Linux `sourceTerminal`. No de-tagged file adds a native
mechanism or a weaker accepting path.

P1-B batch 3 (#794, #691) de-tagged the next verified pure leaves whose composed
symbols are already portable: the Reader local Text result projection
(`endpoint/reader/result.go`), the Publisher root-isolation predicate
(`endpoint/publisher/roots.go`) and fixed document stream contract
(`endpoint/publisher/contract.go`), and the Endpoint network presentation guard
(`endpoint/authority.go`). Each file was re-verified pure at `origin/dev`: zero
native mechanism and every composed symbol portable (`application/endpointstream`
and `application/filetransfer` projections, `pathsyntax.IsCleanAbsolute`, the portable
`Operation.BindStreamContract`, and `stock`/`network`/`funding` facts). The Reader
projection test was de-tagged (`result_test.go`) and a new portable root-isolation
test (`roots_test.go`) added; both execute in the portable deterministic inventory
on Windows and macOS. The genuine production consumers remain Linux — the Reader
and Publisher coordinators compose the Linux `LaunchReader`/`LaunchPublisher`
native worker seams (`document_reader_linux.go`/`document_publisher_linux.go`) with
unchanged `!linux` typed refusals, the Publisher live Open composes selection and
Instance custody, and `presentationGuard` is composed by `participant_linux.go` —
so the de-tagged helpers carry reviewed windows-production-dead deadcode
allowances; `DocumentContract` and `presentationGuard` (no portable test can
construct the live `Operation`/`RuntimeView`) also carry reviewed platform-native
test_dead allowances. The remaining dependency chain is recorded precisely: the
session `Open*` and Publisher/Reader Open compositions are `!linux`-stub-guarded
boundary decisions blocked by the `route/selection` Windows owner-only defect
(#793) and the `route/introduction` slot-history seam (Cohort 1 N2, #853, ported
it to the Unix-family `slot_history_unix.go`: `flock`/`O_NOFOLLOW` through the
shared `durablefile` Openat/Renameat anchor, a Linux inotify / macOS kqueue
EVFILT_VNODE root-move watch, and a Windows typed refusal); `route/receiver`
composes that introduction Registry, the Node role lifetimes compose
`receiver.Receiver`, and `endpoint/plan_construction_linux.go` composes the Linux
`declarations_linux.go` native projections. No de-tagged file adds a native
mechanism or a weaker accepting path.

Cohort 2b-endpoint (#858, #691) re-verified the Endpoint session/Publisher/Reader
composition boundary at `d4fd6855f` after Cohort 0 (durablefile Family-A port),
Cohort 1 N1/N2 (worker attachment peer-credential and introduction slot-history
Unix ports) and Cohort 2a (node/receiver/serving de-tag). A scratch cross-compile
probe (de-tag all twelve candidate composition files to `linux || darwin` and
shift the three `!linux` stubs to `!linux && !darwin`) fails darwin on exactly
four undefined symbols: `execution/runtime.Owner.LaunchByteStreamPublisher` and
`LaunchByteStreamReader` (`byte_stream_linux.go`, no refusal stub),
`connection.StreamFailureReason` (`stream_failure_linux.go`) and
`application/endpointstream.Refuse` (now `terminal_outcome.go`). The Publisher and
Reader coordinators and `participant_linux.go` therefore stay Linux: they compose
the Linux native worker launch seam (systemd/cgroup), and the participant also
composes the Linux `endpoint/launch`, `declarations_linux.go` and
`permission_handover_linux.go` projections and `application/endpointstream/server.Listen`. The session
`Open*` and Publisher live Open/snapshot compositions compile clean on darwin, but
their underlying native mechanisms — Hosting `/proc` measurement
(`hosting/platform_other.go` typed refusal), the native worker launch,
`publication/instance` custody and the reachability Store — are not Unix-family
portable. Shifting their `!linux` stubs would admit darwin into the composition
only to refuse deeper, after `selection.Open` or snapshot file I/O, changing the
refusal ordering while the required protection stays Linux-only. Per ADR-0129
(missing protection = explicit typed unavailable, never a weaker accepting path)
the boundary stays `!linux`. No production tag changed. New `!linux`
refusal-behavior tests (`session/route_other_test.go`,
`publisher/opening_other_test.go`, `publisher/snapshot_other_test.go`) execute on
the Windows/macOS portable lane and pin that each unsupported host returns the
exact typed platform refusal and creates no filesystem state; a new architecture
assertion (`TestCohort2bEndpointNativeBoundaryStaysLinux`) pins the Linux-only
compositions and `!linux` refusals so a future seam port must move the boundary
deliberately. The deadcode allowlist is unchanged (the stub functions were already
reachable). The unblocking prerequisite is porting the Hosting measurement, native
worker launch, Instance custody and reachability Store seams to the Unix family
with security-equivalence evidence; only then may the stub boundary shift.

Cohort 2d (#877, #691) shifted the Endpoint session boundary deliberately at
`55410a72b` after the prerequisite seams merged: Instance custody (#867),
reachability Store (#870), Hosting lease (#871) + IFMIB measurement (#873) and the
worker launch capability port (#875). Per-file re-verification moved the session
`OpenPrefix`/`OpenBootstrap`/`OpenJoinContext` compositions
(`prefix_linux.go`/`bootstrap_linux.go`/`join_linux.go` renamed to `*_unix.go`) from
`linux` to `linux || darwin`, and narrowed their typed refusal `route_other.go` and
its behavior test from `!linux` to `!linux && !darwin` (Windows-only). These
compositions open only selection (Unix-family roots), Hosting (Unix-family lease +
Linux/macOS measurement) and the portable Route core, and launch no native worker,
so macOS runs the genuine composition with no refusal and Linux behavior is
byte-identical; Windows has no ported Hosting measurement, so the stub keeps
refusing before any selection root state or authority (the exact-prose Windows
refusal test pins this). The remaining Endpoint compositions STAY Linux with
recorded evidence: `publisher/opening_linux.go` composes the `publication/durable`
lease seam, which is still Linux-and-Windows-only (`lease_other.go`
`!linux && !windows`) — a newly identified unported adjacent seam whose macOS
refusal would land after selection/Hosting/Instance root state, so shifting it would
break refusal ordering; `publisher/snapshot_linux.go` reads the snapshot file before
the native launch refusal; `publisher/publisher_linux.go` and `byte_stream_linux.go`
are coupled to live Open; `reader/reader_linux.go` composes the Linux-only
`application/endpointstream.Refuse` projection (setupCleanupError classification), and
`reader/operation_linux.go`/`source_linux.go`/`byte_stream_linux.go` have only that
Linux coordinator as a production consumer (de-tagging them alone would add
Windows/macOS production-dead code); `participant_linux.go` composes `endpoint/launch`
systemd delivery plus the `declarations_linux.go`/`permission_handover_linux.go` projections.
The architecture assertion was renamed `TestCohort2bEndpointNativeBoundaryStaysLinux`
→ `TestCohort2dEndpointNativeBoundary` and re-pins the new boundary (session Unix
composition + Windows refusal; Publisher/Reader/participant Linux + `!linux`
refusals). The deadcode allowlist symbols are unchanged (`session.minRouteDeadline`
stays Windows-production-dead because the Windows stub does not reach it); only the
stale batch-2 rationale prose was updated. The session composition adds no native
mechanism: it is platform-independent orchestration over seams already proven at
runtime on macOS individually (selection Unix roots, Hosting loopback IFMIB measure
`TestDarwinMeasureLoopbackContinuity` #873, Instance custody #867, reachability Store
#870), and the identical shared code is exercised by the unchanged Linux native
Route bootstrap/prefix tests. A dedicated Unix-lane genuine session-open integration
test still requires the Linux-only route-topology fixture (`AddRouteFixtureNodes`
with receiver sockets/certificates); porting that fixture is a separate follow-up,
not part of this boundary shift. The next unblocking prerequisites are porting the
`publication/durable` lease seam, the native worker launch composition and the
`application/endpointstream.Refuse` projection. Follow-up #880 (#691) has since
re-tagged the `publication/durable` lease seam to the Unix family (Linux and
macOS, byte-identical flock lease) while the existing Windows lease is
unchanged; the Publisher/Reader/participant boundary now stays Linux on the
remaining recorded grounds (native worker launch composition,
snapshot-read-before-launch ordering, the `application/endpointstream.Refuse`
projection and systemd delivery), with the architecture rationale updated.

Follow-up #883 (#691) shifted the Publisher composition itself to the Unix family
(Linux and macOS) after the durable lease port. Per-file re-verification at the
current tip confirmed every dependency is now portable or Unix-family, so
`opening_linux.go`/`publisher_linux.go`/`snapshot_linux.go`/`byte_stream_linux.go`
were renamed to `*_unix.go` (`linux || darwin`) and the opening/snapshot refusals
(`opening_other.go`, `snapshot_other.go`) plus their behavior tests narrowed from
`!linux` to `!linux && !darwin` (Windows-only). live Open composes only Unix-family
selection/Hosting/Instance/durable roots with the portable domain Publisher and
launches no native worker itself — the same pattern as the session `Open*` shift;
the coordinator launches the native worker (`LaunchPublisher`/
`LaunchByteStreamPublisher`) before live Open, so macOS receives the typed worker
refusal before any root state. `LaunchSnapshotFile` imports the caller input
read-only (`snapshot.Read` opens `O_RDONLY`/`O_NOFOLLOW` into a
caller-owned buffer and creates no filesystem state or authority) before the same
typed launch refusal, so the snapshot-read-before-launch ordering no longer blocks
the port — reading caller input is not state creation. The byte-stream adapter
composes only the portable `application/endpointstream` stream interface and terminal
outcomes, not the Linux-only `Refuse`/`setupCleanupError` projection (which remains the Reader's
blocker at `reader_linux.go`). macOS worker launch stays a typed refusal
(`execution/runtime` `!linux` stubs); no unconfined worker is spawned and Linux
behavior is byte-identical. A new macOS refusal test (`snapshot_darwin_test.go`)
pins read-only input then typed launch refusal with no state created; the Windows
refusal tests keep pinning refusal before any snapshot I/O. The Reader coordinator
and participant stay Linux (Refuse projection, systemd delivery). The architecture
assertion `TestCohort2dEndpointNativeBoundary` was re-pinned (Publisher Unix
composition + Windows refusal; Reader/participant Linux); the deadcode allowlist
symbols are unchanged (linux/windows selections identical, only batch-3 rationale
prose updated). The next unblocking prerequisites are the
`application/endpointstream.Refuse` projection (Reader) and `endpoint/launch` systemd
delivery (participant), then the cmd adapters.

Follow-up #885 (#691) split the pure typed refusal constructor
`application/endpointstream.Refuse` as a portable constructor (now in `terminal_outcome.go`)
(byte-identical bounded-outcome validation + `SetupRefusalError`), leaving the
Linux-only `classifySetupRefusal` setupCleanupError classifier with the protected Linux server
admission (`server/admission_linux.go`/`server/listener_linux.go` stay Linux). Per-file
re-verification of the Reader dependency closure then confirmed every remaining
dependency is portable, Unix-family, or has a typed `!linux` worker-launch
refusal, so `reader/reader_linux.go`/`operation_linux.go`/`source_linux.go`/
`byte_stream_linux.go` were renamed to `*_unix.go` (`linux || darwin`). macOS now
runs the genuine Reader coordinator composition; `beginRead` reaches the
`!linux` `LaunchReader`/`LaunchByteStreamReader` typed refusal before any Source
or root state, so no unconfined worker is spawned and Linux behavior is
byte-identical. The Reader has no Windows refusal stub: its sole production
consumer is the Linux participant, so the composition adds no Windows production
code. The participant STAYS Linux (`endpoint/launch` systemd delivery plus the
`declarations_linux.go`/`permission_handover_linux.go` projections, Layer 2). A portable
`Refuse` behavior test (`terminal_outcome_test.go`) joins the deterministic lane;
the setup-refusal classifier test stays Linux. The architecture assertion
`TestCohort2dEndpointNativeBoundary` was re-pinned (Reader Unix composition;
participant Linux) and the filename-keyed isolation allowances re-pathed. The
deadcode allowlist adds one Windows-production entry for `Refuse`
(production-dead but test-reachable through its portable test); Linux production
and both native-tag test analyses are unchanged, and the batch-3 reader prose was
re-pathed to `reader_unix.go`. The next unblocking prerequisite is
`endpoint/launch` systemd delivery (participant), then the cmd adapters.

P1-C batch 1 (#788, #691) de-tagged verified pure test files in packages whose
production is already portable: the admission holder permission-request proof,
the allocation request/decision quota grammar, the token closed-batch blind
preparation, the epoch initial closed-record verification, and the route/join
context lifecycle. They execute in the portable deterministic inventory on
Windows and macOS, add no native mechanism and no weaker accepting path, and
retire the matching windows-test-dead allowances. The join context test reaches
the selection owner store chain only as compile-time reachability with nil role
owners (it opens no selection root), so the epoch, join and selection store-chain
allowances are retired while selection's own behavior tests stay Linux. Two
batch-1 targets proved not genuinely portable and are deferred with evidence,
not de-tagged: route/selection's Windows owner-only root floor tests POSIX mode
bits that Windows synthesizes from the read-only attribute rather than the DACL,
so it refuses every writable root (a production defect, separate from this
tests-only change); admission/stock composes the Linux-only presentation journal
(`admission/attempts`). Their Linux-tagged behavior tests and every
native/platform-boundary test keep their tags; no production behavior changed.

P1-C continuation (#800, #691) de-tagged the route/selection store behavior
tests batch 1 deferred, after the Windows owner-only root floor defect (#793)
was fixed by the shared durablefile `EnforceOwnerOnlyRoot` protected-DACL
enforcement (#799): the closed Entry set lifecycle (`closed_sets_test.go`),
adjacent-domain separation and legacy-set refusal
(`closed_adjacent_domains_test.go`), the retained-generation exhaustion,
trailing-data and canonical-byte guards (`generation_store_test.go`), Interior
reopen retention (`interior_store_test.go`), Interior borrow refusal without
retained-root mutation (`interior_refusal_test.go`), installation seal,
late-borrow currentness, role exclusion and shared-entry retention
(`installation_test.go`), and retained-installation history-loss refusals
(`installation_history_test.go`). They open real stores and execute in the
portable deterministic inventory on Windows and macOS; on Windows the shared
mechanism creates new roots and files with owner-only descriptors, and checks
existing descriptors without mutation instead of checking mode bits synthesized
from the read-only attribute. A new portable standalone-owner test
(`selection_owner_test.go`) covers `Open` choice retention, private-installation
release and overlap/incomplete-setup refusal without root creation. The
remaining 10 windows-test-dead selection allowances are retired EXACT both ways
and the selection windows-test-dead entry is removed; the Linux native-tag test
analysis remains empty. The symlink-alias refusal test is portable on the
established Windows symlink-test precedent (duty and State retained-lease
Windows tests create symlinks and fail on error, never skip). Platform-boundary
controls keep their tags: the physical Unix lease-file corruption split into
`installation_cleanup_linux_test.go` (the Windows lease holds a
`syscall.Handle`, not an `*os.File`), the flock EBADF joined-release control
(`closed_set_open_cleanup_linux_test.go`), the foreign-uid root gate
(`root_hardening_linux_test.go`) and the `!windows` Mkfifo lease identity
(`root_lease_identity_unix_test.go`). The selection-side blocker of the session
`Open*` and Publisher/Reader Open boundary decisions is cleared; those
compositions remain Linux-bound on the remaining introduction slot-history,
receiver and declarations seams. Tests-only; no production behavior changed and
no weaker accepting path.

P1-C audit de-tag continuation (#847, #691) runtime-verified the 25
zero-native-marker Linux-tagged test files that the #845 waste audit had only
cross-compiled clean to Windows and macOS. Cross-compilation alone was
insufficient: executing the candidates on macOS and tracing their production
seams showed most compose Linux-only mechanisms or serve Linux-only consumers.
Three files are genuinely portable and were de-tagged to execute in the portable
deterministic inventory on Windows and macOS: the Network initial-key
argument/cancellation refusals (`tests/e2e/node/network_keys_input_test.go`, refused
before `provisioning.PrepareInitialNetworkKeys`), the issuance owned-destination
inventory refusal (`internal/domain/admission/issuance/inventory_delivery_test.go`,
refused before the platform seam), and the custody symlinked-record-directory
authority-birth refusal (merged into
`internal/domain/custody/independent_root_refusal_test.go`, portable `os.ReadDir`
symlink typing and the shared Windows/non-Windows durability). The compiled
publication root-preparation control
(`tests/e2e/service/publication_root_process_test.go`) is Linux+Windows only,
matching the durable publication lease (`lease_linux.go`/`lease_windows.go`; the
darwin `lease_other.go` stub refuses), so it carries `linux || windows` like the
durable behavior tests. The other 21 files keep their Linux constraint:

- Fixtures whose only consumers are Linux-tagged tests, so de-tagging would add
  windows-test-dead helpers without a portable consumer:
  `route_composition_linux_test.go` (session `Open*` keep `!linux` refusals),
  `publication_registration_linux_test.go` (also composes Linux-only Instance
  custody), `issuance_telemetry_linux_test.go`, and
  `application/filetransfer/reader_connection_fixture_test.go` (serves only the Linux
  AAI4 listener control).
- Tests that open Linux-only production seams and refuse at runtime on other
  platforms: `internal/domain/hosting/counters/read_linux_test.go` (Hosting platform lease
  and `/sys` counters, `platform_other.go` refuses), `admission/stock/retained_open_linux_test.go`
  (the retained-opening test is Linux-selected),
  `admission/issuer/lifecycle_linux_test.go` (issuance `storage_linux.go`/
  `results_linux.go`).
- The Linux command profile runs `internal/application/administration/document_publisher_linux_test.go`
  against the Administration socket. The selected file reader itself runs on
  Linux and macOS, with separate no-follow and byte-stability tests in
  `internal/host/snapshot`.
- Tests whose exact refusal projection is produced only by the Linux command
  composition; the `!linux` stubs project `unsupported-platform` instead:
  `command/installed_cancellation_linux_test.go`,
  `node_role_cancellation_linux_test.go`, `tests/e2e/node/retained_state_linux_test.go`,
  and `tests/e2e/service/publication_instance_process_linux_test.go` (Instance
  private host-root custody is Unix-family since #863 via `custody_unix.go`;
  this compiled-command scenario stays Linux-selected, and `custody_other.go`
  still projects `unsupported-platform` on the remaining hosts).
- `cmd/ardents-custody/terminal_secret_linux_test.go`: the custody terminal reader
  is Linux+Windows (`terminal_line_linux.go`/`terminal_line_windows.go`, macOS
  refuses) while the control drives a Unix pseudo-terminal (`pty.UnixPty`) that
  the Windows console pty does not satisfy; the intersection is Linux only.
- Linux CI structure and POSIX collector controls:
  `internal/architecture/race_shards_linux_test.go` (asserts the Linux race-shard
  inventory, which adds the Linux-only supplement, through `make`/`awk`) and
  `internal/architecture/local_diagnostics_linux_test.go` (the diagnostics
  collector uses `Setpgid`, `O_NOFOLLOW` and `Stat_t`).

Tests-only; no production behavior changed and no weaker accepting path. The
deadcode allowlist is unchanged EXACT both ways: the de-tagged refusals reach no
new Windows-dead production symbol, and the Linux native-tag test analysis
remains empty.

AAI4 server admission, lifecycle, cleanup and request round trips execute on
Linux with the Endpoint. Portable client cancellation/close tests retain their
independent socket peer and explicit terminal-frame fixture; they do not require
the selected Linux server to produce a response. The public AAI4 client/server
conformance oracle writes every byte value exactly once through unequal input
fragments, closes only the input direction, and then reads the reversed bytes
through different response fragments. Existing client tests retain cancellation,
concurrent close, and Write-before-CloseInput ordering coverage; request tests
retain refused Name and explicitly send a complete AAI2 request plus data frame
to prove refusal before the Application owner is called. This mapping does not
retain the removed AAI2 test suite or claim generic Endpoint workloads.

The headless command decoder rejects both a previously valid
`ardents-headless-runtime-v1` plan and mixed v1/v2 fields before creating any
named root or socket or emitting runtime output. A separate dispatch oracle
shows valid and broken v2 plans reach the selected v2 runtime or decoder refusal
without returning the retired-v1 outcome. The command dispatch and plan-decoder
tests exercise the selected runtime and the retired-v1 refusal.

The exact legacy `endpoint open` syntax returns its stable retirement error at
the command adapter. Its regression supplies missing and existing file paths
and an available Unix socket, then proves no output creation or mutation and no
IPC acceptance. The removed accepting client fixtures no longer qualify AAI2;
the AAI2 codec/server/client and exclusive Endpoint adapter are absent, while
the independent Administration client round trip remains covered. Shared
directional-close evidence remains with AAI4 and native Service Connection.

Enrollment regressions verify the pinned v5 Endpoint and Authority Custody
inventory and refuse prior descriptors and unexpected companions. The
packaging lane checks the real executable bytes and rejects partial
protected groups under ADR-0130.

The `ardents name encode/resolve/control` retirement oracle submits all three
recognized command shapes, including absent inputs and incomplete remaining
arguments, through the real command dispatch. The complete inputs are shaped
like the former adapter inputs against one authenticated State root and one
synthetic root shaped like the retired Namespace store. Every retired command
case returns the exact refusal with no output; a recording default transport
observes zero attempts, and all files in those same durable roots remain
byte-for-byte unchanged. The retired `name encode` verb refuses like the
others; its former exact byte vector survives only as inlined fixture bytes
that never execute an encoder (ADR-0113). Removing the command-only
HTTP/OHTTP adapters made the exact private Resolution and adjacent Namespace
verification closure production-dead; ADR-0105 and ADR-0113 then deleted that
closure with its packages, and their deadcode allowance groups were retired
with them.

## Local diagnostic environment

Internal domain capture is explicitly selected with `ARDENTS_LOCAL_METRICS=1`.
`measurement` behavior/race tests cover active versus ended stages, real retained
slots, exact integer bounds, bounded/overwritten history, stopped-capture
isolation, output errors and blocked exporter independence. Runtimeevent checks
strict schema/quantity grammar and one finite 13-domain instrument catalogue;
telemetry's packet oracle verifies every instrument fits the original OTLP
request bound, retains counter reset time/type/units and emits no private labels.
Owner causal tests cover Route stale release, Execution revoke/join/failure,
Admission token burn/erasure and Connection replay/duplicate queues. These are
component and real-owner observations, not installed/privacy qualification.


The explicit [protected installation capture driver](../../tests/qualification/protected-installation/README.md)
invokes public provision and installation-check, then asks the admitted system
manager to start the actual installed unit. It retains the first command failure
without retry or reset. This is a preparation/capture surface, not the complete
two-Endpoint Service oracle or evidence that any admitted host was exercised;
manager-start success alone does not establish participant readiness. Its
independent program digest and genuine operator request are selected prerequisites.

The [local diagnostics owner](local-diagnostics.md) and its
[recipes](../../scripts/diagnostics/README.md) define the explicit Docker tools,
private live process mode, event/resource collection, race/profile separation,
source identity, failure/loss and privilege limits. `make diagnostics-build`
is explicit setup; `make diagnostics-check` exercises the Linux collector.
The Linux architecture deterministic profile runs that collector's meaningful
negative/terminal evidence tests without Docker. Heap dump verification
belongs to `tests/diagnostics/heapdump`. Standalone collector tests read
independent Unix-socket fixtures for the historical Reader snapshot schema.

Forwarding's fresh named metadata controls exercise actual no-follow parent
opens, inode substitution, a writerless FIFO, wrong directory kind and lost
parent descriptors. Independent metadata vectors retain every immutable-file
field and permit ordinary access-time changes; directory-content changes remain
permitted without changing its identity or access. The actual byte/mtime
restoration control also checks the newly opened named descriptor's ctime.
These physical/metadata checks supply no accepting Startup or domain authority.
The historical Reader socket format remains readable by the diagnostic
collector after the runtime listener retirement.

The deterministic inventory has an explicit Linux-only supplement in
`tests/profiles/deterministic-linux-packages.txt` for owners whose files have
Linux build constraints. Linux unit/race gates include it; Windows checks retain
the common inventory. Architecture checks validate both inventories and Linux
selection; no build-error-based filtering or passing platform skip supplies that
membership. Cohort 2a (#856) moved the Source serving and inspection owners into
the common inventory: serving runs on the Unix family (Linux and macOS) and
inspection carries a typed non-Linux refusal, so both are listed on every
mandatory target. The Linux diagnostic command tests run in the Linux-only
supplement with the Go parsers installed by
`make tools-install DIAGNOSTIC_PARSERS_ONLY=1`. The standalone
`make diagnostics-check` runs the same command tests by package.

The `portable` CI lane in `.github/workflows/quality.yml` executes that common
inventory on `windows-latest` and `macos-latest`. On each runner it builds
(`go build ./...`) and vets (`go vet ./...`) every package with `CGO_ENABLED=0`
and the repository Go toolchain, then runs the common deterministic inventory
with four packages in parallel (`-p 4 -short -shuffle=on -count=1 -timeout=15m`),
reading `tests/profiles/deterministic-packages.txt` directly and
omitting the Linux-only supplement. Native cells (`linux` and `*_native` build
constraints) are excluded by their build tags on those runners, never as passing
skips; the lane runs no native profile. This is ADR-0129 mandatory-target compile
and portable-unit evidence, not platform qualification: C0 qualification remains
Ubuntu LTS x86-64, and the Ubuntu CI jobs retain every native gate unchanged.
Both targets report independently; a compile or unit failure on either fails
that target's job.

## Independent offline Admission profile

Compiled offline Admission and Issuance scenarios live in
`tests/e2e/admissioncli`. Both this suite and the standalone cycle and Hosting
scenarios in `tests/e2e/node` use the existing process fixture build and execute
through `make offline-admission-e2e-race`.

The separate `issuer-key-material-linux` profile runs `make issuance-check`:
real RSA keys, owner-only files, exclusive lifetime leases, fault/crash/reopen,
compiled initialize/inspect/export commands, Admission SPKI compatibility and
actual OTLP. It uses the same pinned Go 1.27.5 bookworm image and shares the
immutable command build. It requires proc/sys/loopback for the existing command
tests. Windows cannot replace Linux acceptance; filesystem tests do not qualify
power loss, full storage rollback or network security.

`make admission-check` requires Linux and executes all successor Admission packages
under race with a five-minute package timeout: allocation, quota, issuance,
holder stock, presentation and receiving/spend owners, including lease,
crash/reopen and concurrency tests. Compiled `ardents-next` commands exercise
holder/allocation/current-issuer/receiver operations, SIGINT with inherited stdin,
exact replay and refill, plus actual Hosting budget and OTLP checks. The checked
profile is `admission-ledger-linux`; the Docker acceptance image is
`golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f`.
Each command suite reuses an immutable executable and keeps separate mutable
roots. The common build fixture also accepts the same prebuilt artifact. The
selected profile requires Linux. These tests provide no live issuer/State, power-loss storage or whole
Network qualification.

The token-issuance-linux profile executes make token-issuance-check with the
issuance owners and the compiled CLI under race in the same pinned image.
Its complete command suite has the same five-minute package timeout as the
issuer-profile and Route profiles. This is a test execution bound; no runtime
permission, authority, transport or recovery deadline is extended.
It includes real client blind/finalize and stdlib PSS verification, opaque debit
confirmation, quota retention, journal pairs/floors, faults, crash/replay and OTLP.
CIRCL uses the populated reviewed module cache. No power-loss/rollback claim.

For the pinned Docker profiles, launch Docker inside a disposable Ubuntu
guest. Prepare the pinned image before the run. Set UTC on the outer guest
before starting each profile and pass the controlled start into the container.
The container checks that start and consumes UTC through the guest kernel.

```sh
python3 scripts/test-guest-clock.py docker run --rm \
  --env ARDENTS_TEST_CLOCK_STARTED \
  -v "$PWD:/source:ro" -w /source \
  golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f \
  make admission-check
```

Use the same reviewed module cache and inputs when selecting
`issuance-check`, `token-issuance-check` or `issuer-profile-check`.

The active `issuer-profile-linux` profile uses `make issuer-profile-check` on the
pinned Go 1.27.5 Linux image. It exercises Admission, its Issuerprofile/Issuance/Issuer children,
Issuerprofile/Signing and compiled ardents-next with real files, lease/crash processes,
race detection, actual OTLP and the prior durable token cycle. It also mutation-
fuzzes FuzzIssuerProfile and FuzzNodeIdentityPEM for 30 seconds each, two workers
and a 90-second per-target limit; caches and receipts remain outside Git. A
missing Linux/fs/flock/compiler/image prerequisite is invalid, never a skip.

Admission source boundaries are checked across all Go build profiles by
`TestSuccessorImportIsolation` and exact-package negative policy cases. The
public profile fixtures independently encode signed bytes and canonical SPKI;
ledger binding tests separately preserve Authority/Profile/Duty. The Linux
issuer regression retains a canceled debit plus simultaneous result/key close
failures and verifies released leases. These checks cover the migrated offline
cycle; they do not accept a holder stock, live issuer or token-spend engine.

### Portable Route public-boundary controls

The same Windows/Linux owner suites exercise public Prefix opening refusal
for a canceled caller and a sealed original Source before observation,
presentation or caller-owned reservation return. Public JOIN acquisition
refuses missing originals and consumes a failed attempt without an implicit
retry. Joined methods refuse original cancellation before lane I/O; actual
framing pipes retain metadata and demonstrate deadline interruption. A canceled
receiving registration leaves pre-handoff capacity with its original caller,
whose repeated Release returns it once. None of these controls supplies an
accepting authority, durable claim or recipient ACK. Genuine admitted consumers
remain the separate native TCP/TLS profile.

Portable `channel/child_queue_test.go` checks synchronous child preparation before
pipelined input, shared input/output/control accounting, header costs, retained
unread data, reserved CLOSE space and ordinary sibling progress. Its negative
control disables secondary input accounting and must fail on uncharged handshake
bytes. `channel/open_lane_test.go` also checks reservation return by a joined
parent and waiting for a return already started by Lane Finish. These are
physical ownership controls, not accepting authority or Admission substitutes.

Portable `channel/child_limits_test.go` checks complete OPEN/data/control costs,
prepaid termination, retained input, refusal before output and ordinary sibling
progress. Its session-output control independently counts OPEN, BYTES, CREDIT,
EOF and CLOSE, and proves refused frames reach neither the physical connection
nor the channel debit. A started partial write still retires its physical owner and retains
the original failure. `bootstrap/budget_test.go` separately checks that a held
terminal cannot accumulate another full burst, emission and joined disposal
never refund its debit, fractional refill survives, and copied handles cannot
multiply the actual adjacency or return another claim.

Portable `channel/session_lifecycle_test.go` cancels the fixed holder JOIN
request before output admission and while its exact physical write is held.
The cases check zero pre-admission output, canonical request bytes, the earlier
cleanup bound, joined retirement and continued sibling output. A partial
physical write still retires the original parent and retains its failure.
The native `TestRouteJoinCancellationAfterAdmission` independently retains the
irreversible spend and original selected Prefix through real TCP/TLS.

`internal/domain/node/receive/issuer_control_linux_test.go` uses genuine signed Network,
Stock, receiving spend and Hosting on TCP/TLS: four pending restricted
children retain their actual Hosting work/termination and Route allocations,
the fifth refuses before TLS/admission and
a fresh ordinary child on that same Node Carrier completes actual admission.
The consumer waits for peer TLS shutdown and the child terminal before closing
the shared Carrier. The test observes held provider capacity during pending TLS
and zero reserved capacity with four once-only bootstrap returns after join.
A causal early-return control must fail while TLS is still pending. This is
not successful bootstrap issuance. Native roots
justify this Linux test; the corresponding framing/capacity rules remain in
portable owner tests.

The same native test owner exercises direct issuer bootstrap at the genuine
Entry and its restricted inner channel at the genuine Interior on TCP/TLS.
Both retain actual Hosting reservations until joined TLS/channel termination;
neither invokes private receiving Admission. Replacing the propagated bootstrap
restriction with the ordinary value makes the Interior refuse bootstrap.
This proves Entry-to-Interior transport only: it supplies no issuer response,
verified token stock or holder retained-selection acceptance.

`TestRouteBootstrapObtainsStockFromActualIssuer` uses genuine retained
Domain-1 selection, permission-only Stock and the real receiving issuer
composition on TCP/TLS. Both bootstrap batches travel through the same
Entry/Interior lifetime; genuine `IssueCurrent` produces the result verified
by Stock. The test waits for both TLS directions and the child terminal,
then observes once-only Hosting returns. Native durable owners justify its
Linux profile. This is a network component scenario, not the complete compiled
holder bootstrap-to-ordinary acceptance sequence.

Portable transport tests preserve optional half-close, genuine negotiated TLS
exporter bytes, once-only physical Close and the original close failure.
The half-close control failed before the wrapper correction. The portable
CREDIT control separately failed when a DATA-only write deadline interrupted
an already started CREDIT; it requires original CREDIT bounds and refusal of
subsequent DATA after the correction. Earlier native issuer shutdown failures
remain in the execution ledger; these passes do not qualify the whole Route.

The shared native Route fixture creates its owners immediately. Start the
profile in a disposable guest with controlled UTC before preparing the signed
Network and Admission inputs. The signed profile and Permission validity
are checked against the guest's actual clocks, and native operation deadlines
run normally for the entire test.

Native Context physical-output fixtures live with `context_linux_test.go`;
Receiver retained-budget/physical-write oracles live with
`join_failure_linux_test.go`. Portable pool/Joined mechanics remain portable.
The exact Windows production deadcode closure documents portable functions
behind the actual native selection/receiving-root composition. Every symbol
remains reachable in Linux production. The Windows test analysis matches
its exact native-tag registry, while the Linux test analysis remains empty.
The reachability result does not qualify Windows
durable composition; the checker and its exact comparison are unchanged.

### Endpoint platform generation authentication

Initial staging requires the independent Enrollment pin and matching retained
Release floors. Replacement uses a signed candidate and the exact stopped
predecessor, refuses partial or uncertain state and retains domain history.
Selected native platform launch and replacement profiles exercise those checks
through actual systemd and socket-activated Worker lifetimes.

## Protected Endpoint platform-led pre-start native qualification

The `endpoint_platform_native` build tag selects
`tests/e2e/endpointinstalled/endpoint_platform_native_linux_test.go`
(`TestNativeEndpointPlatformPrestartTrustTransfer` and
`TestNativeEndpointPlatformStagesGeneration`). It is a real-host
qualification run under a root driver on an admitted Ubuntu/systemd manager
(systemd 249/255, `/usr/bin/busctl --system`, cgroup v2); missing privileges or
manager are an invalid environment and fail, never a passing skip. It is not a
`make quick-check` executed lane: the ordinary suite excludes the tag. It is
compile-checked-only by `make platform-installed-compile-check`, and
`scripts/check-deadcode.go` compiles it so its native-test coverage counts;
executed proof is the explicit manual root-driver run on the admitted host.

The test provisions genuine platform delivery on the real host: a dedicated
`ardents-endpoint` account (dedicated non-root UID and private GID, nologin, `/nonexistent`), an
enrolled protected candidate signed by a fixture TUF Release authority, complete
retained Release floors established through the actual initial two-target
authorization, the selected generation executable (the compiled consumer bytes,
mode 0555) and the rendered platform main unit — enrolled fixed template plus the
sole privileged F-25 `ExecStartPre` — installed at
`/etc/systemd/system/ardents-endpoint.service` and loaded by `daemon-reload`.
Immutable/trust paths are root-controlled; the declaration and Source credential
pair live below `/etc/ardents`. It then runs the actual privileged
`ardents-next platform check <manifest> <pin>` consumer against the real system
manager. The positive case obtains a fresh release-accepted program proof (the
candidate is one release newer than the established floor) and passes the loaded
platform confinement (`unit.VerifyPlatformConfiguration`). Causal pre-effect
refusals cover substituted program/unit/credential, wrong/missing account, lost
Release authority and a foreign manifest pin. Joined cleanup removes the account,
unit, trust roots and configuration.

This is component/acceptance evidence with fixture Release authority for the F-25
pre-start trust transfer on the real platform. It opens no Network State, starts
no participant and claims no Service readiness; the installed two-participant
privacy journey remains separate #391 acceptance. The transitional installation
orchestration is neither exercised nor retired here (ADR-0125 D6 gates retirement
on proven replacement guarantees).

## Source installed operator native qualification

`make network-signing-check` includes the finite
`TestSourcePreparationNativeStateCommand` scenario in Network State. It uses the compiled
command and a real unused system UID/GID in isolated roots. A mismatched
primary GID refuses before either history is created. The matching principal
accepts signed initial State and empty participation once, and a repeat
leaves both histories intact.

The `source_installed_native` build tag selects
`tests/e2e/nodeinstalled/source_installed_native_linux_test.go`
(`TestNativeSourceInstalledLifecycle`). It is a real-host qualification run
under a root driver on an admitted Ubuntu/systemd manager (systemd 249/255,
`/usr/bin/busctl --system`, cgroup v2); missing privileges or manager are an invalid
environment and fail, never a passing skip. It is not a `make quick-check`
executed lane: the ordinary suite excludes the tag. It is compile-checked-only by
`make platform-installed-compile-check`, and `scripts/check-deadcode.go` compiles
it so its native-test coverage counts; executed proof is the explicit manual
root-driver run on the admitted host.

The test provisions genuine installed Source delivery on the real host: a
dedicated `ardents-source` account (dedicated non-root UID and private GID, nologin,
`/nonexistent`), signed State/participation prepared through the actual
`ardents-next source prepare-state` CLI as that account (repeated
preparation refuses), a signed infrastructure distribution of the actual
command bytes, the explicit first pin executed by the enrolled executable
itself, the public runtime copy under `/usr/lib/ardents`, declaration and
credential inputs under `/etc/ardents`, domain roots under
`/var/lib/ardents/roles/source/`, and the rendered platform unit installed at
`/etc/systemd/system/ardents-source.service` and loaded by `daemon-reload`.
`systemctl start` then runs the mandatory privileged `platform check` as the
actual `ExecStartPre` against the loaded manager and `serve-retained` as the
fixed-account main process. The sequence proves authenticated distribution
with canonical byte oracles, clean-stop joined-cancellation report and manager
success with producer removal and exclusive State reopen, relaunch, a forward program
change to a distinct working executable authenticated against retained floors
(rollback refuses), and crash recovery: SIGKILL retains the producer, a plain
start refuses, and `source repair-retained` as the fixed account observes real
failed-unit manager facts, kernel cgroup and procfs quiescence before removing
exactly that producer; the subsequent launch serves again. Repair refuses on a
clean root and while the invocation is live; substituted program and foreign
launch pin refuse before serving. Joined cleanup removes the account, unit,
trust roots, configuration and domain roots.

This is the native installed evidence gate for the platform-led Source
lifecycle; the transitional Source orchestration is retired (#604 stage 1.6,
ADR-0125). One fixture Release authority and one operator — not independent
participants, not whole-host privacy qualification; the forward executable is
a distinct build of the same checked source.

## Introduction installed repair

The `introduction_repair_native` tag selects
`TestNativeIntroductionPlatformRepairsCrashedProducer` in `tests/e2e/nodeinstalled`.
Use a clean Ubuntu/systemd host with a root driver, cgroup v2, and free
fixed Node units and account. The test uses the compiled command, signed fixture
delivery, the real fixed unit, and the original retained histories. It kills
the installed process, repairs its sole participation fence through the public
command, compares the original file identities and bytes in the other roots,
and verifies a distinct producer on the next launch. Repair on a live or already
clean invocation must refuse.

`make platform-installed-compile-check` compiles the test. Run the binary from
`tests/e2e/nodeinstalled` with the selected Go toolchain available to the root driver.
This test covers installed Introduction repair with fixture authority.

## Protected Endpoint platform-led full-launch native qualification

The `endpoint_launch_native` build tag selects
`tests/e2e/endpointinstalled/launch_replacement_native_linux_test.go`
(`TestNativeEndpointPlatformLedLaunch`) and
`tests/e2e/endpointinstalled/launch_refusals_native_linux_test.go`
(`TestNativeEndpointPlatformLedLaunchRefusals`). Run them serially with
`go test -tags endpoint_launch_native -run '^TestNativeEndpointPlatformLedLaunch' -count=1 -v ./tests/e2e/endpointinstalled`. This is a real-host root-driver
qualification on an admitted Ubuntu/systemd manager (systemd 249/255,
`/usr/bin/busctl --system`, cgroup v2). Missing privileges or manager fail, never
a passing skip. It is not a `make quick-check` executed lane; the ordinary suite
excludes the tag. It is compile-checked-only by
`make platform-installed-compile-check`, and `scripts/check-deadcode.go` compiles
it so native coverage counts; executed proof is the explicit manual root-driver
run on the admitted host.

It proves the FULL platform-led launch chain to protected document Service readiness
for ONE dual-role (publisher+reader) Endpoint (#391 S1): genuine Network State +
live Source servers + fixture Release authority + enrolled protected candidate;
the host prepares the dedicated account, vacant roots and signed Worker resources;
`platform initialize-trust` authenticates the independent pin and
`platform stage-endpoint` seals the installed generation without a start exchange.
`endpoint prepare-history` and
`hosting initialize` prepare the genuine histories; the platform main unit (sole
privileged F-25 `ExecStartPre`) and canonical socket-activated worker units are
installed; systemd starts the participant (no root ACK); the F-25 pre-start check
transfers accepted current-program identity; `endpoint start-installed` runs the
platform-led participant; an independent fixture permission granter signs the
permission requests; the test observes the original-process administration and
application listeners (Service readiness). Causal pre-effect refusals cover
substituted program/unit/credential, wrong account and foreign manifest pin.
Joined cleanup removes the account, units, worker instances, trust roots and
configuration; the test is repeatable (`-count=2`).

The installed fixture provisions the Endpoint with different numeric user and
group IDs. The mutable roots use that UID and primary GID, and access to the
sealed generation uses the group. `inspectFixedResources` admits the platform-led main unit — its exact bytes are verified by the F-25
pre-start check and its loaded confinement/command binding by the running platform
observation (`VerifyPlatformRunning`) — while transitional Check/transition/recovery
callers keep the exact enrolled-unit comparison. Worker resources remain exactly
compared in both modes.

This is component/acceptance evidence with fixture authority for one dual-role
Endpoint reaching Service readiness. It is NOT the two-participant privacy
qualification (#391 S2: two separately admitted managers, publish/link/read over
the Carrier). The transitional guarded-start/ACK/recovery orchestration is neither
exercised nor retired (ADR-0125 D6).

The explicit `endpoint_enrollment_migration_native` profile uses the same
Ubuntu root-driver prerequisites as `endpoint_launch_native`. Build the
genuine v5 Endpoint and Custody binaries from the retained v5 revision into a
private directory as `ardents-linux-amd64` and
`ardents-custody-linux-amd64`. Record their source revision and digests.
Build and run the v6 fixture with:

```sh
sudo env "PATH=$PATH" "GOTOOLCHAIN=local" \
  "ARDENTS_ENROLLMENT_V5_ARTIFACTS=/absolute/path/to/pinned-v5-artifacts" \
  go test -tags endpoint_launch_native,endpoint_enrollment_migration_native \
  ./tests/e2e/endpointinstalled -run '^TestNativeEndpointEnrollmentV5ToV6$' -count=1
```

The original v5 program stages and boots the signed predecessor with its
original inventory. The v6 program refuses a live or uncertain predecessor
and a partial successor root. The clean v6 transition preserves the original
retained roots, refuses restarting the superseded Release, and reaches active
Service readiness on the exact new executable.

With both `endpoint_launch_native` and `document_worker_installed`, the
`TestNativeEndpointReplacementWithPublisher` driver requests an actual Text
Snapshot through the public Administration socket and requires an accepting Link.
It checks that the original publisher unit's cgroup contains the installed
Worker executable and pins the scope before signaling the original Endpoint
main process. After the Endpoint joins its own work, the platform stops the
activation sockets. The test requires a successful original exit, joined
original scopes, an empty current scope inventory and a different signed
Endpoint reaching readiness with the retained Release and domain histories.
This is real-host replacement evidence with a live Worker and fixture authority.

## Protected Endpoint NET-32 user-idle native measurement

The `endpoint_launch_native` build tag additionally selects
`tests/e2e/endpointinstalled/endpoint_idle_native_linux_test.go`
(`TestNativeEndpointPlatformLedIdle`), a real-host root-driver
measurement on an admitted Ubuntu/systemd manager (systemd 249/255, cgroup v2).
The same tag selects fresh Hosting boundary, retry history and cgroup sampling
regressions in `tests/e2e/endpoint`. That package also owns the portable
projection and sampling tests and the Linux provider-accounting integration test.
Run it explicitly, for example `go test -tags endpoint_launch_native -run
'^TestNativeEndpointPlatformLedIdle$' -count=1 -timeout=20m ./tests/e2e/endpointinstalled`;
missing privileges or manager are an invalid environment and fail, never a
passing skip. Like the sibling native qualifications it is not a `make
quick-check` executed lane and has no profiles.json entry; it is
compile-checked-only by `make platform-installed-compile-check`, and
`scripts/check-deadcode.go` compiles the tag so its native-test coverage counts.
Executed proof is the explicit manual root-driver run on the admitted host.

It reuses the full-launch stand to provision ONE platform-led Endpoint to Service
readiness and leaves it idle — no publication, no Application job — so the only
traffic is the required State/time refresh. It reserves the proportional NET-32
ceiling `floor(window*1e9/24h)+1` bytes per direction plus a separate 8 MiB
termination reserve in the live shared Hosting budget, then observes a bounded
ten-minute window at one-second cadence. The projection denominator is one host's
monotonic interval from the first fresh sample's completion to the final fresh
sample's start; the verdict requires >=600 samples, a complete monotonic
interface-counter window, `ceil(aggregate*86400/duration) <= 1,000,000,000`
projected tx+rx bytes, Hosting-ledger/interface reconciliation, whole-client
cgroup memory p95 <=512 MiB, mean CPU <=1% of one core, and a <=64 KiB State profile
(privacy-qualification.md NET-32). The product Hosting API is unchanged: the
harness reads the persisted Hosting reading (`budget.json`) and the Endpoint plus
confined-worker cgroups directly for the interface/resource reconciliation.
Memory is the sum of cgroup v2 `memory.current` in bytes (which can include
cache and kernel memory), so this component result does not establish OS RSS.
CPU is the sum of cgroup `cpu.stat usage_usec` deltas divided by the conservatively
bracketed monotonic resource interval in microseconds, expressed as a percentage
of one core. The reader checks the original Endpoint and worker directories
around each sample and refuses a changed cohort or unavailable counter. The
one-second observations cannot establish that a worker which started and exited
between observations was absent. The receipt includes the failed attempts of
each Hosting sample even if a bounded retry succeeds.

Run `TestNativeNET32ResourceScopeAndUnits` explicitly under the same tag in
`tests/e2e/endpoint` on a disposable root-driven systemd host. It compares the
sampler with raw kernel counters for real, frozen Endpoint and worker test units
and excludes a separate unit in the same slice. This is a resource sampling
check independent of the installed idle traffic measurement.

This is a ten-minute component measurement with an upper 24-hour projection — NOT
a 24-hour observed run, NOT whole-host privacy qualification, and one fixture
operator, not independent participants. Interface counters are host-wide (`lo`
includes all processes), so a sufficiently quiet measurement window is required;
non-Endpoint traffic that pushes the projection over the bound is a failed/invalid
measurement, not a pass. Both admitted lanes (22.04/249 and 24.04/255) must be
measured; a result on one lane is not a result on the other.

## Protected Endpoint two-manager platform-led launch native qualification

The `endpoint_pair_native` build tag selects
`tests/e2e/endpointinstalled/endpoint_pair_native_linux_test.go`
(`TestNativeEndpointPlatformLedPair`), a real-host root-driver qualification that
proves the platform-led launch foundation on TWO separately admitted Ubuntu/systemd
managers (#391 S2.1). One Endpoint per system manager is a fixed, multiply-enforced
contract (dedicated `ardents-endpoint` account, unit names, fixed resource paths,
preflight absence and `DynamicUser` name-hash UIDs), so the installed two-Endpoint
oracle requires two independent managers rather than two Endpoints on one manager.

The controller uses the shared process-suite host fixtures for environment
orchestration. It caches one pristine debootstrapped Ubuntu 24.04
rootfs (environment provisioning outside Git, `ARDENTS_PAIR_BASE_ROOTFS` override),
upgrades its systemd to the current patched noble release, and clones a fresh guest
per manager. Each `systemd-nspawn` guest boots its own PID-1 systemd with separate
PID/mount/cgroup namespaces and a pivoted root, sharing the host network namespace
(fixture loopback). The controller asserts each guest is a separate admitted
manager — distinct namespaces from the host and from each other, Ubuntu
24.04/systemd 255 (patched ≥ the CVE-2026-40226 `.16` fix), cgroup v2, root-owned
os-release, original manager at `/init.scope`, reachable system bus — then runs the
checked `endpoint_launch_native` full-launch qualification inside each guest
against its own original manager, using the canonical repository and toolchain
bound at their host paths. Both guests must reach protected document Service readiness
with positive and causal-refusal evidence and distinct original InvocationIDs;
passing skips are refused. Joined cleanup terminates both machines and removes the
cloned rootfs. Missing privileges, tools, platform or freshness are invalid
environments, never a passing skip. It is not a `make quick-check` executed lane;
the ordinary suite excludes the tag. It is compile-checked-only by
`make platform-installed-compile-check`, and `scripts/check-deadcode.go` compiles
it so native coverage counts; executed proof is the explicit manual root-driver
run on the admitted host.

This is component/acceptance evidence with fixture Release/Network authority for
two independently admitted managers reaching platform-led Service readiness. It is
NOT the cross-Endpoint publish/link/read journey (#391 S2.2) and NOT the whole-host
two-participant privacy qualification. The transitional guarded-start/ACK/recovery
orchestration is neither exercised nor retired (ADR-0125 D6). `systemd-nspawn` is a
qualification-environment tool on the admitted host, not a product runtime
dependency; its bounded use and patched-systemd applicability are recorded in
[dependencies](dependencies.md).

## Protected Endpoint platform-led text journey native qualification

The `endpoint_pair_native` build tag additionally selects
`internal/domain/endpoint/endpoint_journey_native_linux_test.go` (compiled together with
`document_worker_installed`), the #391 S2.2 journey harness. It reuses one unchanged
platform-led participant (`TestNativeEndpointPlatformLedJourneyParticipant`) in
`tests/e2e/endpointinstalled/journey_participant_native_linux_test.go`:
the participant receives only public signed Network material and actual
permission requests/responses over a local fixture channel, independently
provisions and platform-led-launches a dual-role Endpoint with its own random
declared Broker/Connection/Administration principals against that Network
(platform account and resources → initialize-trust → stage-endpoint →
prepare-history → hosting → platform main unit +
canonical socket-activated workers → systemd start without root ACK → F-25
pre-start transfer → start-installed platform-led → independent fixture
permission approval → original-process listeners), and exercises the
publish/read/withdraw/restart fixture commands. No private key, live owner or
accepting flag crosses managers. Both pair controllers assert the participants'
declared principals and original InvocationIDs are pairwise distinct (two
Endpoints, each with its own roots and principals). Three controllers share
that participant:

- `TestNativeEndpointRealHostPublication` proves platform-led publication on ONE
  real dual-role Endpoint installed directly on the admitted host manager (no
  container): snapshot → real REGISTER/Descriptor Store ACK → canonical accepting
  Link → withdrawal, all within the finite product publication deadlines. It is
  the real-host de-risk for the blind-token batch deadline; the cross-Endpoint
  read is deliberately not exercised (the receiving fixture requires a separate
  reader participant). Joined cleanup removes the account, units, fixed
  resources and roots so the test is repeatable (`-count=2`).
- `TestNativeEndpointPlatformLedJourney` is the single-host nspawn controller: it
  provisions two separately admitted managers (S2.1 foundation), keeps one shared
  fixture route network on the host loopback, distributes the signed Network and
  prebuilt canonical consumer/worker binaries, admits both participants serially
  and coordinates the journey. On the shared VPS the nspawn DynamicUser
  worker-activation latency can exceed the finite publication batch deadline;
  that deadline is a product bound and is not weakened to absorb it.
- `TestNativeEndpointCrossHostJourney` is the cross-host controller for two REAL
  admitted host managers. It runs as root on the reader/controller host and lifts
  `routeFixtureBindHost` from loopback to the controller's reachable address
  (`ARDENTS_XH_BIND_HOST`, verified local) BEFORE the fixture network is created,
  so the signed epoch advertises receivers the remote publisher can dial; the
  Endpoint runtime opens only outbound role connections, so no participant
  listens for cross-host traffic. It verifies the publisher→controller fixture
  path with one ephemeral probe, refuses residual installed state on either host,
  compiles the participant and prebuilds the canonical consumer and text worker
  as STATIC executables (`CGO_ENABLED=0`, no glibc forward-compatibility
  assumption across the two admitted platform releases), distributes them over
  SSH (`ARDENTS_XH_PUBLISHER_SSH`, optional `ARDENTS_XH_SSH_KEY`) and launches the
  publisher on the second real host and the reader locally. Both participants
  launch concurrently; connections are bound by the original fixture nonce and
  role, the signed Network is sent to both immediately, and permissions are
  approved serially by the fixture authority. The exchange is publish → canonical
  Link → byte-equal cross-host read → owning withdrawal → platform-led restart
  continuity on both hosts (new InvocationID, retained immutable selection), with
  distinct declared principals and original InvocationIDs, and joined cleanup
  that restores both hosts to their pre-run state (namespaced Ardents artifacts
  only; a co-hosted website's containers and fixed ports are never touched).
  It reads once after initial publication and again through the same Link after
  automatic Descriptor refresh. The Store observer verifies exactly one new
  revision, a fresh slot and recipient key, the original Publication digest,
  and refusal by the predecessor while its signed Descriptor remains valid.
  Both participants keep their original InvocationIDs through the second read
  and withdrawal. For scheduled protocol timing, use independently provisioned
  guests on the two distinct physical hosts and set their UTC positions before
  creating signed inputs. Keep the required TCP and UDP path between the guests.
  Missing privileges, tools, residual state or an unreachable
  fixture path are invalid environments, never a passing skip; the
  finite publication and bootstrap deadlines require a quiet controller host
  (concurrent heavy load is an invalid environment for the timing-sensitive
  exchange, not a reason to widen a product bound). It is not a `make quick-check`
  executed lane; the ordinary suite excludes the tag. It is compile-checked-only
  by `make platform-installed-compile-check`, and `scripts/check-deadcode.go`
  compiles it so native coverage counts; executed proof is the explicit manual
  root-driver run on the admitted host.
  To avoid packaging a compiler and module cache inside a disposable reader
  guest, the driver can use the same independently built static `journey.test`,
  `ardents-next`, `ardents-document-worker` and `ardents-worker-lifetime` under `ARDENTS_XH_PREBUILT_DIR`.
  Supply their external digests as `ARDENTS_XH_PARTICIPANT_SHA256`,
  `ARDENTS_XH_ENDPOINT_SHA256`, `ARDENTS_XH_WORKER_SHA256` and
  `ARDENTS_XH_LIFETIME_SHA256`. The controller verifies all four pins before
  it starts either installed participant.

- `TestNativeInstalledEndpointPermissionRollover` uses the same two disposable
  host managers and controller with `ARDENTS_XH_ROLLOVER_CARRIER` set to the
  selected TCP/TLS or QUIC Carrier. Run each Carrier in a fresh pair. The
  controller selects the next UTC hour that leaves seven minutes for cold
  installation and initial admission, using its guest clock after staging the
  binaries. It positions both guests seven minutes before that boundary, creates
  the signed Network inputs and starts the Publisher as soon as both participants
  have their initial Permissions. The Reader connects with the original Link
  35 seconds before the boundary, or as soon as the Link is ready if later.
  The first payload must still arrive before the boundary. The test pauses the
  Publisher after its first bounded payload prefix and verifies that both
  original JOIN side admissions and original absolute deadlines were
  established in the preceding window. After the boundary, the same CLI stream
  sends a second bounded portion from its existing reserve while the fresh
  Permissions are still pending. The controller then approves the original
  participants' exact requests with the independent fixture authority, checks
  acceptance by their original InvocationIDs, and releases the rest of the file. The
  receiving oracle compares original side identities and deadlines at refill,
  and the driver checks delivered size and SHA-256, successful Terminal and
  release of the paid JOIN reserve. The original hour of the physical hosts
  does not enter this test.

Supporting product defect repair (same change): the fixed worker
inherited-descriptor audit (`internal/application/filetransfer`) admits and
CLOSES a manager-passed resource-control descriptor of the worker's OWN unified
cgroup — systemd 255 hands `cpu.max` to a resource-limited service without
close-on-exec (default behavior for units carrying MemoryMax/TasksMax; systemd 249
passes no such descriptor). The audit identity-verifies the kernel-resolved
`/proc/self/fd` target against the `/proc/self/cgroup` `0::` placement and a fixed
resource-control allowlist, refuses every other surviving descriptor (including
own-cgroup migration/lifecycle surfaces such as `cgroup.procs`), and closes the
admitted descriptor so no control authority survives admission. Causal unit tests
cover the path/name policy matrix and the inherited-descriptor positive/refusal
cases. The confinement contract amendment is recorded in
[application-confinement](../technical/application-confinement.md).

Supporting restart-continuity repair (same change): the platform-led permission
handover is invocation-scoped. A fresh invocation erases its volatile holder, so
`endpoint` bootstrap first retires the prior invocation's endpoint-owned regular
handover (response before request) under the same private-parent integrity checks,
then publishes its own fresh holder request; the external fixture authority
re-approves it and the participant reaches Service readiness again under a new
InvocationID with the retained immutable selection and durable floors. Retirement
grants no authority and revives no preceding allocation (the durable presentation
journal retains every prior spend); a foreign/partial/substituted handover is
retained as a refusal and never removed, and the within-invocation
exact-retry/never-replace publish rule is unchanged. Causal unit tests cover the
restart retire+fresh-publish positive, first-boot no-op, response-before-request
ordering, and foreign-mode/symlink/parent-replacement/cancellation refusals. The
journey participant re-grants both roles over the fixture channel on restart and
both controllers serve the interleaved re-approval before asserting the new
InvocationID. The owner contract is recorded in
[endpoint-service-runtime](../technical/endpoint-service-runtime.md).

This is component/acceptance evidence with fixture Release/Network authority for
two independently admitted real host managers performing the protected-text
journey. It is NOT the whole-host two-participant privacy qualification. The
transitional guarded-start/ACK/recovery orchestration is neither exercised nor
retired (ADR-0125 D6).

## Local Target Link ownership

`make endpointstream-private-input-check` uses the real Linux command under two
unprivileged numeric UIDs. A mode-0600 Target Link owned by one UID reaches the
local dial for its owner; the other UID receives the private-input refusal
before dial. Linux root with chown and UID/GID switching is required; missing
capabilities fail the selected profile. This is local access and diagnostic
ordering evidence, not a claim against privileged or same-UID processes.

## Private Permission delivery

Linux tests check the effective owner and access on the staged file, the exact
existing file on retry, refusal on a conflicting destination, and refusal before
prompting for Vault credentials when a protected output cannot be created.
The operator supplies storage that enforces those permissions.

## Bounded Authority Custody native lane

`make custody-check` requires Linux, Go 1.27.5, a race-capable compiler,
private actual filesystem with flock/hardlinks/rename/directory fsync, a PTY
and the fixed 256 MiB Argon2 workspace. It exercises the new encrypted Custody
owner and real Allocation, original Close/cancel/join, canonical envelope vector,
native RLIMIT_FSIZE partial write, native floor failure and exact authenticated
pending-successor reopen, quarantine export/restore/purge and canonical built
terminal Admission and Service commands. The registered Linux Service Custody
process scenario builds genuine `ardents-next` request/acceptance and no-echo
`ardents-custody` creation/issuance, with independent public verification and
signature-byte oracle. Service fault controls cover real partial writes, floor
failure after successor publication and exact pending completion after expiry.
These cases do not qualify live Publisher/Connection or installed Service.
Official exact-version Argon2
vectors run too. Unknown prerequisites fail; reconstructed torn/missing journal
states are explicitly distinct from syscall fault controls.

The new package belongs to the existing deterministic and derived race
inventory; `tests/e2e/service` owns its compiled PTY consumer under process.
Native Windows command/PTY checks add development evidence, not a Windows or
Ubuntu supported Vault permissions/crash/power-loss profile. One fixed-profile
vector verifies 256 MiB derivation, not weakest-host performance qualification.
No fixture root signing or old backend supplies successful new Custody behavior.

## Original Direct-Origin Source development profile

`make source-process-check` separately runs the registered `source-process-linux`
profile using independently pinned canonical command and `node_process_native`
race command/resource binaries. `scripts/node/run-source-native.sh` requires exact
discovery and executed cases. Its driver remains outside measured leaves; use the
same external shared lock in the native development recipe, with a predeclared
finite schedule and before/after source/artifact/config/actual-stand identities.
The actual Source command serves independently prepared signed Epoch evidence
through new Source clients. LATEST/BY_DIGEST canonical bytes and materialization
verification, causal authentication/network/digest/index refusals and original
joined State reopen are distinct assertions. Separate original Source resource
controls exercise placement/caller, descriptor evidence, memory pressure and
retained failure without revival; actual established CPU pressure is required.
Unchanged State/duty owner suites supply ADR-0118 blocked handler, A→B→C,
expiry/cap/uncertainty/recovery and foreign-producer controls only on matching
source. Command failure fixtures isolate error retention and join ordering,
never successful authority. Missing prerequisites or overload evidence fail.

Source's strict plan tests reject short/overlong trust arrays, unknown or mixed
acquisition/clock inputs, duplicate fields and trailing JSON. Real-State failed
readiness output verifies guard removal and exclusive root reopen only after
joined Close; original output and Wait/independent Close failures retain their
own causes. Native pipe backpressure/peer loss has a finite output refusal.
Unavailable physical Close emits a bounded failure notice while retaining the
original custody and waiting; it cannot report joined completion from timeout.

`TestServingSourceRetainsRootThroughGuardRemoval` holds the original State-owned
clock seam at actual guard cleanup after the real listener has joined. A second
real serving State must refuse the still-owned root; after original cleanup,
a new serving State opens with its own live guard. This is a causal exclusive
custody control, including prevention of an older Close removing a successor's
guard. No new production mutation interface or second time authority is added.

The blocked READY pipe cancellation control requires the original caller cause,
not an output timeout or a nil-Wait background failure. A separate failure fixture
latches an original process error during failed output and requires both causes
through physical State Close. After joined State users, composition reads only
Guard's retained refusal under its already-denied original context, then closes
process pins; its own exact retirement notice is not an independent failure.

### Forwarding local protection during held authority

`internal/domain/node/runtime`'s `node_process_native` component test
`TestForwardingNativeLocalProtectionDuringHeldAuthority` requires its own actual
sole-process cgroup-v2 leaf under the unchanged Forwarding process envelope,
including GOMAXPROCS=1 and the exact CPU/RAM/PID/FD limits. Build with `-race` and
run through the common development lock. It opens genuine Guard and participation
owners, holds a foreign refusal, and introduces an actual Go placement violation.
Local denial must cancel the original owner while the foreign borrower remains
held; restoring placement cannot revive it. Original readers and native owners
join before disposal. This is a component proof, not authenticated State, Route
success, Node domain completion or installed qualification. Missing native
prerequisites fail the selected profile; they never skip it.

The former `network_signing_native` Forwarding startup-file observation controls
(`TestForwardingStartupFilesNative*`, `BenchmarkForwardingStartupFilesNative` and
`TestStartupOriginalFileCannotReviveAfterBytesAndMtimeRestoration`) retired with
the transitional `installation/forwarding` orchestration (#604 FJD stage D,
ADR-0125). The platform-led runtime independently binds its exact retained
program bytes; the retained node-domain local-protection control above remains
required.

### JOIN offline public artifact custody

The Linux `network_signing_native` profile tests JOIN in
`TestNetworkSigningInfrastructureRoleInventories`. It runs the same-source
compiled `ardents-next` and compares independent public descriptor and inventory
bytes. Foreign resources, changed bytes and foreign roles refuse. Native
preparation requires root, protected original ancestors and a writable workspace.
The shared native tests also cover canceled writes, original inode checks and
partial-output adoption refusal. The separate JOIN Release tests pin both
programs and execute the Control purpose-specific signer.

PR matrix delivery preserves each selected package/pattern/race group, its
existing16-test ordinary bound, two-test expensive Endpoint bound and dedicated
observation cell. The [GitHub matrix limit](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#jobsjob_idstrategymatrix)
is256 jobs. Larger selections place consecutive unchanged groups into at most256
jobs, with six minutes of outer envelope per group and no more than60 groups
per job. Each original group still has Go's five-minute timeout plus the original
330-second external bound and ten-second final kill interval; the job envelope
is their aggregate, not extra time for an individual group. Parallelism remains16.
Every selected group executes once in a successful run, including compilation
entries, fuzz seeds, race flags and diagnostic-parser prerequisites in any batch
position. A failed/interrupted group fails its job before another group starts
on that runner; other jobs retain independent completion. Each group's raw log
and failure classification remain distinct. This changes CI delivery geometry,
not product authority, protection, test selection or the pre-integration gate.

The in-process Admission Custody command receipt/debit test uses a private
`testing/synctest` clock so a wall-clock hour transition cannot substitute an
expiry refusal for its intended output-failure boundary. Genuine crypto, journal
and file operations remain unchanged. The same test explicitly advances to the
next hour and requires refusal, no success receipt and the unchanged original
allocation generation. Native/installed qualification retains its real clock.

### JOIN offline Release production

The existing root-controlled `network_signing_native` profile additionally selects
`TestJoinPreparationNativeInitialReleasePurposeAndKeyCustody` and
`TestJoinPreparationNativeForwardReleasePreservesRootAndRaisesFloors`.
After the #604 FJD stage D signing cutover they require independently pinned
actual static canonical `ardents-next` and offline Release programs through
`ARDENTS_JOIN_NEXT_PROGRAM` / `_SHA256` and `ARDENTS_INFRASTRUCTURE_RELEASE_PROGRAM` /
`_SHA256`. The tests use the embedded unit template and run the actual JOIN key, public-plan and
initial/forward-signing commands; they verify five distinct private/public
keys, ordinary three-of-five metadata signatures and exactly two target
purposes, and refuse foreign plans and a substituted actual Control executable.
The forward-release control retains one exact initial Root and increases each
signed metadata version and reference across three successive versions;
same-version predecessor and different-key controls refuse before creating
metadata or diagnostic history.

The former `TestJoinPreparationNativeActualBuildRecordsAndPublicPlan`
build-records control and its `prepare-join-release-plan.py` public preparer
retired with the transitional JOIN orchestration (#604 FJD stage D, ADR-0125):
their controlled two-execution records bound the old `ardents-node` program.
The shared candidate builder `build-forwarding-candidate.py` remains the
build-scope reference for the retained JOIN/Descriptor cohorts; a new-path JOIN
candidate build and release plan builder is a separate follow-up.

The controls verify genuine fixed-purpose Root/Targets signatures, exact Node
and JOIN commitments, five original private keys, unchanged Root through two
strict forward successors and linked increasing metadata versions. Foreign
purpose/descriptor/program, changed keys, non-forward predecessor and
existing/partial outputs refuse. Actual cancellation plus descriptor Close
after signing, file birth and commit retain both causes and no successful
result. Source/Forwarding key-birth regressions exercise the same extracted
physical factory. No Role, first pin, native Startup, domain retirement or
installed replacement is supplied by these tests.

The Source key-factory regression retains its separately pinned expiry observer
and genuine private native-preparation stand. Its signed fixture Timestamp has
one minute of validity to cover canonical signing, retained verification and
inventory I/O before the first outside observation. Both actual pre-expiry and
post-expiry decisions, both wrong-phase refusals and unchanged floors remain
required; no supplied reference time or product timeout replaces that crossing.

### Finalized native QA controls

The former `TestJoinBirthsNative*` original journal/birth controls,
`TestJoinPreparationNativeInitialStoppedAndIndependentHistory`, the JOIN
known-born Hosting preparation scenario and the separate `join-installed-linux`
profile (`make join-installed-check`, `join_installed_native`,
`JOIN_INSTALLED_TEST` protected-startup/pair, forward-replacement and
replacement-recovery journeys) retired with the transitional JOIN orchestration
(#604 FJD stage D, ADR-0125). The platform-led JOIN lifecycle owns installed
qualification; see `TestNativeJoinPlatformInstalledLifecycle` in `tests/e2e/nodeinstalled` under the
`join_platform_native` build tag and the retained repair mechanism. The ordinary
fixed manager grammar still admits only the JOIN object on the retained
read-only JoinRuntime vocabulary and rejects every other Node/Source object and
all jobs, even when another role's job flags are supplied.

Finalized native development QA may retire duplicate raw cases and archived ELF
payloads only after original scope/resource joins, a fresh zero-reference scan,
and complete non-executable evidence preservation. The separate root-private
`history-dispositions` registry pins the immutable original case-history record,
actual cleanup receipt and old/new archive disposition receipts. Historical
verification stays historical; the disposed archive is not relabeled original.
Missing disposition, changed proof, reappearing raw path, unfinalized case and
recycled case name refuse allocation. Every allocation still runs the same fresh
batched equivalent-path/native reference scan, including disposed path names.
Retained cases still require all original proofs and current native observations.

### Descriptor-role offline public preparation (retained signing cutover)

The transitional Descriptor offline request/plan/template preparation, the
root-only `ardents-node descriptor inspect-inputs` preflight, the
`TestDescriptorInputsNative`/`TestDescriptorBirthsNative` controls and the
`ARDENTS_DESCRIPTOR_PREFLIGHT_NATIVE`/`ARDENTS_DESCRIPTOR_NODE_PROGRAM` pins
retired with the transitional orchestration (#604 FJD stage D, ADR-0125).
`descriptor prepare-template`/`prepare-request`/`prepare-plan`/`prepare-hosting`/
`prepare-state` were removed. The headless process profile exercises the
removed preparation routes on the exact Control binary and checks exit 2,
empty stdout and preservation of input and output paths.
The canonical unit template is `internal/host/systemd/infrastructure.service.in`.

The `make network-signing-check` profile executes the real `ardents-next
infrastructure` command for the Source and Node role inventories. Descriptor
uses the same public preparation mechanism with its own fixed inventory.
The shared tests cover exact native inputs, late inventory changes,
output metadata changes and partial-output refusal. The offline signed
Descriptor chain keeps separate pinned executables for public preparation
and purpose-bound Release signing.

### Descriptor initial/forward Release signing (retained)

`descriptor-forward-release-linux` runs `make descriptor-forward-release-check`
(`TestDescriptorPreparationNativeForwardReleasePreservesRootAndRaisesFloors`)
on the root-controlled canonical artifact stand. It pins
`ARDENTS_INFRASTRUCTURE_RELEASE_PROGRAM`/`_SHA256` and the static
`ARDENTS_DESCRIPTOR_NEXT_PROGRAM`/`_SHA256`; the canonical platform unit template
comes from `internal/host/systemd/infrastructure.service.in`. The initial/forward chain proves unchanged
initial Root bytes, strictly raised Targets/Snapshot/Timestamp floors, exact
purpose and wrong-predecessor/key refusal. The initial Release-purpose/key-custody
control (`TestDescriptorPreparationNativeInitialReleasePurposeAndKeyCustody`)
remains in the same signing profile; the former
`TestDescriptorPreparationNativeActualBuildRecordsAndPublicPlan` build-records
control and `prepare-descriptor-release-plan.py` retired with the orchestration.
These are offline signing controls, not installed or independent-builder claims.

### Executed offline Release-signing chain and Source initial preparation (#773)

`make network-signing-check` executes the previously compile-only initial/forward
Release-signing chain in `internal/domain/release/infrastructure/signing` as selected
legs (proof-integrity #773, D6 pattern): the Forwarding and JOIN
`InitialReleasePurposeAndKeyCustody` and `ForwardReleasePreservesRootAndRaisesFloors`
controls, and the Descriptor and Source `InitialReleasePurposeAndKeyCustody`
controls. The Descriptor forward twin keeps its own
`descriptor-forward-release-check` lane. These legs require the same-source static
`ARDENTS_INFRASTRUCTURE_RELEASE_PROGRAM`/`_SHA256` signer plus the role-specific
static `ARDENTS_FORWARDING_NEXT_PROGRAM`, `ARDENTS_JOIN_NEXT_PROGRAM`,
`ARDENTS_DESCRIPTOR_NEXT_PROGRAM` and `ARDENTS_SOURCE_NEXT_PROGRAM` with their
`_SHA256` pins, on the root-controlled protected-ancestor stand; the canonical platform
unit template comes from `internal/host/systemd/infrastructure.service.in`. They are offline
signing controls, not installed or independent-builder claims.

The same profile checks `TestReleaseKeySetNativeInterruptedCustody` in the
private key publication owner. An interrupted directory join retains both the
original cancellation and the physical failure. The compiled-command receipt
test separately checks all four fixed roles against the actual private files
and refuses a second invocation on each occupied output.

The same target also executes
`TestSourcePreparationNativeInitialNetworkAndNonrootState`
(`internal/domain/node/provisioning`): genuine initial Source key/plan/Record/Epoch
preparation through the pinned `ARDENTS_INFRASTRUCTURE_PROVISION_PROGRAM`, then
actual nonroot State acceptance in an OS child with numeric UID/GID199 under a
separate root-owned 0755 `ARDENTS_SOURCE_STATE_FIXTURE_PARENT`. A prepared root is
not automatically adopted and initial participation is retained. This is offline
preparation evidence, not an installed Source account/unit or Startup/serving
qualification.

### Worker inherited-descriptor audit (executed, #773)

`make worker-descriptor-audit-check` (`worker-descriptor-audit-linux`) executes
`TestVerifyWorkerDescriptors{ClosesManagerCgroupControl,IgnoresCloseOnExecForeign,RefusesForeignAuthority}`
(`internal/application/filetransfer/worker`, `document_worker_installed`) against a real
unified cgroup v2. The audit replaces process stdio with the fixed worker's
inherited socket/null shape, opens the caller's own-cgroup `cpu.max`, and proves
the manager-passed resource control is verified and closed, foreign authority
(own-cgroup migration surface/directory, foreign regular file, foreign local
socket) is refused, and a close-on-exec foreign descriptor is ignored. It needs
only the caller's own unified cgroup placement and a clean descriptor table — no
root, installed worker or Service — and is compile-checked cross-platform via
`installed-tag-compile-check`. The pure path/name policy remains separately
covered by `TestManagerCgroupControlTargetPolicy`.

### Installed Endpoint latency qualification

The cold/warm latency pair uses `TestNativeEndpointColdWarmLatency` in
`internal/domain/endpoint` alongside `TestNativeEndpointColdWarmLatencyParticipant`, selected by `endpoint_launch_native`. The driver requires
a real Ubuntu/systemd host, `/usr/bin/busctl --system`, a loaded
`ardents-endpoint.service` qualification unit and a platform-led installed root.
`make platform-installed-compile-check` compiles the pair. An explicit native
root-driver run provides executed evidence.

The Source replacement-cut test for the retired `installation replace-source`
command was removed. The maintained installed Source process profile covers
stop, forward program change, startup and failed-unit recovery through systemd.

### Descriptor Store retained history and repair

`make descriptor-store-retained-check` runs the live Store owner against an
explicit Linux root-controlled TMPDIR and root-controlled ancestors. It checks retained
signed history, refusal of
missing or uncertain history without creation, bounded stage repair after all
committed floors validate, exclusive lease and joined original users. The
profile rejects missing native prerequisites and grants no installed, Release
or original-retirement evidence. The unused stopped Store inspection and its
separate numeric-principal observation are retired; no runtime fallback is
introduced.

### Descriptor retired installed orchestration lanes

The former `descriptor-initial-stopped-linux`, `descriptor-startup-linux`,
`descriptor-publish-linux`, `descriptor-restart-linux`,
`descriptor-replacement-linux`, `descriptor-recovery-physical-linux` and
`descriptor-recovery-linux` profiles and their `make` lanes retired with the
transitional Descriptor orchestration (#604 FJD stage D, ADR-0125). The
platform-led Descriptor lifecycle owns installed delivery; its retained native
evidence is `TestNativeDescriptorPlatformInstalledLifecycle`
(`descriptor_platform_native` installed gate), the `TestNativeDescriptor*`
workloads in `descriptor-process-linux` (`make node-descriptor-check`,
`node_process_native`, SHA-pinned `ARDENTS_NODE_NATIVE_COMMAND`/`_TEST`/
`_RESOURCE_TEST`), including the retained-lifecycle/SIGKILL evidence in
`TestNativeDescriptorRetainedLifecycle`. The readiness oracle is the authenticated listener (`listening` event / TCP dial),
never publication readiness; genuine publish/lookup is separate workload
evidence. These component/acceptance gates are not independent participants,
whole-host privacy qualification or bootstrap acceptance.


Installed participant composition tests live with `internal/domain/endpoint`.
The permission adapter tests exercise real exclusive creation, exact repeat,
foreign bytes, parent substitution, cancellation and response-file custody.
Participant controls refuse canceled startup before filesystem/progress effects,
keep Reader-only grants separate from Publisher declarations, and reject lost
original preparation before private Source reads. Existing command/installed
harnesses continue through the same `ardents-next endpoint start-installed` caller;
these component controls alone do not qualify the two-manager installed journey.


Holder-session behavioral controls live in `endpoint/session`: missing sealed
Execution provenance refuses before Stock transfer or Route/Publication effects;
preparation and live action sets remain distinct; a held real pipe close delays
parent closure, and every injected physical failure survives exactly-once repeated
Close. This last test isolates cleanup ordering, not accepting domain authority.
The existing genuine signed-State/Stock/Hosting/TCP holder and compiled-console
harnesses call the moved implementation. `route_composition_linux_test.go` adapts
only test-local names to those genuine handles, retaining original registration
objects for cross-domain tests. Installed worker/Service qualification still uses
its separately selected environment; a portable refusal cannot replace it.

### Cold installed Endpoint pairs

The opt-in [cold lab](../../.github/workflows/cold-endpoints.yml) uses
`[cold-kvm]` on the candidate branch. It first requires one healthy pair on
each Carrier, then 16 per Carrier, then 64 per Carrier in separate waves.
Each pair has its own two fresh Ubuntu guests, system managers, closed
socket-pair link, Endpoint installations, automatic Authorization and relay
journals. Only the test distribution is shared within a runner. The signed
fixture uses disposable keys and the pinned guest time. It supplies no
Admission stock. No pair uses another pair's Authority or physical budget.

Each loaded wave schedules four pairs per runner. The runner must observe
each guest's launch line within two seconds of the common runner UTC target,
before the test starts provisioning either Endpoint. This measures concurrent
cold journeys, not simultaneous first token presentation. There is no
cross-runner clock accuracy claim. A missed window fails the stage. An
incomplete stage cannot establish the next load level. Each pair must pass
`TestNativeInstalledAutomaticAdmissionFile` including 33 MiB content
verification, original JOIN refills on both sides, both participant joins,
positive JOIN Hosting usage and zero reservations. Only bounded counts and
failure stages leave the runner. The guests share runner hardware. This is
separate from dedicated physical hosts and from the prepared provider cohort.

### Synchronized installed Service readers

The optional [KVM profile](../../tests/qualification/service-readers/check.sh)
runs from the repository root with Bash, a Carrier (`tcp-tls` or
`quic`) and a budget profile. The `base` control retains 100 MiB. The
`shared` control uses the installed journey formula of 100 MiB plus 20 times
the combined offered payload, rounded up to MiB (725 MiB total). Each runs
in a separate guest and must pass independently. Both count receiver
reservation refusals and accepted and denied JOIN presentations.
The `provider` profile uses a single 6400 MiB journal (100 MiB per offered
pair pooled before startup), reopened after all cleanup to check measured
use, available bytes and zero held bytes. The `[provider-kvm]` marker selects
this profile alone, with three fresh guests per Carrier. All six jobs must
pass in the same attempt. A retry remains a separate result. This series
cannot qualify either separate-root control. It requires an Ubuntu amd64 runner with KVM access and the VM tools
from `make tools-install TEST_VM_TOOLS_ONLY=1`. The KVM guest uses the runner CPU model and a read-only virtio seed disk.
The guest driver has a dedicated serial port separate from the boot
console and login prompt. Both logs stay on the disposable runner.
The Service driver verifies and reads
its files on the mounted seed directly. Failure to start the cohort within
180 seconds fails the job. The full guest deadline remains 2100 seconds.
The Service readers workflow
also accepts an explicit `[service-kvm]` commit marker on the candidate branch
before manual dispatch becomes available. It has no release or gate authority.

A disposable four-vCPU guest runs one Endpoint test process under the packaged
confinement with private temporary roots and separate installed worker jobs.
The guest validates loopback before confinement. Each of 64 pairs prepares
its own Network, stock and receiver set on that shared interface. Only the
base and shared controls use independent Hosting journals. Publication concurrency is four. All Readers start together after
publication. Both sides must authenticate within a 25-second cohort window
from the first authenticated pair before any Application request proceeds.
Reader setup retains its 60-second bound. Each pair verifies 512000 response
bytes, independent terminal completion and joined cleanup. A missing pair,
guest result or test failure fails the profile. Only aggregate counts leave
the runner. Error counts measure matching journal lines and may overlap.

This measures prepared Reader concurrency in one guest. Cold simultaneous
issuance, separate installed Endpoint managers, managed line isolation and
sustained refill throughput require separate evidence.
