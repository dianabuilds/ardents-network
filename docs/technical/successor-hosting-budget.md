# Independent Hosting budget

This bounded successor slice reuses the maintained Hosting arithmetic and
durable transaction semantics described in network-route-node.md and
private-admission.md. It grants no admission, token or network authority.

Installed Endpoint file transfer uses no provider journal. Forwarding and JOIN relays opt in by declaring their provider root and reservation bounds together. An explicitly configured budget must reopen successfully before service. Removing or losing a journal never switches a configured relay to unmetered operation.

The `internal/domain/hosting` owner provides Initialize,
Open, Observe, Sample, Reserve, Close and Reservation.Release. Policy, Traffic and
Observation retain finite provider-period bounds and separate Tx/Rx counts.
Open measures and commits current counters before returning the runtime handle.
The observe command binds the period directory and runs one Sample with the
caller's context. Cancellation can end the lease wait or prevent a new write.
Once the write begins, Sample waits for commit and cleanup before returning.
Sample shares confirmed persisted observations up to one second old. Under the
exclusive lease it checks for an unfinished write, syncs the period directory
and reads back the journal before reusing a measurement. A visible
`budget.pending` makes subsequent operations and reopen return
`ErrUncertain`. The observe command reports `storage-uncertain`.
There is no global in-memory cache or process/cgroup placement. Reservations
always measure fresh counters.

Within one process, ordinary Budget handles pinned to the same directory
queue by device and inode. Only the kernel lease grants journal access.
Queueing and acquisition share the original one-second wait. After acquiring
the lease, the first transaction can claim up to 15 already waiting ordinary
transactions in order, without waiting for more. Sample is a separate barrier.
No queue survives its last participant. Managed periods keep their own lease.

Each participant measures fresh counters. Before any reservation change, the
group checks continuity across those independent readings. A failed reading
stops the group before mutation and preserves the valid prefix of usage.
The latest reading bounds every admission. Each callback still checks its own
cancellation, deadline, original authority and coverage against the preceding
changes. A refused reservation cannot spend available capacity. The group
commits a single final image, retaining the original pending file, sync,
rename, directory sync, confirmation and lock release requirements.

A waiting caller can withdraw before selection. Once selected, it joins the
result even if canceled. An ambiguous commit or unlock fails the entire group.
No handle is published on that failure. A return that began mutation remains
sealed. A confirmed but canceled reservation follows the ordinary joined
return path. A crash can retain unused coverage and never authorizes a refund.
The period format, watermark, sample age and termination coverage are unchanged.

Fresh roots use ardents-hosting-budget-v1 and budget.pin, budget.lock,
budget.json and budget.pending. Old period roots refuse without effects;
legacy readers cannot consume these roots. Initialization never replaces a
directory. All processes must share one root for one allowance. Lost handles
retain their reservations; no reset, refund recovery or automatic migration is
provided. Explicitly separate test roots are not multiple production allowances.

Linux `OpenInspection` supplies a separate root-only, finite, read-only lifetime
for complete existing history. It independently holds the original numeric
principal, directory/ancestor and three file identities, exact policy commitment
and existing exclusive allowance lease. Only canonical committed history with
zero retained reservations is inspectable; missing lock/pin/state, pending or
unknown files and uncertain history refuse without creation or repair. The
shared canonical byte decoder owns the same policy/checksum/floor validation as
ordinary runtime opening. Inspection does not call runtime observation, measure
or charge new traffic, reserve capacity, return a reservation, or lend a Budget.
It is historical observation, not current capacity or installation permission.
Check reobserves original bytes/native identities and whether the retained filesystem is writable;
real failure permanently denies that lifetime. Close seals local admission before
joining its original readers and physical closes, returning the allowance lease
last and retaining late failure/cancellation. No timeout or process-exit claim
can clear an unresolved durable reservation.

An Installation-created empty directory is not an absent fresh root:
`Initialize` still refuses it. Deleting and recreating that directory would lose
the original installation birth. Installed preparation must preserve the exact
original directory, independently prove its fresh birth, and durably exclude a
second initialization outside the Node-writable allowance root. Copied inode or
policy facts grant no installation permission. Hosting retains policy,
measurement and budget-file creation; Installation retains birth admission,
one-use preparation and start admission. A partial preparation cannot be retried
as a fresh allowance. Successful initialization includes actual directory close;
a late close failure retains the uncertain result even after durable readback.

`InitializeFiles` is the Linux-only file-creation effect for that installation
composition. It borrows the original empty native directory, validates the
policy and real counters, creates every period file exclusively, and returns
only their original native birth observations. Those facts grant no installation
permission or live budget; the caller matches each actual descriptor before
ownership delivery and joins its own directory. The temporary pending record
survives an incomplete initial file write; an inserted `budget.json` is never
overwritten. `Policy.Validate` checks only a declaration. Both ordinary `Open`
and the absent-path `Initialize` retain their existing refusal boundaries.
An installation result file or fully written preparation transcript still grants
no completed preparation while its separate original blocker remains. Actual
cancellation and late native close errors retain that blocker and cannot be
cleared by another initializer.

The command exposes `hosting initialize --config PATH` and
`hosting observe --config PATH`, optionally followed by a numeric loopback
collector URL. Configuration is a bounded regular file of at most 16 KiB with
exact fields and no duplicates. Initialization takes the root and policy.
Observation takes the root. Roots are canonical absolute paths.
An unsupported platform refuses before reading config or touching storage. The
reservation lifecycle is compiled with the Linux owner that measures and
commits the native provider-period budget.

Observe returns local used/reserved/remaining byte counts and protect/drain.
The command uses Sample and includes observed_at and valid_until. A snapshot
is diagnostic evidence, never permission to start work.
Other results and diagnostics disclose only operation, phase and finite outcome.
OTel exports fixed operation/phase/outcome and duration, never root, provider,
interfaces, boot identity or counters. Existing local-only collector limits and
bounded export/shutdown remain binding; collector failure changes no budget
result. Observation counts whole named interfaces, not attributed useful bytes.

Acceptance requires arithmetic and continuity cases, shared-process concurrency,
release ambiguity, actual filesystem failures, crash retention, real Linux
counters and compiled initialization and observation, refusal of both foreign
formats and OTLP privacy. The Hosting owner exercises SIGINT release and
SIGKILL retention across real processes. Run the registered Linux
`make hosting-check` profile and the ordinary repository gates. Missing Linux
prerequisites fail. These cases qualify the Hosting component and CLI.

## Command growth policy

`cmd/ardents-next/hosting.go` owns arguments, rendering, finite command
composition and OTel setup. `hosting_config.go` in the same package decodes
the bounded, exact JSON declaration into a root path and Hosting Policy. Budget rules,
durable state and reservation correctness stay in hosting; none may depend on
command syntax, output or the collector. The current hold wait is one command
scenario, not a general workload runner.

Extract a responsibility-named operation owner when a second non-test consumer
needs the same lifecycle, or when a scenario coordinates multiple state owners,
recovery or independent child work. Move the whole lifecycle with its acceptance
tests, leave a thin command adapter and register exact imports and a real caller
in the same change. Do not create speculative application layers or packages
called common/util. File length and number of verbs are navigation signals,
not numeric splitting rules. Each added verb must review this responsibility
boundary before implementation; configuration and rendering remain in cmd.

## Operator inputs and results

The initialize object has exactly root and policy. Policy fields are provider,
start, end, unit, quantity, directions, interfaces, initial_used_bytes and
low_watermark_bytes. Dates are RFC3339 timestamps at whole-second precision;
the period must contain the initial observation. Units are B, MB, MiB, GB, GiB,
TB or TiB, with checked conversion. Directions are tx, rx or tx+rx; interfaces
are a distinct list of one to sixteen actual names. Initial use is a retained
floor, never an allowance added on reopen. Low watermark is positive and less
than the total allowance. Provider text is local operator metadata only.

Observation uses `{"root":"/absolute/private/budget"}`. Run
`ardents-next hosting observe --config /private/budget-observation.json` and
append `http://127.0.0.1:4318` when explicitly selecting that collector.

Stdout uses operation, phase, outcome and, for observe only, observation
(UsedBytes, ReservedBytes, RemainingBytes, Protect, Drain), observed_at and
valid_until. Stderr emits terminal operation, phase, outcome, and telemetry.
Outcomes are completed (exit 0), canceled (130), invalid-input/output failure
(2), budget-exhausted, budget-unavailable,
unsupported-platform or storage-uncertain (1). An expired period can still be
observed as Drain, but admits no reservation. Ambiguous state never produces a
usable reservation or an automatic retry of a potentially committed refund.


An explicitly selected collector must be an HTTP URL with a numeric loopback
address and a port from 1 to 65535. It accepts no credentials, query, fragment
or custom path. The command exports protobuf to `/v1/traces` and
`/v1/metrics`, caps requests at 32 KiB and caps response bodies and headers at
4 KiB each. Each HTTP request has a 250 ms timeout and the export shuts down
within 750 ms. Redirects, proxies, retries, compression and ambient headers are
disabled. The resource reports only `service.name`. Spans and instruments
contain only the command's operation, phase and outcome. Successful Hosting
results survive collector failure. With no collector, diagnostics stay on
stderr and no exporter is created.

### Managed Linux line custody

[ADR-0142](../adr/0142-bind-managed-hosting-periods.md) permits only a
pre-isolated Linux pair for the first managed profile. The separate
`ardents-next hosting guard` process holds the lifetime of an existing
kernel gate. It has no configuration, collector, listener, traffic socket,
Route keys, journal or right to issue work. Only a trusted local operator
can prepare the pair. Ordinary Hosting commands never select it.

The operator exclusively provisions both arms and the private namespace,
the permanent fail-closed rules, the pre-queue ceiling and termination
protection. It excludes other privileged writers, descriptor copies and
other sources of the local packet stamp. In the launcher process, create
the independent lifetime gate in one batch. Transfer by exec under a
dedicated unprivileged identity with empty supplementary groups, no active,
permitted, ambient or inheritable capabilities, no inherited secrets or
unrelated descriptors, a clean environment and a fresh private output pipe.
Descriptor 3 is the original unshared NETLINK_NETFILTER socket. Descriptor
4 names the operator's original network namespace for comparison. Require
an independent network namespace with loopback and exactly two up interfaces
whose link indices point to one another. The guard closes the reference
descriptor before reporting readiness.

The supervisor consumes four successful kernel replies in order to the
original transaction (claim chain, owned table, hook chain, rule, sequences
2 through 5). It sends no netlink requests. An invalid handoff exits with
status 1 and no readiness. Other platforms refuse. The single `LIVE` line
reports custody only. Cancellation closes the socket and exits with status
130. Process death also closes its descriptors. The operator must never
restart this handoff on a lost acknowledgement. No output or process exit
authorizes release. Already admitted traffic may arrive after the fence.

For supervised development receivers the operator consumes exactly the
readiness line, then passes only copies of the read end as descriptor 3
to each receiver with the final argument `--line-stop`. The guard is the
sole writer. EOF cancels every subscriber. A reader also cancels on any
unexpected byte or read failure. Never use data on this shared pipe to
broadcast a command. Each receiver joins its own watcher on exit.
Readiness, silence and cancellation confer no accounting authority.

For one generation, `hosting guard --terminal` also takes two private
connected Linux Unix-domain sequenced packet pairs. The operator supplies
its end on standard input and the sole transport owner's end on descriptor
5. The other ends stay with those principals. Provision fresh exclusive
pairs for this generation only. A shared user ID cannot establish custody.

Each packet carries a one-byte operation and the same nonzero four-byte
big-endian local generation. The operator binds it (1) from existing
coverage. The guard forwards it to the transport owner before reporting
readiness. Only after all ordinary submissions stop, outstanding sends
drain and a terminal write is prepared may the owner request (2). The
guard verifies the generation and forwards that request once. The operator
must independently consume the original work phase and apply only the
pre-reserved termination limit before confirming (3). The guard checks
and forwards that confirmation once. Missing or mismatched confirmation
never permits sending the terminal write or reclaiming coverage. No
amount, role identity, payload or Connection generation crosses these pairs.

The operator keeps its channel open through final settlement. After
revocation it sends 4 with the generation, requires 5 from the live
guard and sends 6 only after Hosting confirms its durable commit. Loss of
that channel ends supervision, including after transition. On Connection,
local Data drain requires closed input, no active Data writer and no
unsent or replay work for this Attachment. The last cumulative ACK can
arrive before a writer returns or wait for Terminal on a partial batch.
Neither event substitutes for drain. Handle failure or replacement before
acting on this observation. Peer receipts and the final physical join
remain mandatory for settlement.

A physical user covers a whole duplex exchange. A user awaiting a
response must be able to send its directional EOF from work credit.
The peer may need that EOF to begin the response. Only the first control
prepared with both local Data drained and the current peer Terminal
accepted can request protection. A crossed EOF can make this a receipt.
Failure before the transition retains coverage. Cancel a blocked drain
when its original writer retires. Never pass the permit to a replacement.

The command cannot determine whether a transport has drained. The operator
and the exclusive transport owner must enforce these preconditions. The
guard does not install rules, change Hosting balances or authorize release.

### Fresh managed period

The trusted launcher creates the subordinate Linux user namespace and
its network namespace with only loopback and the reciprocal edge0 and
edge1 pair. Both arms must see all billed traffic before either is charged.
Provide the original network namespace at descriptor 4. Use distinct
unnamed connected Unix sequenced packet pairs for every control channel.
Keep the original launcher outside the control exchange after startup.

- `ardents-next hosting operate` receives the manager on 3, the guard on
  5 and the original user namespace on 6. Require a separate non-root
  identity with no groups, no new privileges and only NET_ADMIN inside
  the subordinate namespace owning the pair. The operator checks these
  conditions before sending any kernel command. It takes no rule input.
- Provision the netdev table `line` with default-drop egress on both arms.
  The `out` chain calls `closed` (drop), then `blocked` (stamped work
  followed by unconditional drop), then stamped, owner-only termination.
  Put the work jump inside `blocked`. Leaving it in `out` permits work
  charges during termination and invalidates reconciliation. Provide one
  cumulative quota, byte counter and accept verdict per work and terminal
  chain. The operator consumes fresh → active → finishing → retired,
  atomically clearing closed, blocked and out respectively. During work
  and termination the operator rechecks the meters every 250 ms of
  control-channel silence. A depleted kernel quota with fewer accepted
  bytes than its limit stops the exchange. Exact consumption can still
  finish through the normal fence. No observation or timeout returns
  capacity or authorizes a transition. The independent
  guard owns the live stamp and its exclusive claim.
- `ardents-next hosting manage --config PATH` takes operator on 3, guard
  on 5 and one consumer per descriptor starting at 6. Supply an absent
  absolute root, the ordinary policy fields with tx+rx on both arms,
  an array work of 1–64 positive byte limits and a positive terminal
  allowance. Both allowances count egress once. Hosting covers twice
  their sum including ingress. Size the single terminal allowance for all
  participants together, including acknowledgements, retransmissions and
  outstanding transport traffic after the phase switch. At a fixed ceiling
  subtract that allowance from aggregate work before dividing work among
  users. The plan checks coverage. It cannot guarantee delivery within the
  selected allowance. Unused work cannot extend termination on exhaustion.
  Hosting persists generation 1, the namespace,
  opening boot and interface counters, policy and bounds before activation.
  The separate schema is `ardents-hosting-managed-pair-v1`.
- For one installed Reader, the trusted manager passes the private
  connected sequenced packet socket on 3 and original network namespace
  on 4. Use the exact process ID in `LISTEN_PID`, `LISTEN_FDS=2` and
  `LISTEN_FDNAMES=ardents-line-<work>:ardents-origin`. The positive decimal
  work amount must match the assigned share. No activation variables
  selects ordinary startup. Partial activation fails closed. Keep the
  Endpoint unprivileged and its address family restrictions intact. It
  checks the current interface inventory and reciprocal pair through procfs
  and sysfs. The provisioner must ensure exclusive descriptor custody and
  a matching sysfs mount. The launcher supplies no Service authority.
- `hosting.WithLine` admits an original physical owner before socket use.
  Its private records are operation, big-endian sequence and byte count
  (1 + 8 + 8 bytes). Work, done, drain and joined are 1 through 4.
  Only work has a positive count. A matching echo confirms the request.
  The last identical request is idempotent while the lane remains open.
  One failed owner stops the group. A lost port cancels outstanding work.
  The exclusive transport owner must enforce the assigned shares inside
  the process. The kernel enforces the aggregate limit on both arms.
- After all users drain, the manager samples the interfaces, requests
  termination and requires both the guard acknowledgement and the frozen
  work meter. Persist the sample before acknowledging users. Pending and
  unused describe that checkpoint only. Reserved still includes every
  covered byte. On interruption before the checkpoint, persist a final measured floor
  when continuity allows it. Interrupted supplies no admission total or
  release proof. A missing final sample leaves the last confirmed floor.
  An opening value alone cannot establish zero subsequent traffic. After all users join, require
  a sealed pair, unchanged work meter, live fence acknowledgement, matching
  directional counters and exact reconciliation before retiring.
- `ardents-next hosting inspect-line --config PATH` takes only root and
  returns the last committed observation under the lease. It never
  resumes, converts, issues, or releases. Lost replies, uncertain writes
  and a consumed marker cannot authorize another activation.

The provisioner is trusted for the rule contents, topology and exclusive
custody. Interface indices and message headers cannot prove those facts.
A guard receipt cannot authorize a managed journal or turn an ordinary
budget into one. The current Node and Endpoint bindings still consume
ordinary Hosting journals. No installed profile selects this operation.

## Domain model and ownership

Hosting is a supporting domain with one aggregate: the provider-period budget.
Policy is immutable period input; Traffic and Snapshot are value facts.
Reservation is an opaque lifecycle handle into that aggregate, not another
aggregate or an independently renewable allowance. Copies share closure and
release state. Independently opened owners share the filesystem transaction.
Each reservation pins the open budget state for all returns, including
detached termination. Additional work requires the issuing handle and that
same open state. A pending refill resolves against its captured parent.
Reusing a variable for a different reservation or open budget cannot
redirect a return or transfer an outstanding debit to another consumer.
Callers must still synchronize access to their own variables.

Reserve takes Work, Termination, WorkUntil and HoldUntil. WorkUntil must still
be in the future when the committed reservation is handed out. HoldUntil must
cover WorkUntil and fit the provider period. Measurement or commit delay cannot
renew either deadline. When handoff of a new reservation or an addition is late
or canceled, Hosting uses one independent five-second deadline to start returning
that reservation. Only a lease wait that timed out before the transaction may
be retried. An uncertain refund remains unavailable. Expiry does not
automatically release admitted work. Its consumer must stop and join children
before Release.
Used traffic remains spent after release, cancel, reopen or exhausted periods.
After physical join, the original release handle can retry a timed-out journal
lease acquisition within its single five-second cleanup deadline. Hosting
confirms that the attempt closed the lock file before entering the transaction.
Once the refund mutation starts, every caller observes its original result.

Ordinary admitted Issuer work can transfer the existing termination share to
a separate release callback before admission, with no change to the durable
total or original bounds. The remaining work handle cannot lend termination
coverage to additional work. The owner returns the work share after joined
payload I/O and the termination share after the final physical CLOSE joins.

### Additional work under original termination coverage

Additional physical reservation operations are Linux-only, matching the current
Hosting measurement/storage platform and actual Route consumers. Shared envelope
arithmetic remains portable and has independent directional tests.

`ReserveAdditionalJoint` reserves positive additional
work through the same Budget and exact original Reservation. It retains its
WorkUntil/HoldUntil and termination dependency; it adds no new period, deadline
or cleanup allowance. Foreign, released, sealed or chained handles refuse.
Consumers join physical work and return additions before releasing the original.
For Forward and JOIN, `ReserveRefill` checks the entire new joint volume
at each debit. The temporary borrower covers one pending attempt. Resolve it
once after the attempt joins. An uncharged holder exchange or receiving
refusal without a Grant returns just that independent amount against a fresh
measurement. A conflicting decision cannot reverse the first. An ambiguous
return keeps the original dependency sealed. No measured traffic, presented
token or durable spend is returned. A charged ADMIT or granted increment,
even with a missing acknowledgement, stays covered until physical retirement.

The [evidence rule](../adr/0141-carry-forward-paid-bytes.md#evidence-for-returning-exposed-work)
requires attribution at the local accounting point. The Linux and macOS
readers provide interface totals only. Another connection can increase
those totals while this one is idle. Even a fresh sample after a payload
ACK cannot release a portion. Lost contact, uncertain origin or a break
in counter continuity never authorizes a return. Each measured byte
remains spent. The operator's selected interfaces, counted directions
and watermark stay unchanged.

The same evidence rule requires control on both sides of every selected
interface before a charge can occur. This includes incoming traffic before
the provider counts it, independent senders and delayed transport traffic.
An isolated socket owner must enforce a single physical transport limit.
Each consumer has its own finite permission checked before work enters
the queue. Neither a shared process identity nor a peer acknowledgement
can confer that permission. Stop ordinary submissions against a retiring
permission before protecting its final exchange. Pending writes, transport
retries and acknowledgements must stay covered without borrowing another
consumer's termination share. Replaying a request cannot reopen a limit.

Only a physically joined portion with all charges accounted for can reduce
outstanding work once. The period total never decreases. A missing control
point, an uncertain debit or loss of continuity retains coverage. Current
native providers therefore keep all exposed work through physical retirement.
The original termination reservation remains until its own physical join,
including when the final exchange fails.

[ADR-0142](../adr/0142-bind-managed-hosting-periods.md) reserves a separate
versioned journal for new managed periods. The ordinary reader, initializer
and commands cannot activate it. A qualifying owner must bind the original
line and consume its live predecessor independently of the stored number.
For a single fixed ceiling C with measured baseline U, current total M and
confirmed cumulative admissions A, require 0 ≤ M − U ≤ A ≤ C. The outstanding
queue is A − (M − U) and unused permission is C − A. The liability is U + C
through physical retirement. Check available capacity by subtraction before
addition. This calculation depends on complete control before charging and
cannot be inferred from an ordinary interface reading. Only a freshly provisioned pair with the independent guard and operator
can provide that proof in this development profile.

A separate local supervisor must be able to stop both directions even
after the transport exits. Its inputs are limited to local binding, current
generation, physical bounds and phase. It has no access to Route keys or
record contents and cannot issue paid volume. A switch consumes the old
idle state into a closed pending state. Confirm that transition before
making the successor eligible to activate. Missing confirmation at either
step stops the supervisor. Never infer receipt from a later counter sample.
A final activation still requires original coverage and current authority.

Endpoint Funding supplies its configured root with the initial reservation.
Hosting checks that path against the opened budget. For initial work and
each additional reservation, Hosting compares the named directory with
the pinned directory under the period lease and again before handoff.
A missing or replaced directory refuses new work. Cleanup still uses
the original descriptor, including withdrawal of a committed reservation
that never reached its consumer. These checks cannot establish continuous
exclusive custody between observations.

One original channel holds one cumulative exposed refill borrower.
Only the first addition supplies the return handle. Later charges increase
that handle under the original lock. Separate channels never share a handle.
For a fully joined channel, each joined addition can transfer its return to
the original reservation. This seals further additions and retains the debit.
The original tracks initial work, termination and joined additions separately
until the final return. Only initial work can satisfy original coverage
checks. Detaching termination takes exactly its own share. Under the period
lease, Hosting first measures the interface and validates all three shares
against the outstanding total before changing it once. Even a refused return
can commit a newer measured floor. No return decreases that floor.
The v1 journal still stores measured use and the total outstanding cover.
Reopening does not recreate individual handles or grant partial refunds. An early original
Release seals further additions and returns ErrReservationInUse without
returning capacity. Copies share the same lifecycle. An uncertain addition or
return keeps its original failure and prevents a second refund.

`JointTraffic` declares maximum Tx, Rx and their shared Total: both component
maxima fit Total and together cover it. Provider `tx` costs Tx, `rx` costs Rx,
and `tx+rx` costs Total. This accounts a shared bidirectional workload without
charging both directional maxima as independent traffic. `Reserve` can require
minimum coverage from the initial Work, and `ReserveAdditionalJoint` can require
it from the original Work. Each checks the minimum in the same durable
transaction as the reservation, with Termination excluded. The caller owns
role envelope construction and Carrier overhead.

For a deterministic tx+rx example, suppose total capacity is 100 MiB, measured
use is 10 MiB, watermark is 1 MiB and original Work/Termination reserve is
32/1 MiB. With unchanged counters, remaining provider capacity is 57 MiB.
If a caller's old shared work allowance leaves 1 MiB after its control debit,
a refill adds 32 MiB to that balance for 33 MiB of paid work. Reserved capacity becomes
65 MiB, provider remaining becomes 25 MiB and measured use stays 10 MiB.
Termination remains reserved once. The same request refuses if its measured
remaining capacity cannot cover 32 MiB while retaining the 1 MiB watermark.
Returning the addition restores the original reservation only; measured use
is never refunded. Wire debit and token spend remain outside Hosting.

| Existing source | Final owner and disposition | Behavioral evidence |
| --- | --- | --- |
| internal/domain/hosting policy/ledger | Hosting Policy, allowance and durable Budget; checked directions, overflow, floors and watermark | TestDirectionalCostAndOverflow; TestReserveUsesProviderDirections; TestIndependentOwnersCannotOversubscribe |
| internal/domain/hosting sampler/shared observation | Budget.Sample; shared persisted measurement under lease, no copied global cache | TestSharedSnapshotFreshnessAndReservationVisibility; TestSampleDoesNotRenewExpiredPeriod |
| internal/domain/hosting storage and counters | Hosting root/transaction/counter implementation; fail closed on unknown continuity, no history reset | TestHostingLostCounterContinuityRefuses; TestForeignAndPendingStateRefusedWithoutMutation; TestHostingCorruptStateIsNeverInitializedAgain |
| Existing work/termination reservation lifecycle | Hosting owns atomic capacity and one refund; consumer owns stop/join | TestCompletionCoverageDoesNotRenewWork; TestCopiedReservationCannotRefundAnotherHandle; TestHostingReleaseAfterPersistenceFailureStaysUnresolved |
| internal/domain/node/hosting control/join/admission/lifetime | Remain role consumers: role envelope construction and child lifetime do not belong in budget | Test-only composition demonstrates reservation ownership without role rules in Hosting |
| Admission token/quota/spending | Remain Admission; budget grants no token authority | TestAdmissionStandaloneCommandsIssuePresentReceiveAndReopen: actual issuance, durable spending, local transfer, release and replay refusal |
| Network assignment/currentness | Remain Network; supplied facts are not authenticated by Hosting | Standalone command explicitly supplies operator assertions; no Network qualification |

Fresh-root storage identity and encoding remain unchanged. Old runtime roots
and consumers stay independent; this completion does not migrate their history.
No repository/service/event-bus layers, resource placement or token policy are
part of this domain.

## Integration regression tests

Cross-domain regression composes Admission and Hosting in Linux tests under
cmd/ardents-next. The genuine Route command also composes these owners; no
additional regression package or workload command is exposed.
The production consumers include `hosting initialize`, `hosting observe`
and the Linux Route holder and receiver. Route composition constructs role envelopes and
keeps physical borrowers joined; Hosting owns provider accounting and the exact
original reservation dependency. Neither owner acquires the other's policy.

The test fixture accepts a genuine token, reserves work and termination capacity,
transfers bounded local data, joins its socket reader and releases the reserve.
TestCanceledSocketChildRetainsReservationUntilJoined holds that reader before
join and proves that cancellation cannot release capacity early; after join,
capacity is released and the spent token still refuses replay. The command cycle
supplies tokens issued through the maintained issuer. These tests establish no
Network authenticity or Carrier qualification.

The additional `network_admission_hosting_linux_test.go` composition uses
signed intake into the opened new Network owner with genuine Admission tokens
and separate Hosting/spend roots. It checks conflict/clock refusal before
reservation effects, pre-spend loss, retained burn after a signed successor,
refill's original deadline and dual reservation ownership, reopen and release
after joined socket work. Network and Hosting have no calls into one another;
the application owns the authority/reservation ordering and work termination.
See the [domain map](../development/domain-map.md) for exact source/evidence
identity. This socket scenario does not qualify TCP/TLS or QUIC Route behavior.

make hosting-check runs Hosting and the command package with Linux race checks.
It includes measurement/commit expiry, cancellation, clock rollback, concurrency,
shared observations, ambiguous storage, restart and exact release regression.
