# Isolated Rendezvous JOIN transport

**Development candidate.** This tree builds only the ADR-0143 combination
of Connection v4, JOIN 3 and the kind 17 parent exchange. References to A
describe the separately pinned serving predecessor. No build option restores
it here. Installation and traffic still require the separate adoption decision.

The new Route JOIN uses only new Network, Admission and Hosting, under the
[migration contract](../development/route-migration-contract.md) and
[protected protocol](protected-route-protocol.md). It yields protected framed
transport. Instance authentication, Publication readiness, capsule acceptance
and logical Service Connection remain separate responsibilities.

An original Responder's observer fully reobserves its exact Source before
returning. A physical pair uses that complete chain once, with original Source
caller checks before and after and an exact parent-pointer comparison. Source-only
JOIN still observes its own Source directly. Intent matching compares immutable
JOIN commitments before one full acquisition observation; comparisons themselves
perform no I/O or authority-granting effect.

## Selection and exact lifetimes

Route selection owns one installation Entry root and independent role Interior
borrowers. Closing a physical prefix returns its own reservation; closing the
Route context joins every original physical generation and then returns the role
borrowers. Installation composition closes Entry selection afterward. Hosting
uses one existing provider-period root and the same budget handle for both roles;
each prefix receives its own work and termination reservation. An explicit
JOIN opening retains that reservation's refill handler for its live data
stream. The prefix joins its borrowers and returns any additional holds
before returning the original reservation. Hosting owns durable accounting
and transaction leases.

`selection.Rendezvous` chooses uniformly among eligible current data-join duties
after known Node/key/family exclusions. The initial choice and at most one
alternative are fixed together. The original validity, time floor and known
exclusions survive failed use and physical replacement. `DutyForLeg` verifies
the new actual leg against those retained choices; conflict or expiry refuses
without redraw. Only the initiating Source selects. A Publisher verifies the
exact incoming public duty rather than choosing a substitute.

`join.JoinContext` owns one explicit local Route role/configuration, its
role selections, retained Rendezvous and physical generations. Construction
grants no readiness. `Open` publishes a `JoinOpening` only after genuine admitted
Source and, for Publisher, original-Source-bound Responder are ready.
The opening retains those exact identities: its Recipient, Join and Close
cannot resolve or close a later generation. Closing a physical opening preserves
context selection; console EOF, cancellation or its original deadline closes
the context. This local console context grants no Execution or Service authority.

Responder setup registers with the original live Source before I/O. Source
sealing cancels pending setups and denies new acquisitions. Final setup
publication and JOIN stream handoff share Source-then-Responder locks with
synchronous sealing. Original caller cancellation is checked directly after
lock waits and observations, without relying on delayed cancellation callbacks.
Stocked tokens do not bypass these checks.

The actual `prefix.JoinBorrow` retains both exact physical identities, their
original currentness, retirement signals and terminal-channel opener. JOIN
acquisition retains its caller, one attempt, stream and physical result; it
does not read Prefix fields or resolve a new parent. Its joined notification
captures the exact original Context generation and runs only after both borrows
return, outside the parent locks. The opaque acquisition binds its original
handle identity: copying its fields cannot admit another JOIN, publish a stream,
cancel its caller or return its original Prefix claims. A joined stream checks
that same original acquisition and its immutable admitted lifetime before a
Service can borrow it; these checks grant no Service authority.
The joined owner also retains its actual admitted side, a local digest of the
pair secret, handshake context and both original deadlines. Source and Responder
binding checks compare those immutable facts with the exact capsule before
Service TLS. A live opposite-side stream or a different intent cannot substitute
for the original acquisition. These local comparisons add no wire field and
do not expose the pair secret.
Acquisition, client exchange and joined stream
use portable mechanisms and execute the same local lifetime controls on Windows
and Linux. Context composition still uses the concrete native selection owner;
its durable-root dependency and Context tests remain Linux-specific. Holder
acquisition, attempt and stream live directly in `join`; `receiver` owns the
listener and dispatch. The intermediate operation package is removed.
Prefix is the actual physical-generation owner. Its pair-lock tests
remain there; acquisition tests retain caller and opening-join ordering without
accessing Prefix private fields.

At each client exchange boundary, acquisition-local checks fence the complete
physical observation. Prefix checks each original leg and exact recipient on
the same fresh view; scoped claims also check their original logical owners.
JOIN then reobserves the original owners after that recipient validation.
No effect occurs between the leg and recipient checks, and the outer acquisition fence does not duplicate those
full observations. Each later exchange still obtains fresh observations; local
identity, cancellation and seal checks supply no accepting authority.
Publication's initial authentication checks its accepting candidate and exact
Responder before obtaining the local acquisition, then observes the complete
retained delivery immediately before the first JOIN exchange. Acquiring that
local claim opens no channel and supplies no Service authentication.

A successful JOIN transfers stream and exact acquisition together. Retirement
seals all borrowers before waiting, joins them with original framing parents
still live for bounded terminal output, then retires the parents and returns
reservations. A Source also retains its published Responders and joins them
before its own physical parents. Idle readiness expires after 120 seconds:
the same joined retirement path completes before autonomous notification.
Repeated Close retains the original terminal result. Setup interruption joins
its callback before publication and preserves deadline-operation and Close
failures. Actual cleanup failure seals context admission and prevents reopen.
Failed Service Attachment retirement marks its exact original Joined child
before cancellation and Close. That child emits the existing refusal CLOSE(1)
under the same bounds; it cannot provide a decoded clean-CLOSE witness to the
peer's settled control tail. Copied children and late disposition changes
refuse. Ordinary successful retirement still uses CLOSE(0), and both paths
join original framing and resource borrows before returning their result.
The watcher atomically selects that disposition before physical output. A
failed-retirement marker arriving after selection refuses even when the original
acquisition has not yet closed; it cannot claim to change an emitted terminal.

## Receiving pair and framed stream

`AcquireScopedResponderJoin` consumes an exact opaque `ResponderHandle` from
the original retained role scope. Prefix's scoped pair claim carries that
generation through observations, recipient checks, opening and final handoff.
It never follows a later generation. `Joined.CheckResponderScope` compares the
opaque scope provenance. The scoped borrow observes its original physical pair
once inside that check. The published JOIN checks the acquisition and its caller
before and after the observation. Equal public leg facts cannot substitute
another owner.
Closing the setup handle after transfer cannot retire the actual joined stream.
Scoped JOIN observations retain local logical-owner/generation checks before
and after the physical pair's complete fresh observation. Initial and replacement
physical generations keep the same immutable leg and original observer as their
scope, so these public facts are not read again through the logical wrapper.
Responder's local fence checks its exact Source handle under Source-before-Responder
scope locks: a logically closed Source refuses immediately while physical users
are still joining. No accepting observation is retained or shared across effects.
The ordinary direct Prefix acquisition remains for the separate Route consumer;
it cannot satisfy this scoped Service provenance check.

`join.Pairing` owns the receiving pair directly. The actual Receiver calls
`Serve` with its original admitted channel, allowance and currentness check.
`ReserveCapacity` holds frame memory and a child position from the same receiving
principal budget before spend. Receiving composition returns this opaque capacity
only after physical join, alongside the original Hosting return; JOIN owns no
Grant, listener or durable root. Physical failures are retained through the
Receiver's bound recording callback before pair completion.
Receiving composition supplies that exact admitted lower lane's interruption
to Pairing. Retirement stops its readers and selected writer through the lower
owner, including when framing already stopped; it does not attempt another
deadline mutation on the retired lane. Actual interruption and Close failures
still reach the original pair and Receiver result. Raw transports retain their
physical deadline interruption.

Relay deadline changes use Channel's `SetFrameDeadline` result: the complete
operation refusal remains with JOIN, while only a call to its own physical
connection supplies its physical failure. A closed nested framing lane can
refuse without another native deadline call. That refusal does not invent a
receiving cleanup failure or reassign the lower owner's retained failure.
Actual native deadline and partial-write failures remain with their original
owners through join; this distinction grants no successful exchange or recovery.
For already selected CREDIT, the relay uses Channel's `BoundControlOutput` so
the original one-second cleanup bound reaches its actual nested physical writer.
An ordinary payload deadline cannot interrupt that control and cannot substitute
for its owning cleanup bound. No extra frame, credit or lifetime is granted.

Failed unpublished setup retains the same separation. The original
`prefix.JoinChannel.CloseSetup` joins its setup callback, partial connection,
lower lane and control return once, retaining the complete result.
`SetupCleanupResult` publishes only that original physical retirement after all
those joins. Acquisition keeps the full refusal for its caller and supplies only
the joined physical result to Prefix cleanup. Missing completion remains a
failure; this receipt creates no JOIN, new attempt or recovery authority.

The holder's one fixed-size JOIN request is setup control. Cancellation before
its physical write is admitted denies that output. If cancellation wins after
admission, the same selected write joins within the earlier of its existing
bound and the lane's one-second cleanup bound. This keeps local retirement
from changing the deadline of that shared TLS write to an immediate timeout.
The sealed lane admits no new request or payload. Real partial writes, native
deadline failures and parent retirement still fail through their original
owners. Admission spend, request bytes and successful JOIN handoff keep their
original rules.

`pair.go` keeps capacity, matching, setup and the two-RESULT barrier together;
`relay.go` owns activated frame accounting, credit and terminal joining. Their
tests are grouped by these lifetimes in `pair_test.go` and `relay_test.go`,
including original attachment cancellation and late opposite refusals. All
these sources run unchanged on Windows and Linux: they need ordered I/O,
context, time and synchronization, with no native storage mechanism. Controls
that also assert the actual Receiver's retained failure stay with receiving
composition; its concrete Admission/root dependencies still select Linux.
Holder acquisitions and Context now belong directly to `join`;
their real Prefix borrowing interface and consumer cutover are complete.

The receiving JOIN outer channel verifies HELLO, its original local duty and
its authenticated adjacent peer from one genuinely fresh Network observation
through `role.Authority.ObserveHello`. No foreign Registry/Store effect lies
between these checks. Framing still repeats the full check at each required
boundary on both sides of I/O; a completed observation cannot authorize a later
effect. Introduction and other role observation brackets remain separate.

The paid Rendezvous writer also uses one fresh observation to validate both
original inner HELLOs for one selected output when both were bound by the
same receiving Authority. Each side keeps its own duty binding, Purpose,
caller and deadline. The pair rechecks both callers under its admission lock.
Ingress, later output and post-write checks still observe State afresh.

Each side authenticates fresh exact-recipient terminal TLS through its original
prefix and presents genuine class-2 stock. Admission durably marks holder
presentation and receiving spend; Hosting capacity and Route frame/child
capacity precede irreversible spend. Route does not issue or refund rights.

JOIN is one canonical 4096-byte operation 5 on local odd lane 1, without OPEN,
after lane-zero HELLO/ADMIT/ACCEPT. The receiving pair retains at most two
opposite sides with the same fresh secret, context and profile. Conflicting,
duplicate or third arrivals cannot replace a side. Each endpoint reserves
its receive offer from the exact original prefix budget before sending its
versioned request. The 16384-byte RESULT echoes the local offer and grants
the opposite offer for sending. Each endpoint checks its own nonce, version
and offer before starting its data reader. Rendezvous starts the relay after
both successful RESULT writes have returned.

Unpaired setup ends at the earlier original request bound or thirty seconds from
reservation ([ADR-0121](../adr/0121-bound-installed-connection-setup.md)). Paired data uses the original admitted parent/State/duty bounds,
64, 128, 256, 704 or 768 KiB of receive credit per direction, dedicated JOIN BYTES at
most 64 KiB and the original shared queue budget. Each holder prefers the
largest offer it can reserve with its existing staging while leaving room
for a maximum nested output. It holds that
reservation through joined cleanup. The negotiated framing Session allocates
its reserved 64 KiB outgoing Service TLS buffer on the first admitted batch.
The original lane lends it to one writer at a time for one bounded TLS write.
TLS clears the used bytes before returning the borrow. The Session interrupts
and joins its writers, then clears and drops the whole buffer before returning
the original reservation. [ADR-0139](../adr/0139-expand-the-funded-data-join-receive-window.md)
pins the version 2 data JOIN ALPN before presenting JOIN admission. The version 2
JOIN and RESULT bind the exact offers. Setup, control,
headers, data and terminal traffic count toward paid allowance. CREDIT returns
only after consumption. [ADR-0135](../adr/0135-continue-byte-transfers-across-admitted-connections.md)
permits one in-flight class-2 ADMIT per active side on lane zero. The receiving
owner holds additional Hosting capacity before durable spend and acknowledges
only on the requesting side after restoring its allowance at the request's
accounting position. The paired credit, original deadline and charged
traffic survive the exchange. Forwarding parents keep their own paid accounts.

An Endpoint can drain JOIN bytes accepted and debited by its framing reader
while its Forwarding allowance is being replenished. An empty read prepares
the original paid allowance and waits for either that result or newly accepted
bytes covered by the existing grant. Reads and payload writes share one
funding attempt on the original JOIN. The 16 MiB low-water check on JOIN,
Interior and Entry starts funding. Each payload frame still enters the
original writer. Admission there accounts for its actual ARDP frame and holds
the exact nested TLS and ARDP charges on its original Forwarding lanes before
starting output. A lower writer converts those held bytes to its normal debit
as it selects each TLS record's enclosing frame. Control and termination can
use the 16 KiB of paid allowance left by payload on each level. The existing
control queue and actual wire debits still apply. A frame that cannot fit
returns its output turn before waiting. It can retry when the limiting account
changes, including on that parent's ACK while another refill is still pending.

The acquisition publishes its refill attempt under the JOIN selection lock
before starting work. If a reader started a different attempt while a payload
writer was preparing or waiting, the writer returns the turn without charging
and rejoins funding outside that lock.

A confirmed JOIN refill sets aside control coverage from the added paid
allowance on the original side. The receiving side keeps the ADMIT debit
and the writer charges ACCEPT at selection. The holder restores coverage
after the original ADMIT completes and its matching ACCEPT is validated.
Both preserve the setup and exchange charges, outstanding feedback slots,
positions and deadline. The protected termination floor and both parent
accounts keep their existing rules. A terminal seal prevents the holder
from restoring coverage.

While a refill is pending, outgoing JOIN payload must leave the original
control reserve plus room for each outstanding byte of peer credit in a
separate BYTES frame (one byte plus its 16-byte header). This check applies
only to payload selection on the JOIN. It does not debit input, promise
delivery or reserve additional capacity on either parent. Pending and queued
CREDIT cannot authorize input. Incoming EOF ends the grant. The writer
returns its turn before waiting and can retry when a larger incoming frame
uses fewer headers. A local shortage before presentation ends this temporary
restriction under [ADR-0141](../adr/0141-carry-forward-paid-bytes.md).

Negotiated BYTES reserves the exact ARDP header and body size in the queue.
Only after the selected writer is admitted to physical output does it encode
the envelope for payload without a caller-owned header. It clears the envelope
after the whole write returns. The original queue budget can keep one cleared
envelope under an exact, evictable idle charge for the same Session. A successful
larger envelope can replace the same Session's smaller idle block, for example
when bulk traffic follows TLS handshake records. The charge returns on reuse,
replacement, competing capacity demand, or after the owning Session's writers
join on close.
Close cancels and joins the original funding attempt before returning the
parent and retains an independent funding failure in the joined work result.
After the initiator completes its Service Terminal exchange, it seals new
traffic funding. A refill already selected for physical ADMIT output may receive
its original ACCEPT before voluntary acquisition cancellation, for at most one
second within the original deadline. Original authority loss, caller cancellation,
output failure and missing acknowledgement keep their existing refusal paths.
The acquisition seal also retains its local cancellation for an operation
that observes the seal before the context interruption has completed.
A pending CREDIT that reaches the funding seal before starting a new refill
joins as an unemitted grant. The selected refill and any started frame retain
their own results.
If voluntary refill cancellation interrupts an empty lower Issuer read, that
Issuing operation returns cancellation and joins its lane without depositing
Stock. A missing required peer terminal on the success path, extra bytes,
deadline expiry and independent I/O failures remain refusals.

For a consumed JOIN CREDIT, the lane's joined credit writer checks the exact
frame charge on the original JOIN and holds the nested TLS and ARDP charges
on its Forwarding parents at output selection. A new grant can restore the
whole negotiated receive window. After the frame charge, each account must
still cover that window and the existing 16 KiB control reserve. Each shared
Forwarding parent must also have room for one 1536 KiB forwarding window.
These checks limit further grants while funding catches up. They neither
debit future input nor guarantee its eventual delivery. Concurrent traffic
can still use the balance, and every frame must still pay its actual charge.
An in-progress refill permits CREDIT only within those bounds.
If a level cannot cover the grant, the
earned grant remains owned by the writer, which returns its output turn and
prepares or joins the original funding attempt before retrying on an allowance
change. Each retry observes currentness and retains the original deadline and
failure. Buffered reads can continue during this work. Only physical CREDIT
admission increases the peer's usable grant. Lane retirement joins the credit
writer before its terminal frame and resource return.

Each relay direction reads the header and body into its reserved frame buffer.
It validates the header before reading the body, then validates the complete
frame and debits the paired credit before forwarding the same encoded bytes.
The buffer stays with its pump through physical output and is cleared when the
pump joins. Locally generated acknowledgements and terminal frames use the
ordinary encoder.
The encrypted process scenario `TestRoutePairedJoinCarriesPaidBytes` uses two
rights per eligible receiver and side. It requires 52 MiB plus 32 KiB beyond an initial
96 KiB exchange, one complete outer refill per holder and joined cleanup on
each Carrier. The TLS pair carries actual Connection Data, acknowledgements
and terminal records. Verify the receiver position and the fully acknowledged
sender position after a pause at 16 MiB. Before Terminal the last 32 KiB
are still awaiting the cumulative ACK. Require complete acknowledgement
after Terminal. The recipient waits for request EOF before writing a
32 KiB response. Check the complete reply and both final positions.
On a fresh managed pair one physical owner covers the entire exchange.
Request EOF uses work credit. The first control after both directions
drain waits for the protected phase. Losing the owner interrupts both
original streams. Fixture certificates establish no Service identity or
installed qualification.

The pump lends one bounded token copy to its original side's refill worker.
The pump continues forwarding frames covered by the old allowance during
reservation and spend. The worker charges intervening traffic against the
combined balance after adding 32 MiB at the ADMIT's position and uses the same serialized output for
ACCEPT. Each side observes its original authority before queuing prepared
output. Prepared relay frames and acknowledgements take turns in arrival
order. A selected writer reobserves after intervening output, then checks
pair state and charges the frame at admission. Seal cancels the refill worker.
The pair joins it and both pumps before terminal output and resource return,
preserving original failures.

Forwarding parents preserve an already selected directional EOF through
bounded physical join when the dedicated child closes. Its exact original
control classification propagates through nested TLS/lower framing, without
starting a new EOF after seal. Partial/stalled/late physical failures remain
failed; this supplies no additional JOIN or payload authority.
EOF closes one direction. Verified CLOSE stops new effects and joins both
directions. After both original directions are interrupted, their independent
physical closes progress concurrently under their existing cleanup bounds. A held
Close cannot delay the opposite Close; the pair retains both reservations and
every physical failure until all closes actually join. Canonical diagnostics
may distinguish original pre-output deadline refusal from a started physical
write failure; this copied diagnostic changes neither retained errors nor outcome.
Once a side's final output is selected, the relay owns its result through
joined close. A holder retiring on receipt cannot truncate the other side's
pending terminal. Each terminal write still checks its own side's original
currentness and deadline, and a failed write prevents further terminal output.
If the pair is already sealed when the relay admits the terminal, it retains
that seal, interrupts both sides and joins the other pump and refill work.
The earlier seal blocks terminal output even if a clean result arrived first.
A receiving CLOSE interrupts payload and input immediately; a
first peer CLOSE received during local lane retirement also cancels any local
CLOSE that has not entered physical output. Its original status is retained;
later terminals cannot overwrite it or make local retirement a clean EOF.
A started physical terminal still retains its actual output failure. A
selected CREDIT may finish within the earlier original deadline and one second.
No new read starts after that write joins a sealed pair. A timed-out or failed
physical CREDIT remains failure and cannot produce later successful terminals.
Sealing before the opposite pump reserves its next header is ordinary local
retirement: no input has started, so it must not suppress the pair's terminal
frames. This private accounting outcome is distinct from currentness loss or
sealing after an actual payload header has been consumed. Payload failures,
malformed input and raw EOF still prohibit clean terminal output. Portable pipe controls
gate the pre-header observation to exercise this ordering without timing delays,
and retain opposite currentness loss and peer refusal separately.
An input CREDIT can also be fully validated before opposite CLOSE, then reach
its recipient's output accounting after the pair seals. Only the private
pair-lock refusal before physical output discharges that unemitted control.
It grants no new credit or payload effect after retirement. A delayed original
check failure, cancellation, or a started physical write is not that refusal.
The causal relay control gates this pre-output observation while an actual
opposite CLOSE is consumed and checks both terminal frames and zero CREDIT
output; its negative cases retain the original failure without terminal output.
An already started CREDIT also joins its bounded body when sealing occurs
between header accounting, physical reading and dispatch. The complete frame
must still be canonical, within its original allowance and earned receive
window; original caller and currentness are rechecked after body I/O. A valid
control observed after seal is discarded without increasing credit or starting
output. Zero/overflow controls, payload, cancellation and currentness loss
remain failures. Portable tests gate both actual header and body reads and
assert unchanged credit and zero output accounting on the retired recipient.
The client waits for the authenticated inner terminal before closing its lower
parent. The original Prefix terminal retains that lower lane and its control
capacity return; Joined holds the terminal rather than separate raw parent and
release fields. It asks for lower retirement only after the inner framing
reader/writer and terminal wait join. The real nested-pipe close tests execute
unchanged on Windows and Linux, including verified CLOSE, raw EOF, cleanup
timeout and the earlier original deadline. Previously accepted bytes survive raw EOF within their original bounds,
then end with unexpected closure when no inner CLOSE was verified.

The original native receiving consumer is `ardents-next node join`, through
`node.ListenJoin`. Node retains original caller/process/producer/TLS and genuine
Receiving/Hosting; Receiver still owns Pairing, capacity, listener and all
physical users. Original Node retirement joins Receiver before returning roots,
reservations or key custody. This adds no Route matching policy,
Service authority or supported installed Node claim. The exact native envelope
and lifetime contract belong to the [Node owner](network-route-node.md#original-join-composition).

## Command consumer

The Linux `ardents-next admission holder --config PATH` Route plan supports
Domain 1 Source or Domain 3 Publisher. Publisher additionally supplies an
independent `source_interior_root`; Entry, Interior, Source Interior, Hosting,
holder and Network roots are distinct and unnested.

- `join-prefix-open` lazily creates the console's fixed Route context and opens
  one genuine physical generation. A failed physical open does not manufacture
  a replacement context.
- `rendezvous` with `choice` 0 or 1 returns the initiating context's retained
  public Node/duty and original bound. Publisher refuses this operation.
- `join-open` takes `join` with `choice`, `node`, `generation`, fresh 32-byte
  `secret` and `context`, and whole-second `deadline`/`setup_deadline`. Route
  verifies the current retained/incoming duty and both original handles before
  presentation and final handoff.
- `join-close` joins the retained stream; `prefix-close` joins that exact
  physical generation. Another `join-prefix-open` uses the same context.
- Console close/EOF joins the Route context before holder and Network roots.
  Failed Close handles and context failures remain retained through repeated
  commands and terminal process exit.

The bounded console exposes no raw Application byte operation or Service
success. Unsupported platforms refuse before opening Route roots. Private pair
intent stays local; diagnostics contain fixed operation/phase/outcome only.

## Isolated holder admission

The development build exercises the local resource decision from
[ADR-0143](../adr/0143-separate-receive-limits-replay-and-paid-join.md)
before an Endpoint opens a dependent lane. `Acquisition.Join` calls
`JoinBorrow.OpenChannel`. The original Source or Responder enters
`Prefix.openJoinChannel` and reserves before `openRoleLane` and
`presentRoleLane`. The serving build keeps its control hold here and
its negotiated receive reservation after presentation. Its preparation
holds only the original joined Session. The extra side and Stock fields
exist only in the isolated build. After the classified reservation the
isolated Prefix opens the dependent lane with `ReserveJoinTarget` and
`OpenTarget`, completes the pinned data-JOIN role TLS (`OpenJoinRole`),
presents the role through `presentPrefixRole`, and binds the secured stream
to its dedicated reservation (`BindNested`). `PrepareLimitedJoin` then hands
that already admitted stream to `OpenLimitedJoin` for the initial paid
exchange. The JOIN and Stock reservations follow the original Source/Prefix
generation, not the one-shot setup context, so later setup and replenishment
remain covered until physical join. There is no fallback to the serving
handshake.

Each reservation binds the actual Interior Session to the Entry child
that carries it. Under the side, Interior and Entry locks, reserve both
directions, protected control, Forwarding CREDIT and concurrent parent
work. Check the shared queue separately. The physical windows and control
queues already belong to the Prefix. Count remaining parent buffers once,
327,744 bytes per JOIN and the 204,896-byte Stock slot on the issuing
Source. No loan is assumed. A Responder with two sides needs 3,915,952
bytes. The third exceeds 4 MiB by 49,392 bytes. Unclassified children
cannot use this isolated reservation. Refusal releases partial holds.
Original setup cleanup retains the Stock dependency through the last
ticket return. Only unspent coverage returns to the same parent.

At the component boundary, the dedicated denomination is a projection
before spend. Tickets convert each validated physical charge once,
retain packing slack through settlement and keep feedback outside the
complete-frame counter. The holder accepts a grant only on its original
generation. Kinds 14-16 use a fixed trace of twelve obligations per kind
and direction and an Entry-priced 8 KiB control budget for both directions
together. A combined offer is charged to both directions. A slot is reused
only after ordered-stream causal consumption or a proven unstarted refusal;
the restored coverage comes only from the remaining free remainder without
refunding debited bytes or crossing the 16 KiB floor. Once sealed, late
completion, causal progress, abort and repeated reports release nothing.

### Transfer from a reservation to its first OPEN

In the isolated S profile, [ReserveJoinTarget](../../internal/domain/route/channel/classified_open.go)
fixes the canonical Endpoint data JOIN target, duty generation and absolute end
on the original Interior, Entry, Forwarding child and caller. For two dependent
children the holder reserves both sides before opening either. OpenTarget has
one attempt and takes no replacement arguments. The shared OPEN turn preserves
the ordinary ID floor, physical OPEN and credit announcement. Under both parent
locks Channel attaches one prepaid slot to the actual child before exposing its
implicit credit. Both slots, including the unused dedicated slot, remain charged
until the attempt's physical borrowers finish. A failed preallocation check
consumes no ID. The isolated Prefix performs recipient selection, role
authority observation, pinned data-JOIN TLS and presentation through
`OpenTarget`, `OpenJoinRole` and `presentPrefixRole`, then binds the secured
stream. The serving Prefix keeps its separate recipient selection, peer
edition evidence and presentation. The profile split does not enable the
serving path to use the isolated reservation.

Admission and final handoff check the new maximum on each account against
both 16 MiB and gross remaining allowance, alongside live obligations and
the queue. One side needs at least 606,208 B dedicated, 3,878,418 B Interior
and 5,060,124 B Entry before other load. The ordinary physical writers and
readers [charge setup](../../internal/domain/route/channel/classified_setup.go)
at the observed level. The 49 B OPEN body costs 65 B at Interior and 103 B
at Entry. The setup allowance covers at most 8 KiB of additional ciphertext
in 32 pieces per direction and 4 KiB of fully nested controls. Lower CREDIT
has a separate shared allowance. The peer may lend its window to the second
child after its first borrower finishes. Its single delayed announcement uses the
original setup reservation (20 B Interior, 58 B Entry). The Interior reader
identifies the frame after the opaque Entry debit. The child keeps its local
64 KiB receive allocation. None of these debits advances the JOIN
data position. The ordinary pending TLS limit is 4,096 B across both directions. The holder
calls BeginRole after handshake. After OPEN succeeds its caller owns the Lane and joins setup
before Finish or transfers the original TLS stream into the binding.
Ordinary Finish preserves unread input. When the unbound setup caller and
physical reader have both returned, retirement of a child's prepaid 64 KiB
buffer removes its remaining bytes from the Interior queue and detaches the
child. A child borrowing the parent's window can keep readable bytes in that
window until consumption or joined parent close.

The length witnesses use 61,680 B for one child (two 30,840 B buffers), or
61,836 B for two (15,420 B each at Interior and 30,996 B shared at Entry).
The binding takes those exact buffers. Two sides and Stock reserve
3,260,464 + 2 × 327,744 + 204,896 + 61,836 = 4,182,684 B. The 11,620 B
remaining in the 4 MiB queue cannot fund another 16,400 B copy.
[Channel tests](../../internal/domain/route/channel/limited_nested_test.go)
hold both complete outputs and their enclosing physical frames, exercise
refusal before OPEN, finish racing parent close, generation expiry and
return of the last slot. These bounds concern Route queue storage.

## Isolated Forwarding boundaries

In the same profile, the receiving paid Forwarder marks its child
handler and outgoing Node Carrier as relay legs before starting their
readers. For ordinary data JOIN and Forwarding OPEN, Channel derives
the local body limit (16,278 or 16,316 bytes) from that OPEN. It checks
the original physical projection before exposing the child or sending
the next OPEN. This applies to the two local legs in either direction.
It does not select an edition, prove the other peers or inspect TLS.

Under the session lock, reserve one end bit per possible queued byte
and the existing 16,400-byte copy buffer against the 4 MiB session and
the shared Node budget. A 64 KiB lane costs 24,592 bytes for these two
items. A child eligible for the 1.5 MiB window costs 213,008 bytes even
while a sibling holds that window. Payload, control and scheduled output
retain their separate accounting. The index follows logical queue order
through a window transfer, independent of physical ring offsets. Publish
one end bit only after a complete accepted BYTES body. Only the relay
consumer can remove it together with the corresponding opaque bytes.

[RelayFrom](../../internal/domain/route/channel/join_relay.go) claims
one copy per input, waits for a complete body's CREDIT outside the
writer and emits one frame. It returns the pooled buffer after the
last physical payload write. The charge lasts until both copy return
and lane retirement, including early retirement of the pooled Carrier.
The serving profile retains the stream and short-read behavior. Under
S, an upstream authenticated clean CLOSE lets `relayLanes` finish
the remaining direction after caller cancellation
(`OrderlyRelayCancellation`); A keeps its original immediate cancellation
and join behavior.

[The relay tests](../../internal/domain/route/receiver/relay_limits_unix_test.go)
use multiplexed pipes. For the four JOIN bodies of 65,536, 65,536,
65,536 and 65,472 bytes they project 262,144 framed JOIN bytes. The
fixture supplies 20 opaque bodies separately at each depth. The tests
verify 262,904 Interior or 263,664 Entry framed bytes per direction
and check the actual local parent balance including separate controls.

## Isolated nested JOIN settlement

[BindNested](../../internal/domain/route/channel/nested_join.go) takes
exclusive use of an established role TLS stream on the original Interior
and Entry lanes for one initial flight. Both lanes hold their Forwarding
windows. A sibling reservation can coexist and select covered work.
[BindNestedSiblings](../../internal/domain/route/channel/nested_siblings.go)
instead binds two quiescent TLS streams together before either sends.
They share the original Interior and Entry. One child has the Interior
window. The other uses its own precharged 64 KiB receive allocation
and batched CREDIT. It cannot borrow another window while bound.
The component refuses extra bindings or synthetic charges on a bound side. The classified holder reserves this packing and memory before its first OPEN.

The writer prepares one complete lane-1 BYTES and waits for first-piece
credit before entering TLS. Each record also checks downstream credit
before taking the Interior turn. One bounded call splits JOIN plaintext
at 16,256 bytes. The ordinary writers move each actual charge from the
original selection to physical admission at its own level. A failed
record keeps started debits and restores only unstarted amounts.

Cancellation or release seals the dedicated lane and interrupts active
payload output through the original TLS layers. A watcher remains through
the binding even when no data ticket is live. It bounds selected CREDIT
at the earlier of its original deadline and one second from the first
stop of its owner. Each enclosed Interior return belongs to one child.
An independent Entry return uses the shared lane's protected allocation
through the last child's stop, without changing its read deadline.
Each new Interior turn installs its own write deadline. A sibling cannot
inherit the cleanup deadline of a preceding turn. A local cancellation
before lower admission leaves the neighbor usable. A partial physical
frame ends the shared transport with each child's started effects intact.
Take the exact active writer under the accounting locks and apply its
deadline outside them. Return holds only after the deadline effects,
data tickets and pending CREDIT writers have completed. A physical timeout
retains the original failure and started charges.

The two Session readers debit incoming frames at their actual lengths.
For one stream each retains an ordered ring of one- and two-byte lengths for input
that can precede dedicated validation. Reserve their combined 61,680 B
at binding against the same 4 MiB budget. This is additional to the
admission figures above. The dedicated reader checks the header, whole
body and both length sequences before advancing C or returning packing
slack. CREDIT has separate local and enclosed charges.

For two streams Entry first debits the parent once and records the
opaque frame length in physical order. The single Interior reader
matches each authenticated frame to that sequence, checks the 38 B
difference and assigns the debit to the exact child. Enclosed CREDIT
costs 58 B at Entry. Standalone 20 B Entry returns stay in one pool
backed by both original allocations, at most 192 per direction.
Keep unclassified charges covered until classification or physical
retirement. The authenticated Interior lane ID survives removal from the
live lane table. If the sealed child's reservation still exists, match
the late record to that exact account. After its release, only the
recorded retired ID can settle against free balance at both parents.
Keep the ordinary identifier checks and discard the body without
reopening a lane, queuing bytes or advancing the retired JOIN counter.

The shared sequence and two private Interior sequences store costs up to
127 in one byte and larger costs in two. A single piece needing two
bytes carries at least 52 JOIN bytes. Each non-final piece carries 16,256
and covers even a one-byte tail. Thus each child needs at most 15,420 B
per level. Entry also holds 2 × 78 one-byte lengths for enclosed CREDIT.
At classified binding, two adjacent minimum-sized pieces use one byte;
the same ring covers feedback and the late window announcement. For example,
alternating complete 17 B and 18 B frames consumes two length bytes per
35 B of data. Each separate control can interrupt one such run.
Reserve 30,996 + 2 × 15,420 = 61,836 B atomically. With both JOINs
and one protected Stock slot this uses 4,182,684 B of 4 MiB, leaving
11,620 B without subtracting a loan. Release each private sequence after
its own join and the shared sequence only after the last join.

[Component tests](../../internal/domain/route/channel/nested_join_test.go)
use local lanes, two actual TLS layers and a pipe at the outer boundary.
The four bodies above produce 20 records at each depth per direction.
The [two-child tests](../../internal/domain/route/channel/nested_siblings_test.go)
exercise concurrent transfers in both directions, including the 64 KiB
child. Session totals include separately observed CREDIT. The tests cover
already reserved parents after setup. They do not run an S handshake,
consume Stock or start Service traffic.
No end-to-end memory peak, Carrier, performance or activation claim
follows from this profile.

## Isolated initial pairing

[ServeInitial](../../internal/domain/route/join/pairing/result_limits.go)
starts on each already admitted side and retires the pair at the local
two-write barrier. Receiver still calls `Serve` with the serving grammar.
Only explicit component entry selects the [version 3 request and RESULT](../../internal/domain/route/ardp/join_initial.go).
An incoming operation cannot switch editions or authorize earlier spend.

Before admission, `ReserveInitialCapacity` checks the 32 MiB denomination
and claims 131,104 B on the original queue per side. Each installed limit
includes the 617 B role setup and 4,112 B JOIN. Under the pair lock both
remaining balances must independently cover the maximum of 606,208 B
(two 262,144 B directions, 65,536 B control and a 16,384 B floor).
At this decision the minimum total is 610,937 B per side. The maximum
is an admission test. Hold the two ends, 60,791 B remaining protection
and one selected 16,400 B RESULT per side. Conversion to a debit leaves
21,129 B charged including setup. A proven unstarted write restores its
selection through cleanup. A partial or ambiguous write stays charged.

Either shortfall denies both successes. With at least 37,513 B installed,
each side can still pay setup, a zero-ended refusal and the floor.
Below that, the component refuses ownership before reading. Each writer
uses only its own nonce. One successful output cannot start data. On
failure interrupt both sides and join both writers and physical closes
before releasing paid holds. Queue return also requires the caller's
release. [Pipe tests](../../internal/domain/route/join/pairing/result_limits_test.go)
observe both byte streams and block the second close after partial output.

An unmatched initial refusal has no pair timer. Apply the earliest of
its request deadline, original HELLO and 30 seconds from reservation to
the physical writer. Recheck the same bound after observing authority.
Expiry before output leaves 4,729 B charged. Timeout of an already
started refusal retains 21,129 B. Return that side's queue only after
physical completion, independently of the original waiting side.

## Isolated transfer after pairing

In the same build, [ServeLimited](../../internal/domain/route/join/pairing/result_limits.go)
selects continued relay before reading the operation. Both sides must
select the same lifetime. It shares matching, funding and both physical
RESULT writes with ServeInitial. Only the live pair can continue, under
the original HELLO deadlines. A completed receipt owns no stream.
[OpenLimitedJoin](../../internal/domain/route/channel/limited_join.go)
takes an already admitted local stream. On a raw leg it reserves 327,744 B.
On a nested role stream it requires the original TLS binding and Prefix budget.
The holder takes over that binding's frame buffers and dedicated account.
The two Session writers debit their own enclosing records. The holder sends
the version 3 operation and checks the local nonce, status, both ends and padding. Only the [dedicated reader](../../internal/domain/route/ardp/join_limits.go)
accepts lane-1 feedback. The ordinary codecs remain unchanged.

The isolated [holder writer](../../internal/domain/route/channel/limited_output.go)
caps a BYTES frame at the next half-window offer boundary when at least
17 charged bytes fit before that boundary. For example, from an initial
262,144-byte grant, bodies of 65,536 and 65,504 bytes plus two headers
reach 131,072 exactly. After a funded extension the remaining original
grant can carry a second half-window while feedback travels. With only
1–16 bytes to the boundary, a frame may cross it. The actual grant still
bounds every frame. Each extra header is charged and each extension
requires the same coverage. No change to peer framing is required.

Each holder and each Rendezvous leg keeps its own view of its dedicated
balance and both obligations. Each complete BYTES costs 16 plus the body
length. Each direction has a separate position. Validate the header
against the remaining grant before reading a body. Count output on
admission, restore only a proven unstarted debit and retain a partial
write on failure. Convert actual controls outside both positions. The
finite profile bounds simultaneous obligations to twelve of each kind in
each direction and an Entry-priced 8 KiB control budget total on both
directions per leg. Slots are reused only from ordered causal evidence:
a validated grant passes the previous end, a strictly advancing offer
subsumes the earlier offer it dominates at the receiver, and a new demand
round starts only after another complete frame is consumed. Repeated,
dominated or crossing reports retire only their own obligation and never
free another slot twice. Output obligations stay charged until physical
completion or a proven unstarted refusal; cancellation, deadline, EOF,
held or partial output and every sealed path retain the original slots.
A restored slot takes coverage only from remaining free balance. On nested
TLS, Interior and Entry returned-CREDIT coverage follows the same ordered
payload witness and fixed-size bound without returning spent debits. A
non-paid nested output keeps its payload witness and returned-CREDIT
retirement pending on the owning Session until its lower write completes;
refusal, error, partial output and cancellation publish neither.

[Pairing](../../internal/domain/route/join/pairing/relay_limits.go)
forwards each validated frame synchronously before reading the next
header on that leg. Under the pair lock take the minimum of the sender
and receiver offers and the two local covered ends. A separate control
writer per leg wakes only for ready feedback and recomputes at its output
turn. If the opposite pump wins the same writer with feedback already
ready, it serves one control before BYTES. Each turn checks both sides.
A started physical frame still blocks subsequent output on that leg.
A grant must advance and leave at least 17 bytes at selection. A demand
may cross a usable grant. Regenerate a demand only for a deficient
receiver, once after forwarding through the blocked position.
Keep the two maxima on a dominated offer, including one behind the
current position. Charge the incoming control once without repeating
an existing grant.

The caller supplies the original lifetime and a fresh observation
(`check`). In the serving path [Receiver](../../internal/domain/route/receiver/receiver_unix.go)
uses [Authority.Hello](../../internal/domain/route/role/authority.go)
for this observation. A change to the next answer alone sends no stop
signal. In the isolated relay the selected writer observes both sides
outside the pair lock. A refusal observed by a pump or writer seals
admission under that lock before returning the error. Output admission
checks the seal, both original contexts and both HELLO deadlines under
the same lock as the debit. Caller cancellation therefore fences output
even before its interruption callback runs. If the first refusal arrives
on the output side's post-write observation, retain the started charge
and stop the pair. The sealed terminal tail still checks its own caller
and deadline before converting protected CLOSE capacity.

The [holder writer](../../internal/domain/route/channel/limited_output.go)
splits the caller's ciphertext to the applied grant. With an actual
pending write and less than 17 bytes it emits one empty demand, then
waits outside physical output. A partial crossing grant leaves the
request live. One reader lends the validated body in its existing frame
buffer to Service. While that loan drains, a 24-byte control scratch
allows the same reader to process a following GRANT, DEMAND or ACCEPT.
It checks the next header but waits for the loan before reading another
BYTES body or applying EOF or CLOSE. A control behind a second body
still waits. Interruption revokes the loan under the holder lock.
A nested credit wait subscribes once to both Interior and Entry so
a shorter deadline on either level takes effect even when the other
level lacks CREDIT. Both credits must cover the projected piece.
Neither grant nor consumption is a
Connection ACK. Directional EOF preserves the opposite direction.
Explicit CLOSE and cancellation retain original deadlines and join the
pumps, control writers and physical closes before queue return. Cancellation
seals the holder's account synchronously under its accounting lock before
any pending writer observes a late result; that result neither releases nor
adds busy coverage or slots.

The [nested pairing tests](../../internal/domain/route/join/pairing/nested_pair_transfer_test.go)
prepare both holders over the original Channel OPENs, role TLS readers
and parent Sessions. They independently decode the wire at Entry and
Interior and compare physical debits with each Session. In either role
order the four bodies of 65,536, 65,504, 65,536 and 65,504 B occupy
20 pieces and cost 262,144 / 262,904 / 263,664 B. The tests hold the grant
while the writer waits at 262,144, then apply 393,216 on the same pair.
They separate the resulting 131,072 B from feedback and lower CREDIT and
exercise reciprocal waiting, cancellation and a live neighboring child.
Each bound JOIN reuses its two charged 16,400 B enclosing outputs, one
at Interior and one at Entry. The current paid turn selects its own buffer
even when two children share Entry. The lane writer retains that buffer
through synchronous output and clears the used span on success or failure.
Neither a waiting sibling nor an ordinary control borrows this storage.

The sustained cases exchange 4,194,304 B plus 131,072 B in each direction
on raw pipes in both starting orders and on both nested TLS levels with
and without a sibling. In the nested transfer the test lets the actors
block before releasing one pending OFFER per leg for 32 turns. It then
releases both gates. Immediate feedback can avoid DEMAND, so this schedule
deliberately exercises more than twelve holder offers, holder demands and
relay grants. Controlled account cases prove reuse for each class and
direction. Live holder and relay samples observe a
simultaneous offer, grant and demand peak bounded by twelve slots, busy
coverage at most 8 KiB and the protected 16 KiB floor. The cases match every
JOIN, Interior and Entry debit to the actual frames, preserve a live sibling,
and return all installed reservations, queue capacity and shared slots.

### Repeatable isolated refill on the original side

After pairing, the [holder](../../internal/domain/route/channel/limited_refill.go)
and [Rendezvous](../../internal/domain/route/join/pairing/refill_limits.go)
can each receive one live operation at a time, bound to that same admitted
stream and rearmed after each successful exchange for future actual work. A
small installed balance alone supplies no purchase permission. The holder
starts preparation only for actual work below 16 MiB, counting selected output
once. A definitive local shortage before presentation leaves the covered range
usable and permits a smaller answer on demand; it halts further preparation
without retry. Local Finish and every verified peer CLOSE also halt new
preparation. `present` remains the owner's callback and must supply a fresh
token for each attempt. At Rendezvous the pair lock remembers a fixed
16-entry SHA-256 history of used refill tokens and rejects an exact replay
before calling the spend callback; durable single-use presentation remains
with the receiving Admission owner.

Lane zero uses the existing class-2 ADMIT and successful ACCEPT with the
original 65,536 value. The 371 B request leaves a positive old remainder of
at most 32 MiB at its accounting position; the receiving owner must return
that exact remainder plus 32 MiB, and the resulting balance is at most
64 MiB. Both views retain intervening charges, positions and promises; no
spent or held byte is returned. The 21 B reply converts protected control
once. At Interior and Entry the exchange costs 468 and 544 B respectively,
before separate CREDIT. No position advances. Only one exchange may be live
per account: the holder requires `refillIdle` before preparation and returns
there only after installing the increment; Rendezvous keeps `cancelRefill`
until the ACCEPT physically completes, so the next ADMIT is possible only
after that output returns. The holder requires both successful physical
output and its matching live reply, in either completion order. A missing,
unsolicited or invalid reply retires the channel.

Every accepted exchange adds exactly 32 MiB and leaves the account ready for
the next preparation after real work again falls below the 16 MiB watermark.
Peer CLOSE(0/1/2) or a reply arriving before a selected ADMIT's ACCEPT cannot
replace that ACCEPT. Before ADMIT selection, peer CLOSE(2) retains the coarse
coverage exhaustion outcome even when the local preparation owner returns
later. On fully paid work, the preparation's own cancellation or a definitive
local shortage without a token permits a clean Finish whether the owner
returns before or after CLOSE. Independent and mixed failures remain in the
joined result alongside the peer outcome. Once the writer selects ADMIT, peer
CLOSE cannot replace ACCEPT. Local Finish waits at most one second within the
original deadline for that reply. If verified ACCEPT and then CLOSE(0) or
CLOSE(2) arrive before the original ADMIT write returns, the reader stops and
leaves the peer outcome with that writer. No further output is selected. A
successful, still current return installs the increment once and reports the
same EOF or coverage exhaustion as a return before CLOSE. Failure, wrong or
insufficient balance, token replay, duplicate reply while no exchange is
awaiting, cancellation, expiry or an unstarted, partial, held or ambiguous
write prevents installation; the first increment and all already charged
bytes stay intact. Peer exhaustion remains visible alongside any such error.
The holder keeps its reservation until the preparation owner and physical I/O
have joined.

The [local pair cases](../../internal/domain/route/join/pairing/refill_limits_test.go)
start one leg at 627,337 B including 21,129 B setup, leaving the full 606,208 B
admission bound. They supply the admitted remainder directly at the existing
component boundary. They do not simulate spending the preceding part of a
right. The other side and both parents have full initial coverage. Four
65,536 B frames reach the original end exactly. The funded holder can
restore after each two. The low holder must wait for ACCEPT. Its new offer
and the two restored local ends permit the intersection at 524,288 B.
Only the lane-1 grant releases the writer. No Connection ACK participates.
`TestJoinLimitRefillCycle` and `TestJoinLimitRefillCycleNested` carry 9 MiB
in each direction on pipes and both nested TLS levels in both starting
orders, reach at least two sequential successful exchanges per side and
check every balance, remainder, debit, `Wait` and returned reservation.
`TestJoinLimitRefillSimultaneous` and its nested variant hold presentation,
spend, ACCEPT and grant independently while both sides and directions run
short and cross traffic during preparation and exchange. After the first
success, `TestJoinLimitRefillExhaustionAfterSuccess` proves retained
definitive shortage without retry, the smaller reduced extension,
CLOSE(2), the preserved cause and exact returned resources.
`TestJoinLimitRefillSecondExchangeFailures` and
`TestJoinLimitRefillRearm` cover, after a successful exchange, owner refusal,
wrong or insufficient balance, token replay, duplicate or invalid replies,
peer CLOSE(0/1/2) while awaiting ACCEPT, cancellation, deadline, Finish,
crossing ACCEPT with late write failure, and partial or held physical writes
on both holder and Rendezvous views; no case installs an extra increment,
each view delta is exact for injected or unreceived bytes and independent
errors stay joined. The same cycle tests extend the T4.5 interaction: more
than twelve offer and grant cycles reuse slots with live holder and relay
peaks bounded by twelve slots, busy coverage at most 8 KiB and the protected
16 KiB floor, while every JOIN, Interior and Entry debit and returned
reservation matches the actual frames.

The S composition in
`internal/domain/node/admission/join_paid_refill.go` connects that Route pair
to receiving Admission and the Hosting budget. The paid JOIN test holder in
`join_paid_fixture_test.go` uses `JoinPresentation` to bind Stock to the exact data
JOIN hello and mark it durably before returning a token. Only
a definitive local empty shortage before consumption becomes
`channel.RefillShortage`. `AcceptJoin` checks the receiving owner's exact
recipient, binding, class and possible deadline through
`receiving.Owner.JoinLimitDeadline` before any reservation or spend, reserves
initial Hosting work and termination before the receiving owner spends the
class-2 right, and retains the original Hosting reservation inside an opaque
`JoinCustody` on Route capacity until physical join. The raw reservation never
leaves that composition; returns occur only through Route capacity and Grant
release. `JoinRefill` reserves the full additional provider work against that
custody, verifies and spends once through the receiving owner and keeps the
added coverage until the pair physically joins. A refused attempt returns its
unused addition once; an exposed addition returns once through Route capacity
after joined release. An uncertain Hosting write keeps the original coverage
without installing the increment or returning the Stock presentation.

`TestJoinPaidRefillCycle` and `TestJoinPaidRefillNestedTLS` drive two
sequential paid replenishments per side in both directions, on pipes and both
nested TLS layers, with genuine durable receiving and Stock roots, Hosting
reservations, exact ADMIT tokens, `Wait`, charged and wire bytes, at most one
live presentation per account, twelve-slot peaks, 8 KiB busy coverage, the
16 KiB floor and more than twelve control cycles.
`TestJoinPaidPresentationControls`, `TestJoinPaidReceiverBoundControls`,
`TestJoinPaidOwnerCustody`, `TestJoinPaidStockReopen`,
`TestJoinPaidAuthorityChangeStopsExchange`, `TestJoinPaidProviderRefusal`,
`TestJoinPaidTokenAndBalanceRejections`,
`TestJoinPaidEarlyGrantAndCapacityRelease`, `TestJoinPaidHeldAndPartialAdmit`,
`TestJoinPaidExhaustionAfterSuccess`, `TestJoinPaidDurableRootsReopen` and
`TestJoinPaidHostingUncertainWrite` cover bound-right controls, rejected
recipient, binding, class and deadline before reserve or spend, durable
marking and reopen, owner custody and single return, authority change after a
paused `ReserveRefill` I/O, provider refusal, wrong or replayed tokens and
balances, early Grant or capacity release, held and partial ADMIT writes,
retained shortage after success, reopened durable roots and an uncertain
`JoinRefill` provider write. Failed pairs compare accounted bytes with the
actual holder and relay writes: a selected or started frame is charged, only
Unstarted rolls back, and at most one complete maximum frame remains
unaccepted on wire. Stock reopen does not restore a spent permission or its
tokens. An uncertain Hosting write retains its original coverage and reference
without installing its increment or returning its presentation. The isolated
model cases below supply local inputs at component boundaries; these genuine
T4.7 cases compose original owners in the S profile only. The
Prefix completes the dependent OPEN and role presentation, the
Receiver reserves the initial JOIN capacity before any token read and
serves the bounded role stream, and the Node runtime admits the
initial pair through `AcceptJoin` and retains its `JoinRefill` until the
channel lifecycle cleanup. The loopback scenario below exercises that whole
chain, including the Node Carrier exchange. The loopback scenario itself uses
test-host compositions; the isolated installed Endpoint exchange below adds
real installed Reader and Publisher applications and Service Connection under
test-only tags. Neither establishes a serving or qualified installed consumer,
installed memory or Carrier qualification.

The isolated Connection component under S separately owns
the ADR-0143 Connection v4 wire edition and bounded record actors
(`internal/domain/connection/edition_connection_limits.go`, `limited_codec.go`,
`stream_limits.go`). Its ordinary kind-5 ACK is exactly 24 bytes carrying
`AttachmentGeneration`, `R` and `L`; Terminal receipt and confirmation remain
17 bytes with markers 1 and 2; initial and replacement reports bind to the
current TLS/exporter Continuity and generation, and the replacement
installation ACK uses the ordinary shape with `R` equal to Continuity
`ReceiveNext`. Component tests cover both roles and directions over pipes, TLS
and nested TLS, ordinary stream and fixed-record framing, initial and
replacement installation including replacement after an incoming Terminal,
growth to 4 MiB, dominated, crossed and foreign reports, final-end Terminal
settlement and an ambiguous physical write.

`stream_limits.go`, `limited_steps.go` and `stream_edition_limits.go` bind one
per-Reader or per-Publication memory claim to the original Stream and run its
serialized read/write actors. Application read, write and close steps park
outside authority fences and recheck the original queue, offsets and recovery
deadline before copying; `limited_recovery.go` retains the first loss cause,
proposal ownership, replacement installation and joined retirement while
`stream_retirement.go` joins the original actors before releasing memory.
`reader_setup_limits.go` orders the isolated Reader's Submission Control
exchange before the classified JOIN reservation because that reservation
refuses a live sibling child while it is held. The installed Reader and
Publication compositions consume this owner in the harness described below.
The harness grants no serving or T5 qualification.

## Isolated Route and Admission edition

Under S only, Route and Admission implement the ADR-0143 S edition
without enabling it on any serving path. A keeps ALPN
`ardents-route-v3-data-join-2`, lane-zero kind 13 and pipelined Node OPEN.
S uses `ardents-route-v3-data-join-3`, lane-zero kind 17 and the mandatory
Node Carrier exchange. Service ALPN and `go.mod` are unchanged.

The inner data JOIN TLS pins exactly `ardents-route-v3-data-join-3` before
HELLO, presentation or spend on that side. The holder offers only that one
protocol (`internal/domain/route/transport/join_alpn_limits.go`), and the
Rendezvous server requires a client offer list containing exactly that one
protocol (`internal/domain/route/transport/tls/join_role_limits.go`). Missing,
empty, old (`-2`), ordinary, mixed or incompatible choices fail the TLS
handshake before role HELLO, token presentation or receiver spend; a later
version-3 RESULT cannot protect spent bytes and there is no downgrade retry.
`TestJoinLimitDataJoinALPNPinsBothSides`,
`TestJoinLimitDataJoinClientOffersOnlyIsolatedALPN` and
`TestJoinLimitDataJoinALPNPrecedesAdmissionSpend` cover both roles and both
sides of the selection.

A paid Forwarding parent uses lane-zero kind 17 with exactly big-endian u32
`1,572,864` (`00 18 00 00`; `ardp.ParentWindowFrame`, `ardp.CheckParentWindow`,
`window_limits.go`). Kind 13 remains only for an eligible child grant on a
non-zero lane; serving A retains kind 13 on lane zero and rejects kind 17.
Both sides reserve their paid receive window before offering or echoing, the
holder requires the matching echo before Stock presentation, and the receiver
checks the exchange before its `Admit` spend. Wrong kind, value, lane, role,
direction or order is refused before effect and without spend. Direct
restricted Bootstrap keeps HELLO plus its one-byte BOOTSTRAP exchange, gets
neither the paid window nor kind 17, and BOOTSTRAP after a paid window is
refused. The S ARDP oracle is `TestJoinLimitParentWindowCanonicalBytes`; the
role, receiver and prefix cases are
`TestJoinLimitPresentForwardingRequiresReservedWindowBeforeIO`,
`TestJoinLimitPresentForwardingRefusesInvalidWindowBeforePresentation`,
`TestJoinLimitPresentForwardingEchoPrecedesPresentation`,
`TestJoinLimitForwardingWindowReserveBeforeEchoAndSpend`,
`TestJoinLimitForwardingWindowRefusesBadOfferBeforeEffect`,
`TestJoinLimitForwardingWindowOrderAndRelease` and
`TestJoinLimitDirectBootstrapKeepsBootstrapExchangeOnly`.

Every fresh Node Carrier, including Bootstrap, completes mutual TLS, outer
HELLO and successful ACCEPT, then the dialer sends lane-zero kind 17 and the
receiver echoes the same value before any OPEN
(`receiver/node_carrier_edition_limits.go`). On this Carrier kind 17 checks
only the edition and grants zero credit. An early OPEN is refused before child
allocation; only after the echo may OPEN carry the bounded initial handshake
in the same flight. Both sides charge the two 20-byte frames (40 bytes total)
to the Carrier setup reserve, and that charge remains after ordinary `Admit`.
Both waits use the existing original setup deadlines within the two extra
round trips of ADR-0121: the receiver bounds the exchange by the earlier of
its ten-second setup end and the HELLO deadline, then restores the HELLO
deadline; the dialer bounds it by its existing setup end before restoring the
HELLO deadline. Missing, wrong, reordered or unexpected forms are refused in
both directions. `TestJoinLimitReceiverOuterExchangeDeadline`,
`TestJoinLimitNodeCarrierEditionExchangeHelper`,
`TestJoinLimitReceiverOuterEditionAndOpenOrdering`,
`TestJoinLimitNodeCarrierSetupChargeAndOutgoingEnvelopes`,
`TestJoinLimitNodeCarrierIncomingOpenEnvelopes` and
`TestJoinLimitNodeCarrierPipelinedInitialFlight` cover these cases.

Pool reuse is limited to the checked directed pair whose current original
peer, duty, profile, selected Carrier and Epoch activation all match and
whose current authority revalidates; a changed fact retires the ready Carrier
and opens a fresh one after the previous borrower joins
(`TestJoinLimitCarrierPoolReuseRequiresExactOriginalFacts`,
`TestJoinLimitCarrierPoolValidationFailureDoesNotTouchReadyCarrier`).
Ordinary and restricted children may share that pool inside S without sharing
Admission authority (`TestJoinLimitOrdinaryAndRestrictedSharePooledCarrierLanes`).
On an authenticated Node Carrier only the 50-byte Node OPEN envelope is
accepted; Endpoint-role OPEN stays exactly 49 bytes and rejects an injected
restriction byte. The forwarding owner derives the last Node byte from the
actual admission: 0 grants nothing, while 1 binds before TLS allocation and
propagates only along the restricted path to the current Issuer or the pinned
Authorization duty of the delegated profile. There is no private ADMIT, no
relabel after issuance and no derived absence of the byte. A wrong Node,
duty, digest, purpose or restricted destination is refused before dial, reuse
of a ready Carrier or forwarding any bytes. These cases are
`TestJoinLimitForwardOpenAcceptedOnlyAfterExactFacts`,
`TestJoinLimitForwardDerivesRestrictionByteFromAdmission` and
`TestJoinLimitRestrictedNodeOpenBindsBeforeTLS`.

The isolated S loopback composition below carries real protected traffic
through the local development roles with genuine Stock, Admission and Hosting.
The isolated installed S Endpoint exchange below additionally composes the
installed Reader and Publisher applications and Service Connection under the
installed test tag. These checks grant no serving, installed, Carrier or
T5/T6 qualification.

### First isolated S loopback exchange

`TestSJoinLoopbackTransfer` and `TestSJoinSustainedRefill` in
[`internal/domain/node/receive/join_s_unix_test.go`](../../internal/domain/node/receive/join_s_unix_test.go)
start the genuine Node compositions for eight Forwarding duties and two
Rendezvous JOIN duties on loopback TCP/TLS, open two original holders through
`session.OpenJoinContext` with real Stock, Admission, Hosting and selection
roots, pair both sides at the rendezvous, check each original
source/responder binding, and exchange protected bytes in both directions.
The first test carries 96 KiB per direction; the sustained one carries 26 MiB
per direction (more than 48 MiB combined on each side, with 64 MiB provider
work), crossing several 16 MiB watermarks and completing multiple paid
ADMIT/ACCEPT refills on the dedicated JOIN account and both enclosing
Forwarding parents before closing streams, Prefixes, contexts and nodes.

The local chain preserves each enclosing role TLS record as one ARDP frame:
the receiving node-carrier lane enables `PreserveWholeWrites` for Forwarding
and data-JOIN roles, and the accepted JOIN role stream and holder side bound
TLS writes to `JoinPieceBytes` (16,256 B), so each record fits the enclosing
S Entry/Interior BYTES limits. At Entry level, the enclosing Interior
session's own service frames pass as ordinary session traffic rather than
JOIN data: the wrapped zero-body EOF (54 B), a two-byte TLS alert record
(40 B), the interior's lane-zero refill ADMIT (409 B) and its matching ACCEPT
(59 B). The profile hook `parentControlOutput` marks that parent ADMIT and ACCEPT as
control for output classification and returns false in the serving build.

Graceful isolated termination uses `Seal` to deny new external writes and
refill preparation without I/O, `CloseGraceful` to emit CLOSE(0) after
preceding writes without waiting for opposite EOFs, and `CleanupResult`
to retain only actual owned physical
failures after `Wait` joins. EOF-only terminal errors are filtered from the
joined close result, while peer CLOSE(0) evidence remains bound to the
original stream by `CheckOwner`. A single graceful close deadline covers
writer acquisition, physical output and the pair reply.
A clean peer CLOSE waits for an already started graceful CLOSE write.
The original deadline, external cancellation and physical errors still apply.
Entry charges its own 17-byte lane CLOSE to the ordinary parent balance.
Only the protected Interior CLOSE reaches Entry as a 55-byte BYTES enclosure
against the nested terminal reservation.

Replenishment of the enclosing Forwarding parents runs from
`Joined.startLimitedFunding` on Read and Write. Already covered traffic
continues during the original attempt. The holder defers new inner refill
preparation and smaller shortage extensions while the attempt is pending.
Completion wakes the writer to reconsider offers without new DATA. A
definitive local shortage leaves existing coverage usable. Other failures
seal the live holder and remain with the acquisition through join.
`JoinChannel.TrafficReady` observes both parents'
16 MiB watermark (and the joined account when present), and `FundTraffic`
replenishes the parents while the dedicated JOIN level refills itself through
its lane-zero ADMIT/ACCEPT. The receiving
composition reserves `pairing.InitialCapacity` before reading or spending any
token, serves `ServeLimited`, and drains cleanup registered for the exact
channel after the pair and its original join.

### Paid one-operation limit

`edition_limits.go` applies the ADR-0143 paid
one-operation limit to exactly the paid Control purposes: Issuer (1),
reachability (3, Descriptor lookup and publish), Introduction submission (5)
and Permission authorization (8). Each direction of one paid operation child
admits at most 32,768 ciphertext bytes in at most 64 Interior BYTES of at
most 16,278 B each over the whole exchange, including TLS handshake,
admission, operation, reply, alerts and shutdown. `CREDIT` never resets
either lifetime total. The originating lane counts output before physical
emission and the receiving lane counts input before delivery; an excess is
refused without output or retires the receiving session with the paid limit
error. Registration (4), JOIN, Forwarding and restricted Bootstrap retain
their own bounds: restricted Node Carrier children and dedicated Bootstrap
role sessions marked by `RestrictBootstrap` on both peers skip the paid and
ordinary Forwarding envelope prices. Eligible relay legs keep framed
one-to-one opaque bodies within 16,278 B (16,316 B for ordinary Forwarding
and 16,278 B for data JOIN). `paid_operation_limits_test.go` covers the
purpose map, writer and input boundaries, fragment counts and the restricted
exemptions; `TestJoinLimitForwardingBoundaries` in `join_relay_test.go` covers
the relay body bounds.

### Isolated Stock sibling and single dispatch

In the isolated issuing Source, one protected Stock sibling may coexist with
the admitted JOIN reservation on the same Interior session. `stockCount`
lets only reserved serialized control terminal OPENs pass while the JOIN
envelope is held. The one-side dispatch (`nestedDispatch.single`) classifies
every enclosing Entry record at the sole Interior reader, keeps the account's
own CREDIT envelope, allows the Stock sibling outside the JOIN accounts and
bounds an ordinary enclosing record by `nestedEnclosingMaximum` (16 KiB minus
the TLS record overhead). `classifyOrdinary` matches an ordinary Interior
frame or EOF to its enclosing Entry record, consumes only free coverage and
preserves the real ordinary debits on both parents. `siblingOutput` routes
an ordinary sibling terminal's enclosing Entry record outside the JOIN
reservation; `parentControlOutput` also marks the parent ACCEPT beside ADMIT.
`nested_account.go`, `nested_siblings.go`, `join_capacity.go` and
`physical_output.go` own these rules; `nested_stock_sibling_test.go` covers
the Stock sibling while JOIN is live, the single dispatch and ordinary EOF
classification.

### Isolated installed S Endpoint exchange

`TestSInstalledEndpointByteStreamTCP`,
`TestSInstalledEndpointSustainedTCP` and
`TestSInstalledEndpointRecoveryTCP` in
[`internal/domain/endpoint/s_endpoint_installed_linux_test.go`](../../internal/domain/endpoint/s_endpoint_installed_linux_test.go)
run in the Ubuntu VM as an unprivileged system service with the installed
worker binary and the `document_worker_installed` test tag. They compose the real installed Reader
and Publisher applications, Funding Source and selection roots, Connection
v4 stream ledger and actors, Prefix, Forwarding, JOIN, Rendezvous, Admission,
Stock and Hosting. `TestSInstalledEndpointByteStreamTCP` carries 64 KiB in
each direction. `TestSInstalledEndpointSustainedTCP` carries 26 MiB per
direction across several 16 MiB watermarks, requiring the original JOIN
admission once per side and multiple accepted lane-zero JOIN refills on both
sides. `TestSInstalledEndpointRecoveryTCP` exchanges bytes, closes the
original same-duty Rendezvous receiver, starts a replacement listener on the
same configuration and continues the same Endpoint byte streams over fresh
JOIN admissions on the replacement physical path (at least four admissions).
These tests are test-only evidence in the isolated profile; they establish no
serving S edition, installed qualification or T5 acceptance.

## Isolated accounting model

[ADR-0143](../adr/0143-separate-receive-limits-replay-and-paid-join.md)
applies to S development only. The [holder model](../../internal/domain/route/channel/paid_horizon_test.go)
uses one lock per physical parent pair. It counts two promises per side,
reserves control and CREDIT separately and rejects a third side before OPEN
without relying on a future loan. [Restoration](../../internal/domain/route/channel/paid_restoration_test.go)
distinguishes live coverage, full admission and a final smaller offer.
The [pair model](../../internal/domain/route/join/pairing/paid_intersection_test.go)
checks the intersection and retains demand through crossed reports. Its
events represent ordered, validated inputs and physical charges.

Run `go test -race ./internal/domain/route/channel ./internal/domain/route/join/pairing -run 'Test(Paid|Funded)' -count=1`.
These test-only models assume the specified packing, prepaid envelopes,
original authority and joined events. They exercise finite schedules.
They do not by themselves implement the remaining Route/JOIN wire changes or
establish actual queue peaks, control reuse, Stock availability, proof of
launch exclusion or either Carrier's progress. A remains the only serving
edition.

## Reproducing evidence

`Joined.CommitOriginal` observes the genuine retained parents before entering
their Source-before-Responder barriers, then takes the original Acquisition
mutex for a bounded local handoff. It compares the same published stream,
callers, admitted child deadline and original parent seals. The consumer may
compare its own local authentication/authority state there; it must perform no
foreign observation, I/O or join. Connection uses this barrier for initial
record-actor ownership transfer, without obtaining another JOIN or extending
its admitted lifetime.

The original Acquisition and Joined child expose a read-only `CleanupResult`
only after actor completion, borrower return and original completion notification.
`Close` still retains EOF/refusal and every physical error. The separate receipt
contains actual owned physical write/close failures, not an unsuccessful exchange
or missing peer Terminal. Connection and Instance use it for original Execution
cleanup accounting; a failed Attachment cannot manufacture another Job, while
actual cleanup failure still denies effects. `InterruptIO` interrupts this exact
child and performs no new physical deadline operation once framing is already
stopped. Neither interface supplies successful JOIN, Service or recovery authority.

The exact lower framing lane separately retains `CleanupResult` after its Close
has joined the original writer. `JoinChannel.ParentCleanupResult` additionally
requires the original control hold to return. JOIN retains the full parent Close
outcome separately from this physical receipt. A refusal before physical output
does not fabricate an upper write failure; a started write or actual close or
resource-return failure remains with its original owner. A lower owner's earlier
failure is not reassigned to an upper Close that emitted no new failing output.

`Joined.DecodedPeerClose` projects opaque evidence from the exact dedicated
child's canonical decoder after clean CLOSE(0). It identifies one original JOIN
and grants no Service authentication, active channel, recovery or successful
cleanup. Local closure, directional/raw EOF and refusal cannot mint that fact;
copied or foreign streams cannot consume it as their own. Connection separately
checks complete authenticated Terminal state, absence of additional plaintext
and original logical authority before using it for bounded control-tail
retirement. Physical cleanup still joins and retains its actual result.

Reader's `Joined.CheckSourceCaller` requires the original scoped Source borrow,
matching caller, Network/profile and absolute bound. It checks that provenance
and local seals before and after the full original acquisition observation.
Physical generations retain that Source scope's exact leg and authentic
observer; this operation observes those facts once and grants no detached or
cached accepting result. A foreign scope, replacement borrower or copied stream
cannot reuse the match.

`make route-check` runs the complete new Network/Admission/Hosting/Route and
command race profile plus architecture isolation/profile checks. Both selected
Carriers, local durable filesystem, counters, loopback and race compiler are
required; missing prerequisites invalidate execution. Repository quick/full
gates remain separate pre-integration requirements.

Genuine command scenarios use signed current Network, independently signed
permissions and blind token batches, separate stock/spend roots and real Hosting.
They exercise encrypted 96 KiB traffic, compiled paired consumers, stocked
original-Source loss, cancellation after real presentation, unchanged choice
across physical reopen, exact old-handle refusal and failed-close retention
through EOF. Ephemeral mutually pinned fixture TLS proves the stated opaque
transport/crypto boundary, never Service Instance authentication.

Transport-local real-pipe controls cover the RESULT barrier, retained input,
wrong/conflicting arrivals, deadlines, selected CREDIT cleanup, partial terminal
failure, cancellation/join/release, callback failure and exact role-lock handoff.
These mechanical fixtures supply no successful neighboring authority. Source
identities, commands, preserved failures and results belong in the selected
GitHub issue. None of this establishes complete Route, opaque recipient ACK,
Publication, installed qualification or privacy qualification.

## Local allocation exhaustion during JOIN preparation

The 16 MiB threshold starts preparation. Missing local stock or a Forward
or Control allocation refusal before token presentation leaves paid traffic usable on the same
live acquisition. Retain that one outcome without retry. Charge each covered
frame through all original layers and preserve the 16 KiB control reserve
for payload admission. Surface the refusal when the frame needs an additional right.
A local shortage alone is no physical cleanup failure. Authority, deadlines,
cancellation, uncertain presentation, network and mixed failures retain
their existing stop and cleanup rules.
