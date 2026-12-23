# Isolated retained Route prefix

The new Route operation is a retained Entry/Interior protected prefix, composed
only with new Network, Admission and Hosting under the
[migration contract](../development/route-migration-contract.md). The
[protected Route protocol](protected-route-protocol.md) owns accepted wire,
Carrier, role, lifetime, credit and scheduling rules. This owner adds no quota,
selection, retry or privacy-policy amendment.

## Responsibilities and authority

`internal/domain/route` owns role-purpose eligibility and Node/key/family
conflicts. `selection` owns exclusive independent Entry and Interior roots,
committed ordered alternatives, original horizons and monotonic floors. It
retains exact duties from one coherent Network observation and rechecks with
fresh `CurrentRuntime`/`MatchDuty`; transport failure does not redraw a pair.
Known locally controlled identities and families enter selection as exclusions.
Entry and role selection keep their own state locks free during Network
observations. A role checks its original admission and retained Entry set
before writing Interior and before issuing the Leg. The selection attempt
requires the same Network profile binding across its observations and uses
the latest observed time for its final checks. Closing an owner seals new
effects and waits for its original observation before releasing its lease.
Reader setup bounds its own selection on the participant's shared installation.
Selection rechecks the calling setup after Network observation and before each
Entry or Interior generation write or retained pointer repair. Once a write
starts, Selection finishes that transaction. Cancellation between the two
writes preserves the committed Entry and leaves Interior at its original floor.
The installation keeps its participant-scoped Network observer for other callers.

Local Prefix and Bootstrap pass their caller through Entry opening, Interior
borrowing and selection. JOIN uses its context caller for the shared roots.
Each physical Source or Responder selection checks both the original context
and opening callers and their derived lifetimes, even before asynchronous
cancellation propagates. A canceled physical opening releases its generation
without binding later selections to that caller. Closing the JOIN context
returns the role borrowers before releasing the installation.

A newly selected Interior expires at the earliest of its thirty-minute limit,
its members' duty expiries and the retained Entry Set's absolute deadline.
The Leg also ends by that Entry Set deadline. At scheduled rotation the role
derives Interior from the installation's newly committed ordered pair.
The v1 Interior record stores that ordered pair with the individual duty
expiries, and the Interior's own selection time and deadline. It omits the
source Entry Set's selection time, deadline and generation. An older record
can therefore outlive its source set. While its pair matches, the current
Entry Set bounds the issued Leg. A pair mismatch refuses until the recorded
Interior deadline, including after reopening the roots.

`selection.InitializeInstallation` explicitly prepares empty Entry and declared
role Interior histories in existing vacant roots under a current Network
observation. It selects no members and refuses complete or partial prior
attempts. Endpoint's initial offline preparation is the real consumer.
`OpenRetainedInstallation` opens the Entry history and original non-creating
lease; its role borrows likewise require existing Interior histories. Participant
funding uses that retained path. Lost contents or an absent role directory
cannot draw another pair. Marker/lease/floor refusal, canonical bytes, pointer
recovery and original six-hour/thirty-minute horizons remain selection-owned.
These local storage boundaries do not qualify installed Route or Service work.

`ardp` owns canonical generation-three frames and HELLO. It rejects invalid
header kind/lane/length before body allocation or reads. The lower `transport`
owns the portable stream/exporter contract, exact accepted profile identities,
literal endpoint validation and shared authentication/error classification.
`transport/tls` owns the actual exact-key TCP/TLS implementation, direct/Node
classification and finite handshakes. [ADR-0136](../adr/0136-return-quic-from-patched-official-source.md)
returns QUIC to the nearest closed release in stages. Until the Carrier selection
admits it (#1081), Route rejects its recognized signed profile before selection,
activation, socket or token effects; canonical Network bytes remain unchanged,
and the QUIC runtime adapter stays removed. Prefix and receiving composition select the actual adapter directly
from the already selected profile, without fallback. The former `carrier`
package is removed; shared actual-adapter behavior tests belong to the actual opening/composition
owner and exercise TCP/TLS plus deferred-QUIC refusal of the lower contract. Lower transport
imports neither adapter, including in tests.
The shared TCP and QUIC listeners each retain one original accepting lifetime
and finite concurrent authentication capacity. On QUIC a connection keeps its
original reservation through TLS, first-stream acceptance, and handoff or joined
disposal of the result. Each native arrival keeps its original at-most-ten-second
bound, which scheduling cannot renew. Already canceled or closed
Accept callers neither dispatch nor latch a timeout. An authenticated queued
carrier remains listener-owned until the original waiter passes its handoff
check. Close seals admission, interrupts original acceptance/authentication,
joins all waiters and closes untransferred carriers before publishing its
retained native result. A late physical Close error remains distinct from a
peer refusal; cancellation or a completed handshake cannot erase it.
`channel` owns portable parent/child framing, finite credit/queues, serialized
physical output and joined retirement. `prefix` owns its exact generations and
terminal openings; `join` and `introduction` own their holder operations.
Opening and receiving OPEN admission share 256 ordinary child slots plus two
reserved control slots for Issuer, Reachability, Introduction and Submission.
Controls use ordinary slots first; the original reserved/ordinary classification
lasts until joined child Finish or joined parent Close. Child CLOSE alone does
not return its claim. Both Endpoint and Node envelopes retain the same limits,
within the unchanged shared-principal 1024-child, memory and parent-byte bounds.
If only the shared child budget is full, the receiver charges the incoming
OPEN and consumes its ID. Existing children keep their credit and continue.
The refused ID receives no lane, credit or handler. The reader reserves a
CLOSE(1) reply only when the session's control queue has zero bytes reserved.
The reply occupies 17 of its 16,384 bytes from preparation through writer
completion, leaving 16,367 bytes for ordinary controls. Further refusals
reserve nothing during that interval. An existing control reservation leaves
the request refused locally and the peer's original opening deadline in force.
The reply uses the parent's byte allowance and current authority within the
earliest of the OPEN deadline, parent deadline and one-second cleanup bound.
A repeated ID or an OPEN above the session's own child limit retires the
session. The session joins its refusal writers and retains any physical failure.
Nested framing retains successful lower output counts separately from the
lower lane's actual physical failure. Successful lower bytes followed by a
retirement refusal leave the upper frame incomplete and its full work result
failed; they do not manufacture a native cleanup failure. Raw partial-write
failures and the lower owner's actual physical failures remain retained through
joined cleanup. No incomplete frame supplies a clean terminal or accepting fact.
Reader composition also requests one unpresented Source Entry/Interior pair
while preparing the current Rendezvous Forward batch through its live admitted
Source. Admission retains these genuine tokens in the original holder's finite
Stock; it grants no later Job or transport authority. After original Source
retirement a new qualified caller opens its own admitted channels with fresh
duty/time checks. Bootstrap remains consumed, quotas are not refunded, and
insufficient stock or allowance still refuses. No live Source or original Job
is borrowed by the next request.

An opaque `SourceScope` retains the genuine original Source caller, selected
leg, authority observer and absolute bound separately from physical readiness.
Connection's Reader checks that scope for logical effects and owns its returned
physical completion. After the finite Connection proposal, an exact opaque
`SourceHandle` acquires the current physical generation, joining an ended one
before fresh genuine reservation and Stock preparation. Lookup, capsule
submission and JOIN use that same handle; the transferred JOIN claim cannot
follow a later generation. The original leg and absolute bound remain fixed,
and every operation still checks genuine current authority and finite rights.
The scope grants no accepting authority. Scope retirement seals logical effects
before joining original physical users, returning the quiet claim and retaining
actual late cleanup failures. Its repeated Close returns the same joined result.
Joined generation work remains separately observable after physical retirement;
Connection retains that original outcome if the next acquisition refuses before
returning a handle. It supplies neither a live Source nor accepting authority.
`receiver` owns listener/dispatch, directed Node Carrier reuse and receiving
Grant retirement. The intermediate `operation` package is removed.
`role` owns the shared portable original-duty/profile reobservation and exact
HELLO purpose/recipient/deadline checks, including fresh nonce construction.
Nonce construction uses the retained original recipient and generation, which
grant no authority. One fresh observation after nonce creation validates the
complete HELLO before handoff; transport still checks around each owned I/O.
It also owns the shared holder handshake and negotiated exporter binding;
the supplying Stock owner durably presents bytes, and original-caller checks
surround HELLO, presentation I/O, ADMIT and ACCEPT. The receiving Grant and
its physical retirement remain with the receiving operation.
Prefix, JOIN and receiving call this owner directly at their effect boundaries;
it grants no transport, token, reservation or replacement authority.
Prefix also owns pair publication with the original Source-before-Responder
lock order. Context opening, final JOIN Context handoff and acquisition stream
publication use the same local transition. JOIN Context owns its context state;
it does not acquire another owner's generation mutex. The handoff performs no
Network observation, physical I/O or join while either Prefix lock is held.
The actual `prefix` package owns these physical generations and exposes opaque
Borrow, JoinBorrow and terminal channel lifetimes. It imports neither
Introduction nor JOIN consumers. `introduction.HolderRegistration` and holder JOIN keep operation bytes,
readers/writers and their retained terminal result; they cannot access Prefix
configuration, generation locks or lower lane/control-return callbacks.
Introduction terminal frame reads preserve Transport's actual peer EOF before
local Close, without decoding an operation's status or granting successful
termination. The original elapsed terminal bound remains an explicit refusal.
Native JOIN Context binds its concrete original Prefix objects once; its private
lifetime seam preserves absent/partial-opening cleanup without exposing a
successful test factory. Pair identity/lock-order tests stay in Prefix;
acquisition and nested-stream tests exercise consumer retirement separately.

Exact package/import directions are in the [package map](../development/package-map.md).

Responder observations fence the original Source caller before observing their
own authority, then fully reobserve that same Source before returning. No
transport effect occurs between these observations. Failed foreign observation
also retains original Source cancellation; it cannot publish a Responder or
transfer the caller's reservation. Each later effect still performs its fresh
checks, without retaining an accepting observation between calls.

`CheckResponderRendezvous` refuses a foreign original Source before observation
and independently checks the exact Rendezvous from both retained physical legs.
Publication consumes this narrow check after genuine Source-bound Responder
opening. It supplies neither nonce acceptance nor JOIN/Connection authority.

`CheckSourceScope` compares independently supplied Network/profile and finite
work end with the original physical Source's role, profile, leg and deadline,
then reobserves its current authority. Copied bounds cannot extend that Source
or turn a Responder into one. `CheckSourceCaller` additionally requires the
exact original opening context; equal deadlines or cancellation signals do not
let another operation or a descendant attempt acquire that Source.
`ResolveSubmission` resolves only the exact
Introduction Node against the same Source's current authenticated membership,
retained leg and existing identity/key/family exclusions. Resolution
checks the original leg and recipient against one fresh observation before any
I/O; a separate final observation still guards the resolved result. No accepted
observation is retained between operations. Holder submission
and Reader setup consume these checks; neither grants Service authentication
or selects an alternative Node.

One independently leased Introduction History transfers to one receiving
Registry. Its pending positions and durable non-reclaim claims share that
exclusive owner; constructing another Registry over the same live History
refuses before capacity or spend. A retained reopen obtains a new exclusive
History after the original owner has joined and released it, preserving floors.

Network owns signed State/profile acceptance, conflict/time history and current
membership. Admission Stock durably marks presentation before returning token
bytes. Receiving Admission owns verification, capacity-before-spend ordering,
irreversible debit and finite Grant transfer. Hosting owns the independent
provider budget and work/termination reservations when a local quota is configured. An ordinary installed Endpoint and an unmetered Forwarding or JOIN relay perform no provider accounting. Route receives these narrow
operations from command composition and never implements their decisions.

Composition wraps the Hosting return in `Channel.HoldReservation`. An Admission
rollback after capacity or spend requests release; the channel retains it until
physical retirement joins. Failed setup therefore follows the same lifetime
rule as a successful Grant, without changing Admission's irreversible debit.

An outer Node-authenticated Carrier grants no Endpoint admission. Every forwarding child
opens fresh exact-recipient role TLS and validates its HELLO, Purpose and local
TLS exporter before genuine class-2 receiving admission. Inner HELLO must match
the exact OPEN before spending. Reobservation follows durable presentation and
receiving I/O and precedes acceptance, output and publication of the prefix.
The receiving role sets one ten-second admission deadline at entry, shortened
by the original caller, pending outer lane and verified HELLO. Reading HELLO,
exchanging Forwarding credit, waiting for an Issuer slot and receiving Admission
share this interval. The original HELLO and exporter bind the Grant to its role
lease. After admission, ACCEPT and the role exchange use that lease under the
original caller. Restricted bootstrap continues under its original claim.
Neither a supplied profile nor a diagnostic snapshot authorizes this operation.

## Physical ownership

Each original Prefix generation retains setup claims and published physical
borrows. A setup claim keeps cancellation and completion through refusal or
handoff. A published borrow binds interruption, joined result and activity to
that exact generation; no callback is rebound to a replacement. Registration
and JOIN keep their own operation rules, readers/writers and terminal result.
Prefix seals every setup/borrow, joins them without holding its lifetime lock,
and only then retires parent framing and returns generation resources.
After a local seal, the watcher leaves ordered parent retirement to Close:
joining the Interior reader cannot cancel Entry before its clean retirement.
Periodic supervision waits 100 milliseconds after each completed fresh
observation, so an overdue timer cannot immediately queue another full check.
Successful effect and terminal-borrower checks of the same physical leg also
start that supervision interval when the leg remains current at completion.
Introduction, Submission and JOIN recipient checks report that completion only after
their complete leg/recipient and original caller checks have succeeded.
The Introduction check validates the original leg and exact retained recipient
against one fresh coherent Network view, including profile, duty generation,
role, exclusions and bounds. There is no effect between these validations;
later effects and post-I/O boundaries obtain their own fresh observations.
Every effect still invokes the full observer; only the background
poll consults the completion timestamp. No authority value is retained, a
failed check cannot defer supervision, and no operation deadline is extended.
Effect/post-I/O checks and original caller/deadline interruption stay independent.
Unexpected parent failure before a local seal still cancels dependent work;
the joined result retains the original physical failure. Portable pipe tests
force both orders and verify capacity returns only after both readers join.
Terminal setup checks the original Prefix caller before acquiring a claim or
observing Network, independently of the terminal operation's caller. Original
physical observations check that Prefix caller before and after the actual read,
including failed reads, and retain cancellation together with the original read
failure. Registration/JOIN role admission and recipient checks use this same
observation seam. Delayed derived cancellation cannot permit new presentation;
a local seal still permits bounded terminal cleanup under the original physical
caller and deadline. Portable real-pipe refusal controls isolate delayed callback
propagation without supplying successful Network, Stock or ACK.
Original-generation checks and Source/Responder pair commit sit alongside
their borrowers in `prefix/borrowing.go`; setup deadline bounds sit with setup
claims in `prefix/opening.go`. These small methods have no separate file owner.
Prefix also owns atomic Source/Responder borrow admission and the role locks
at JOIN publication. The stream owner locks its own state inside that commit;
fresh observations and physical I/O run outside all generation locks. A foreign
Source cannot borrow a Responder bound to another original generation.
Pending terminal setup belongs to the same Prefix generation. Its publication
checks synchronous seal, original caller/child and the still-held claim under
the owner lock, then transfers to one exact borrow. Repeated setup completion
does not decrement another claim or return a published physical borrower.
Prefix's runtime, setup, borrows, readiness and refill are portable; native
selection and Admission roots remain with those owners. Identical mechanical
tests execute on Windows and Linux without qualifying Windows durable owners
or an installed journey.

Activity and physical retention differ. A stopped Registration may cease to
keep a Prefix active for idle policy while its original physical work is still
retained for join. Its late failure remains part of Prefix retirement. Source
and Responder acquisition/handoff retain their original lock order and observe
the real caller after waiting for those locks; changing the retained record
does not permit a sealed generation or a delayed caller to publish new work.

`BorrowLifetime` retains an already opened physical generation during bounded
quiet ownership. It requires the original finite deadline and grants no token,
recipient selection or JOIN authority. Publication uses this borrow for its
actual Source and opened Responder. The interruption callback seals Publication;
the join callback waits for its original users before Prefix Close retires the
physical parents. The callback cannot recursively close that Prefix. A portable
idle-event test checks retention and original user join; it does not qualify
elapsed publication refresh or overlap timing.

`ResponderScope` retains one original Source, selected role-3 leg, observer,
Stock presenter, caller and absolute bound separately from its physical
generations. Logical scope checks reobserve genuine Network and original
Source authority; ended physical readiness alone is not lost authority.
`Acquire` retires and joins the old generation before preparing a fresh genuine
reservation for the same leg. The preparer cannot change the observer,
presenter, profile, selected members, exclusions or deadline. Actual physical
cleanup failure seals the scope; complete failed-attempt work remains retained
separately. No generation resets a token spend or supplies Service authority.
`ResponderHandle` names one exact generation and transfers a one-use JOIN
borrow. Setup-handle closure cannot close that transferred borrow. Scoped JOIN
checks and final handoffs compare that same generation under Source-before-
Responder-before-scope barriers; an old handle never resolves a newer prefix.
Scope retirement denies new work before interrupting pending opening and joining
all original generations. Its quiet Prefix claim owns no terminal actor:
each real JOIN has its own Prefix claim and original physical cleanup callback.
Physical I/O and joins run outside scope state. `responder_join.go` keeps the
exact JOIN claim separate from preparation/retirement in `responder_scope.go`;
both belong to the existing Prefix generation owner.

Each channel reserves separate 16 KiB control capacity within its principal's
aggregate ceiling. Data queues fit 4 MiB per prefix/session and 64 MiB per
receiving Node, with 64 KiB lane receive windows and at most 16 KiB frames.
One frame per ready lane is selected round-robin; control receives first
service and then alternates with queued data. Waiting for credit and observing
authority to prepare a frame hold no physical writer at that framing level.
A ready sibling can take the turn. A whole selected TLS write still owns its
stream through the lower Lane's admission and physical output. Queue
cancellation consumes no emitted bytes or credit and cannot alter a sibling's
active deadline. A failed started physical frame
poisons its shared framing boundary and retains its failure.

The TCP Node adapter guards writes to its original socket beneath TLS record
serialization. Closing that socket seals new record admission before interrupting
started I/O. A terminal read on the same Node Carrier also seals socket write
admission before it returns to the framing reader. Read timeouts leave that
admission intact. This keeps another lane from starting a new native record
between peer loss and Session retirement, even if the framing reader is delayed.
If a TLS write was already selected, the socket guard can identify an unstarted
refusal only when its native attempt count did not change, no native writer
remains active and no earlier native failure exists.
Partial output and any started native failure retain their physical witnesses.
This refusal remains a failed TLS operation; it is neither peer authentication
nor clean completion. The framing writer remains selected until its output
count and retained failure are published together under the session lock.
Nested sessions use actual lower payload progress, so an unstarted lower refusal
cannot manufacture an upper physical attempt or erase earlier emitted bytes.

The QUIC Node adapter checks its original send stream and peer terminal before
admitting a new output call. QUIC can already have closed the stream while
the Route reader is still processing the close. A refused call can attest
unstarted output only when no native writer is active and none has failed.
Work admitted earlier returns its actual outcome, including a zero-byte
failure. The original native close cause remains available in both paths.

The portable `receiver/carrier_pool.go` and its physical retirement tests execute
on Windows and Linux; listener and receiving Grant composition retain their
native root dependencies separately. The local directed-pair pool contains at
most 32 ready/opening/retiring entries,
with at most one Carrier per peer. It validates exact profile, retained duties
and selected Carrier outside the pool lock. Same-pair waiters use their own
cancellation; dial and retirement remain counted operations. This operation
retires the Carrier after its last joined borrower, without idle retention or
speculative dialing. Every child retains its own original bounds and admission.
The removed QUIC adapter's deadline, partial-I/O and native retirement mechanics
remain [historical source evidence](https://github.com/dianabuilds/ardents-network/tree/057a95e8dd7eb1ea66c65e1df520277ccf177eb2/internal/successor/route/transport/quic).
They supply no current adapter or release qualification. TCP physical output,
original failure retention and joined cleanup remain current obligations.
OPEN allocation and complete emission are serialized together, with one
immutable setup deadline no later than ten seconds or the original child/parent
bound. Waiting for that operation is cancellable and grants no child authority.

A forwarding relay joins both copies before selecting the outgoing CLOSE status.
Each copy finishes its destination direction through the lane. Only a clean
peer CLOSE on that same lane can supersede its specific EOF refused before
physical output. The lane joins selected output and retains physical failures.
An ordinary admitted Issuer additionally waits for downstream peer retirement
before forwarding reverse EOF.

EOF preserves the reverse direction. CLOSE retires queued work and interrupts
the child's physical writer; retained input leaves its queue through actual
consumption or joined owner cleanup. Withdrawal interrupts listeners, pending
setup, readers, writers and children; owners join them before returning
reservations or closing roots. Repeated Close returns one retained result,
including late physical and release failures.
Receiver cancellation first denies new accepting work, stops its outgoing
Carrier pool's sessions and waits until each original outgoing Carrier has
closed its local I/O admission and entered Close, then interrupts accepted
connections; the listener closes after those connections. This orders the
Receiver-managed fan-out, not independent context cancellation or peer notice. A slow outgoing physical Close delays neither an accepted
connection's interruption nor the listener close: only the join of that Close
runs alongside. The joined result still waits for it, and the pool returns its
control reservation only after it. Physical workers join before reservations
and roots return. Deferred QUIC refuses before any listener is acquired.
An already expired child starts no new terminal frame. Its original operation
remains refused, while a completed local child join alone does not retire its
still-live framing parent or siblings. Output already in progress still joins
and retains every physical failure; expiry grants no additional write time.
An already selected CREDIT keeps that same bounded completion through nested
TLS framing. The physical owner carries a private, whole-write control borrow
to its lower lane, whose encrypted BYTES otherwise hide the control's purpose.
The borrow grants no new frame, credit or authority and ends with that selected
output. Its earlier original deadline and existing one-second retirement bound
remain unchanged; payload interruption and every actual failed write remain
terminal physical failures. The owner never inspects ciphertext for this rule.
After that join, CLOSE rechecks peer and parent retirement under the session
lock. An earlier live snapshot cannot authorize another frame on a parent that
retired while its writer was completing; that parent's retained failure remains
its own joined result.
After writers join, this check includes the original opening caller's elapsed
deadline and the parent session's elapsed deadline. A later wall reading cannot
restore output authority after either original timer has fired.
If the original child bound expires while CLOSE waits for its writer turn,
the explicit pre-output deadline refusal completes without a new frame and
does not retire a healthy sibling. A shorter cleanup deadline still fails.
An error after entering TLS.Write remains that TLS generation's failure even
when the lower lane emitted no payload; zero lower progress cannot establish
that the TLS writer is reusable.
After the original physical deadline effect returns, the selected writer
rechecks its exact lane, parent seal and winning bound before entering Write.
A payload sealed during that effect is refused without starting TLS output or
retiring a healthy parent; its existing allowance debit remains retained.
Already selected control retains its original bounded completion. A deadline
effect failure or an error after Write starts still retains its original failure.
An OPEN refused at this boundary retains its allocated local identifier but
does not acquire the emitted-OPEN fact. Its joined cleanup emits neither OPEN
nor CLOSE; a later child cannot reuse the retained identifier.
Physical session write/close failures survive Receiver and outgoing pool
retirement; ordinary peer refusal and EOF remain local session outcomes.
Physical write and close errors identify their original Session by weak
pointer equality, which survives collection and address reuse. Receiver
checks the exact tracked Session or accepted connection before recording
peer retirement. Its witness keeps the verified cause without holding the
physical owner alive. The retained error trees still grow with failures.
Repeated Close returns the same result after those owners are collected.
Command reporting identifies peer retirement only from the complete retained
error tree. An owned physical Close error may accompany a started write failure
only when both belong to the same session and every cause is a recognized peer
retirement. Close alone, another session's write, a deadline error or an unknown
cleanup cause remains a terminal failure. Classification retains the error and
the command's unsuccessful outcome; it does not establish clean termination.
A nested channel's Close can emit its parent lane's terminal frame. If that
physical write fails, the nested result retains the parent's same write witness
and cause; closing a borrowed lane does not mint a socket-close witness for the
nested session. An unrelated physical close or release failure still prevents
peer-retirement classification.
Healthy explicit or idle retirement joins terminal borrowers, completes the
original Interior TLS direction and sends lower EOF after its last bytes. The
lower framing reader stays alive until the exact peer CLOSE(0), including join
of any started CREDIT, before the Entry Carrier is interrupted. Reverse EOF
alone, refusal or a late physical failure cannot discharge that retirement.
This uses the earlier of the original bound and the existing one-second cleanup
horizon. Original cancellation, authority loss or expiry keeps immediate
physical interruption; no terminal write creates a renewed payload allowance.

`Prefix.Done` signals retired readiness; its caller must still Close to join
and release. After that original join, `Prefix.CleanupResult` separately retains
actual owned write/close, borrower and resource-return failures. It cannot
publish completion from Done alone or from a copied Prefix. Full Close still
retains the original authority/work outcome, including cancellation. JOIN's
retained Prefix callback returns its exact joined physical result, while JOIN
callers retain the complete original exchange result. Unknown borrower failures
remain conservatively retained, never classified as clean from their text.
An original Introduction terminal exposes the same separate physical receipt
only after its lower lane has joined and its parent/control hold has returned.
Registration returns that receipt through its Prefix borrower callback while
keeping full cancellation, withdrawal and delivery results with its caller.
Neither a returned control hold nor a copied terminal supplies joined cleanup.
`Receiver.Done`
signals joined listener retirement, and Close retrieves its terminal result.
A prefix without active terminal work expires after 120 seconds of idle
readiness or its earlier immutable deadline. Introduction registration work
remains bounded by its own original lifetime; its retirement resets idle
readiness without renewing any admission or parent deadline.
Autonomous idle expiration uses the same joined retirement path before its
notification. Close still retrieves its retained terminal result. A Source
joins original bound Responder openings and prefixes before retiring its own
framing parents, keeping bounded terminal authority alive during that join.

## Real command composition

### Requested forwarding-parent replenishment

`Prefix.Replenish` carries a fresh class-2 presentation on lane zero of the
eligible retained Entry and Interior forwarding parents. A request after
partial success skips a parent still carrying more than one denomination.
If both exceed that limit, refuse before presentation. Pending output holds
cannot authorize an early purchase. The exchange keeps the original HELLO,
exporter, peer, purpose, child credit and absolute deadline. Dedicated JOIN uses its own side-local exchange.
Other terminal channels refuse replenishment. There is one active parent control
exchange and one reader; child control continues during durable reservation.
No timer, automatic replay, new channel or selection accompanies this request.

The complete ADMIT costs 371 old bytes and must leave positive old remaining
capacity of at most 32 MiB. Following verification, full capacity reservation
and durable spend, add 32 MiB at the witnessed position. The matching ACCEPT
costs another 21 bytes. All intervening child debits stay charged. A refused,
invalid or missing acknowledgement cannot authorize an increment or token replay.
The sole reader observes current authority before committing and debiting ACCEPT.
The caller makes one fresh observation before returning the result. Authority
loss at that handoff retires the parent and preserves the already charged bytes.

For live JOIN writes, the 16 MiB threshold requests refill ahead of depletion.
The selected JOIN frame may continue against the still available paid Entry
and Interior accounts. The original framing writer holds its exact nested wire
charges and preserves paid room for control and termination. When an account
cannot pay the next frame, the writer relinquishes its turn before waiting.
An ACCEPT wakes that account's waiters independently of the remaining work
in the same original funding attempt.

Command composition reserves the positive additional shared ingress/egress
envelope through the same Hosting owner and exact original reservation before
spend. The holder reserves one full 32 MiB increment before emission outside
the writer. Concurrent traffic cannot change the required amount. Original operation cancellation is checked again after currentness
observation, before reservation/debit/output, even if derived cancellation is
delayed. Started physical failures keep their existing framing provenance.
The refill request's original caller is distinct from the caller that created
the prefix. Both lifetimes remain checked: request cancellation is observed
synchronously after currentness and at presentation, capacity, selected output,
ACK and final handoff, while prefix lifetime and Network checks remain in force.
The derived request context supplies seal interruption without concealing the
original request's already terminal state from durable owner callbacks.

Keep the latest Grant for the next admission. Retain the original Grant and
the one cumulative provider return until the parent and physical children
join. Later rights have no separate release. Return additions before the original
reservation, preserving its termination dependency. Lost acknowledgement after
emission retires uncertainty without refund. These operator envelopes do not
certify Carrier overhead or installed billing.

Once the parent retires its physical connection, child close joins the original
writer without changing the closed socket's deadline. The joined result still
retains the original authority cause and any actual late write/close failure.
If the lower framing owner has already stopped with a failure before nested
role retirement can shorten its horizon, that refusal carries the original
lower failure. An expired or extended horizon and an independently closed
lane remain refusals; no additional terminal output is admitted.
Original parent context cancellation also denies new child deadline effects
synchronously, before its reader's retirement callback marks the framing owner
stopped. Callback scheduling cannot reopen that effect window.
When explicit Close joins the canceled Prefix lifetime ahead of its framing
observers, Close retains an already canceled original caller as the work result
if physical retirement supplies no earlier failure. The physical cleanup receipt
still reports the joined framing and resource returns.
Retained Rendezvous checks use the original Prefix leg, observer and immutable
deadline through Prefix-owned operations. JOIN Context retains the selected
choices and exclusions and commits its result against the same original pair;
it does not read Prefix configuration or generation locks. Network observation
still runs outside those locks and an exact incoming recipient is never replaced.
Prefix also owns the original terminal JOIN channel's control reservation,
OPEN, exact role TLS and holder presentation. JOIN owns its operation and RESULT;
only after verifying RESULT does it request framing preparation under the same
parent budget and original lifetime. Failed setup returns its partial physical
owner for joined retirement, whose result is retained before the acquisition
opening completes. No spent right is refunded and no replacement parent is used.
The [classified child transfer](successor-route-join.md#transfer-from-a-reservation-to-its-first-open)
lets the isolated Channel consume the original local side reservation
before the first child credit. Prefix retains the duty observation, TLS and
presentation. Its isolated build still returns the edition refusal before OPEN.
Stopping and joining its setup interruption is one retained transition. A false
second AfterFunc stop result cannot be interpreted as a running callback after
the first stop already prevented it; a genuinely running callback still joins
before physical cleanup or return of control capacity.
Physical Prefix opening, terminal Registration and terminal JOIN use this same
Prefix-owned stop/join mechanism; their requests, acknowledgements and published
operation lifetimes remain with their respective owners.

An unemitted upper frame's lower deadline refusal remains a failed operation;
it cannot mint an upper physical failure. Actual lower deadline I/O failures
are retained by the lower framing owner until joined return.

`ardents-next admission holder --config PATH` accepts optional `route` with
`entry_root`, `interior_root`, `hosting_root`, `domain`, whole-second absolute
`deadline`, `work`, `termination` and optional `exclusions`. With genuine
`network` configured, console operations `prefix-open`, `prefix-replenish` and
`prefix-close` open, replenish and join the retained protected prefix. Holder,
selection, Hosting and Network roots must be distinct and unnested. Local
Hosting capacity transfers exactly once, including failed setup; uncertain
release is retained rather than automatically retried.

On the isolated Linux pair the operator appends `--line-stop` to the
receive command and passes the [supervisor's read pipe](successor-hosting-budget.md#managed-linux-line-custody).
An absent, already closed or nonempty pipe refuses startup. Subsequent
loss cancels the receiver through its existing stop and join path. This
local lifetime input changes neither the configuration nor the wire.
It cannot select a managed budget, activate a generation or attest a join.

`ardents-next route receive --config PATH` takes `network`, `node_id`,
`spend_root`, `hosting_root`, `certificate`, `private_key`, `work` and
`termination`. It opens genuine new owners and the exact signed forwarding
duty, reserves physical capacity before receiving spend, and listens on the
State-selected Carrier/address. Configuration is bounded by the existing
strict command decoder. Private key input is bounded and owner-private.
For paid admission, Hosting requires Work to cover the complete actual
admission class under its provider-direction accounting, excluding Termination,
before Receiving spends the token. Bootstrap retains its separate reservation.
Cancellation or authority withdrawal joins Route before Admission, Hosting and
Network roots close. Output exposes fixed operation/phase/outcome only.

An exact Domain-2 issuance duty additionally requires the `issuer` plan, bound
to that same Node and independent quota, key and result roots. Its purpose-1
terminal carries one fixed 16,384-byte OPERATION and matching RESULT, using
Admission's canonical enclosed batch and padded result. Restricted children
derive the bootstrap quota kind from their original incoming claim; ordinary
children require genuine class-1 receiving Admission. The command composition
calls the existing `issuer.IssueCurrent`, without implementing quota or signing
inside Route. Issuer transport retains one operation slot and finite buffers
until joined retirement.
Portable `route/issuer` owns the single OPERATION/RESULT exchange, canonical
nonce/outcome agreement and termination of both role TLS directions. Prefix
calls its holder exchange and joins the lower channel before Stock completion;
Receiver dispatches its receiving exchange only after exact role authentication
and genuine ordinary admission or an immutable bootstrap claim. Receiver derives
the issuance kind and retains exclusive work, queues and Hosting until join.
The exchange opens no roots, signs nothing and releases no physical capacity.

Before preparing an outgoing Issuer batch, Prefix holds 24,592 bytes for
one 16,400-byte frame and up to 32 decoded signatures of 256 bytes each.
Stock copies its retained request directly into the frame. Only after the
complete write returns can RESULT reuse that storage. Outcome checking and
Stock verification decode signatures in sequence. The payload borrows the
frame through lower termination and Stock completion. Prefix clears the
frame before returning the copy reservation, including on refusal or
cancellation. Control and queued frames remain separately charged.
Authorization and receiving Issuer keep their own copy reservations.

The holder uses a separate typed `BootstrapPrefix`, exposing only issuance and
joined retirement. It retains the original Domain-1 selection, ten-second bound,
128 KiB lane allowance and shared 256 KiB queue. It shares actual channel and
Carrier mechanisms with admitted Prefix, without a successful presentation
substitute or an upgrade to ordinary work. Selection chooses only the exact
current profile issuer and rejects every known Node/key/family conflict.

Bootstrap submits its already encoded canonical HELLO and BOOTSTRAP records
in one physical write, with both fresh authority checks before output and the
original check after ACCEPT. The records retain their separate wire grammar
and order; there is no coalescing wait. Role TLS and the shared listener disable
adaptive small records so an available write does not create unnecessary nested
lane credit exchanges. Authentication, credit limits and deadlines are unchanged.

Initial Publication prepares its selected Introduction's missing Entry and
Interior Forward stock through the original Source before opening the role
channels, so issuance does not consume their short admission deadline. A newly
retained prefix's first forwarding presentation retains on-demand preparation
for any remaining deficit in one same-class batch. Preparation checks
the exact retained Interior duty before issuing and preserves recipient order
and multiplicity. This uses the admitted Source and one Stock preparation for
any needed joined Control replacement and Forward exchange. Each recipient still gets
its own durably marked presentation only at its actual HELLO; later refills and
terminal roles use ordinary on-demand stock. Failure refunds neither allocation
nor presentation and does not redraw the retained leg.

The Publisher requests four issuer Control tokens in its existing second
bootstrap batch for initial Introduction Forward, Registration, incoming
Rendezvous Forward and the retained issuing path. The same batch separately
funds the already selected Descriptor Store Control. Reader requests one issuer
Control. This is finite stock charged
to the original allocation, not a new bootstrap exchange or quota; unsuccessful
setup keeps the debit. Registration and Descriptor rights are still obtained
only through their ordinary admitted issuer exchanges.

Later Registration preparation replenishes enough issuer Control stock to
retain two tokens after its ordinary Registration exchange, matching initial
Publication preparation. The next incoming Rendezvous Forward issuance can
consume one while retaining the issuing path. Each missing token is charged
to the same finite permission; insufficient allowance refuses, and neither
bootstrap nor an incoming capsule deadline is renewed.

`bootstrap-open`, `issuer-issue` and `bootstrap-close` drive genuine Stock and
issuer owners through the maintained holder console. The holder joins bootstrap
before `prefix-open` creates fresh admitted channels; ordinary `issuer-issue`
uses a fresh Control token. Request preparation, exchange, physical join and
`Stock.Attempt.CompleteBound` retain one original opening. Canonical result
padding, matching nonce and agreement between envelope and Admission outcome
precede cryptographic finalization. Stock reobserves its authority after signature
verification and applies the original local lifetime guard before token deposit.
Failure cannot refund the allocation or transfer a response to a replacement.
Failed issuer I/O also retains the original caller/generation cause before
Stock completion. A cancellation that interrupts reading as EOF remains
`context.Canceled`; it cannot deposit a delayed valid result.
Receiving issuer retirement likewise retains the original interruption cause
alongside a failed physical read/write. A real blocked-pipe refusal control
checks that cancellation remains observable and exclusive work stays held until
the writer joins. This mechanical control issues only Unavailable; it does not
establish successful blocked RESULT output through a complete admitted Carrier.

Receiving issuer work is exclusive before private Admission and is retained
through joined payload retirement and work reservation return. One ordinary
channel may wait for that slot before receiving Admission, under its original
receiving admission deadline. It reobserves current authority before Admission.
A full waiting position and busy restricted bootstrap refuse immediately.
For ordinary
admitted issuance, Route joins the original TLS exchange and all selected
lower writes, then returns the Hosting work share and releases the exclusive
slot before sending the existing clean lower CLOSE. After successful work
return, CLOSE has at most one second to finish within the original lane and
parent deadlines. The original Hosting termination share stays reserved until
that write joins. The relay must see the exact downstream clean CLOSE
before ending its reverse direction. If this clean CLOSE overtakes the
relay's downstream EOF before physical output, the relay joins the original
lane's retirement. A refused CLOSE or failed write still fails the exchange.
The holder ends its lower sending
direction and waits for the relay's clean CLOSE under its original deadline.
Directional EOF alone is insufficient. Restricted bootstrap keeps its separate
existing claim and retirement contract. Waiting grants no receiving spend
or signing operation.
Its holder presentation and pending allocation are nevertheless irreversible;
an explicit same-prefix retry retains the original batch and delivery binding.
If the work share cannot be returned, the receiving owner retains that failure
and must not send a clean completion. The later Hosting termination return
failure remains with the receiving owner; it cannot be sent through the closed
peer channel or revoke an earlier verified token signature.

The actual holder and compiled-process scenarios exercise both bootstrap batches,
refusal of a third, fresh admitted channels, ordinary issuance and joined Hosting
return on both Carriers. Two independent genuine holders also exercise busy
refusal before receiving spend, sibling progress after joining, cancellation
after actual issuer signing with Hosting still held, and retained late return
failure. A lost signed result is explicitly retried on the same original Prefix:
actual `IssueCurrent` reopens its durable owners and returns identical committed
bytes, while Stock retains its pending request and reserves allocation only once.
That lost-result oracle retains the genuinely signed result until the original
receiving operation observes cancellation. Local holder completion alone cannot
prove remote cancellation: releasing the result earlier can race real response
output with CLOSE and retire the TLS generation. Such a retired Prefix grants
no same-prefix retry; its actual output failure remains retained.
Signed successor State intake and cancellation of the actual receiving listener
are separately exercised before receiving Admission, after reservation but
before spend, after actual spend, before and after durable issuer debit, and
after a genuinely signed committed result. The holder caller remains live in
these cases; receiving cancellation is not replaced by caller cancellation.
The real quota and result journals
independently distinguish the debit and signing effects; obsolete completion
cannot append another result or erase an existing debit.
Each case refuses obsolete completion, retains the original allocation,
preserves repeated terminal Close results, and joins actual Hosting borrowers.
While the gated physical borrower has not joined, the fixture checks the exact
sum of its configured Hosting work and termination reservations in both
directions. After joined retirement, each actual return occurs once and the
reserved total is zero. This checks reservation ownership, not physical Carrier
overhead or provider billing.
Public Prefix/Stock composition also cancels the original issuer caller after
actual signature verification and before deposit on both Carriers. Finalization
has already erased blinding state; this refusal preserves spent allocation,
leaves no pending batch to reconstruct, and makes the verified tokens unavailable
to a fresh Stock presentation. Ignoring that guard's refusal causes the genuine
Stock probe to detect available tokens on both Carriers.
The lost-result scenario also joins the original Prefix and reopens the same
holder presentation root. The issuer retains identical signed bytes and refuses
a changed kind; the reopened holder has neither accepted permission nor pending
blinders. A fresh public permission request uses a new holder key and cannot
adopt the old permission or issuer response. Public bytes do not reconstruct
the lost volatile state.
Separate genuine Network/allocation/issuer composition verifies two valid
holder-signed requests with one Request ID and different blinded payloads.
The changed digest refuses at quota/debit, before signing, and leaves both
journals and the original retry result unchanged. This owner-bound conflict
control does not claim another full Carrier or holder-Stock exchange.
These controls do not establish the complete State-loss/cancellation matrix,
blocked physical output, every retry/refusal obligation or complete Route acceptance.

Physical envelopes are explicit bounded operator inputs; Hosting measures whole
named interfaces. These component operations do not qualify carrier overhead,
provider invoice attribution, anonymity or installed host protection.
Unsupported platforms refuse without opening Route roots.

The separately owned [Introduction registration](successor-route-introduction.md)
uses purpose 4/class 3 through a retained Domain 4 prefix, independent durable
slot history and actual holder registration-open/withdraw/close commands.
The separately owned [Rendezvous JOIN transport](successor-route-join.md)
composes one installation with original Source/Responder openings, retained
context selection, genuine paired admission and protected framed streams.

## Evidence boundary

`make route-check` is Linux new-domain regression and race execution over
Network, Admission, Hosting, Route and `ardents-next`, with structural isolation
and profile checks. The [test registry](../../tests/profiles/profiles.json) names
its prerequisites. Required repository quick/full gates remain separate.

Command tests exercise signed State, real allocation/blind issuance, durable
Stock and receiving spend, actual Hosting and both Carriers. Retained selection
reopen, pre-admission clock loss, post-admission cancellation/clock loss/
successor/expiry, live-receiver burnt-stock refusal and compiled processes are
distinct scenarios. Transport-local tests isolate bounded scheduling, partial
physical failure, independent pool waiter cancellation, late dial/write results
and release-after-join; they supply no successful neighboring authority.
Exact candidate receipts and failures belong to the selected execution issue.

`TestRouteReceivingRefillFailureAndReopenBothCarriers` exercises a genuine
receiving forwarding parent with signed Network, durably presented Stock and
independent spend/Hosting roots. Actual competing capacity and authority loss
after reservation refuse before spend; loss of acknowledgement or authority
after spend cannot refund the token. The blocked post-spend worker keeps both
reservations until joined retirement. Reopening the same receiving and Hosting
roots distinguishes unspent refusal from burned rights and checks complete
return without lowering measured-use floors. This receiving fault harness is
separate from the compiled prefix/refill/subsequent-child consumer scenario;
its injected ACK loss supplies no successful neighboring authority.

`TestRouteRefillPublicOriginalCallerBothCarriers` calls actual public
`Prefix.Replenish` with independent prefix and request callers and delayed
cancellation propagation. Genuine signed Network, Stock and physical admission
exercise observation, presentation, additional capacity and receiving spend
boundaries. Before emission, cancellation starts no receiving refill; after
durable presentation or spend, rights remain consumed. After the writer and
cancellation path join and the exchange detaches, only an uncharged ADMIT
returns its unused increment. A selected ADMIT keeps that coverage until
physical retirement, including when its reply is lost. These controls supplement the successful compiled
consumer and the transport-local scheduling/failure controls.

The prefix boundary itself establishes no Service publication, Descriptor ACK,
Introduction delivery, Instance authentication, Local Grant or Connection recovery.
Those responsibilities stay with their named owners in the
[domain map](../development/domain-map.md); no old runtime consumer, callback,
process bridge, shared live root or migration of persisted authority is used.
