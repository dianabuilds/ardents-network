# Network domain

[ADR-0136](../adr/0136-return-quic-from-patched-official-source.md) returned QUIC
to the Carrier set of the nearest closed release on 2026-11-28, superseding
[ADR-0122](../adr/0122-select-tcp-only-closed-release.md) for the Carrier set.
The return is delivered in stages. The Carrier selection admits QUIC again
(#1081); until the both-Carrier qualification is accepted (#1082), no installed
role is qualified on QUIC. Historical authenticated QUIC identifiers must not be
changed or treated as TCP: byte/state verification grants exactly the
participation, selection and local duty the signed Carrier declares. Existing
State, history, conflicts and durable floors remain intact; no automatic
migration is authorized. Earlier dual-Carrier evidence below retains its
original scope.

Network owns which authenticated network generations, profiles and assignments
may be treated as current. Its model lives at `internal/domain/network`.
The `internal/domain/network/state` application selects, commits and observes
accepted state through its authentication, Source and journal adapters.
The retained byte mechanisms preserve wire and recovery obligations.
Original transition receipts are recorded in issue #493.

Offline Epoch and profile intake and retained inspection use
`internal/domain/network/state/command`. It admits the bounded declaration,
selects the original State opening and joins it before publishing a detached
receipt. A pre-canceled caller cannot open the root. Signed acceptance,
retained floors and observations stay with State. Cancellation and uncertain
closure suppress a successful receipt.

Initial State/Node key preparation belongs to offline command composition,
not Network. `ardents-next network prepare-initial-keys` admits one closed public
declaration and creates one fresh State Ed25519 key plus 1..64 distinct Node
Ed25519 keys. It creates no NetworkID, NodeID, assignment, State root or floor.
Only public key facts cross into public preparation; the independent Record,
Epoch and profile signers still admit their own exact preparation, pin, purpose,
matching private file and time. A key receipt supplies none of that authority.
Secret generation, canonical PKCS8 encoding, original native output custody and
joined erasure remain unexported command responsibilities. Custody, Admission,
Source and Release acquire no new rights. The precise protected-file and retained
failure rules belong to the [operation](../operations/qualification-release.md#initial-state-and-node-keys).

## Recovering missed Epochs after idle time

An Endpoint with an expired, retained closed Epoch can use its existing
digest-attempt budget to fetch the advertised predecessor history. Sources
serve signed ancestry of their current tip within the original materialization,
identity/family guard, chain-length and 1 MiB response bounds. The request
names the predecessor of the advertised tip. Each historical Epoch verifies at
its signed opening and links by number and digest to the retained current.
Only a current verified tip can advance the active floor. A missing link
leaves the previous floor in place. Application work also needs the tip's
current authenticated closed profile. After an expired closed Epoch, the
ordinary latest request can ask for the Source's current signed profile in
the same response. A provisioned holder checks it against the State signer,
Issuer, retained membership keys, roles, family, Carrier and duty generations.
Missing evidence leaves the retained floor in place. Concurrent valid profiles
for the same new Epoch must agree before the new profile becomes usable.

For a retained Epoch B and a current tip T, recovery needs every intermediate
bundle from T−1 through B+1 in one response from at least one Source. The
encoded cost is 8 bytes plus 4 bytes and the exact encoded bundle length per
link, including rejected inputs and the requested materialization. Check that
sum against 1,048,576 bytes for the actual signed chain before claiming a
recovery window. With 32 KiB bundles only 31 links fit. A holder at E1 can
reach E33 but cannot reach E34 from two identical truncated prefixes.
Repeating an unchanged prefix cannot fill the gap. The separate absolute
Epoch ceiling is 64 even for a holder one step behind. Elapsed hours alone
do not bound either quantity.

Both contacts use the mode selected at the confirmed start of the wave.
If the retained Epoch expires during an ordinary request, missing ancestry
or a required profile leaves the floor unchanged until the ordinary durable
retry. A conflicting signed observation still takes precedence. During
publication the Refresh owner keeps the wave and root through each external
work decision. Each step checks the original decisions and journal revision
under the State lock. A staged profile also requires the unchanged,
unconflicted predecessor profile and fresh validity before activation.

## Model and invariants

The `infrastructure provision forwarding prepare-profile` and `sign-profile`
commands prepare and sign the hourly ARDCPR03 profile. Preparation verifies the actual signed Epoch
bundle under independent Network/State public pins and retains its original
materialization index. Explicit Node duty declarations are joined to exact signed
Record digests/generations; Network's `BindMembership` and `BindAcceptedState`
decide assignment/issuer/interval consistency. The actual public Admission
inventory must have complete canonical class/hour cohorts and an issuer Node
signer matching the verified Record. Its local digest grants no authority.
The `closedprofile` package owns the grammar and signing transcript. The
separately supplied permission authority differs from State and Node keys.
The signer rebuilds the frozen public plan and compares exact reviewed bytes
and SHA-256 before opening the original root-protected matching State key.
Post-signature verification repeats the actual Network join with the signed
digest. Original native inputs/output, finite time and secret erasure remain
composition responsibilities. No State/participation root, runtime right,
Permission, installed Issuer or bootstrap acceptance is created.

Canonical Control's bounded Forwarding preparation has a separate fixed
`prepare-state-key` and `prepare-epoch`/`sign-epoch` path. It supplies original
protected State-key custody and public flag adaptation, never a Source backend
or generic signer. New Epoch alone verifies canonical signed Records, collision
and authority-key exclusions, commitments, assignments, exact genesis bytes and
materialization. The command preserves the supplied seed/input order and emits
one proof for the explicitly named Node with all signed inputs in the existing
bundle grammar. The public declaration/reference is not current State authority;
State still owns independent trust, currentness, profile intake and floors.
The single-authority initial producer selects no weaker accepting runtime mode
and cannot override another configured threshold or create a successor.

Offline local Node certificate composition consumes the Linux
`epoch.VerifyInitialClosedRecord` mechanism. It compares the complete signed
generation-one ARNR-v2 Record with the canonical public preparation and verifies
its ordinary Node signature before returning detached public facts. This is
self-asserted integrity, not accepted membership, trusted time or a duty.
Private Node material stays in composition; State still independently joins
signed Epoch/profile/Records and owns all runtime currentness and floors.

- `EpochHistory` represents the retained current/pending relation and conflict.
  Reconciliation examines every authenticated observation before selecting a
  successor. A higher numbered candidate cannot hide an earlier conflict.
  Pending activation is bounded by completion time; a future genesis cannot
  become a recoverable pending state without an active predecessor.
- `ProfileHistory` represents the sole accepted role-profile digest and its
  conflict for one generation/Epoch. An exact repeat is unchanged; a second
  digest preserves both identities and refuses work. Neither reopening nor
  repeating either digest resolves a conflict.
- `Membership` binds each signed assignment to one exact authenticated Node
  Record and the Epoch-assigned role. It belongs to a specific profile binding.
  Missing, duplicate or mismatched evidence is refused. Expiry of one member
  does not erase evidence or retire unrelated members. Lookup by transport key
  refuses ambiguity even if one matching assignment is expired or has a role
  unsuitable for the consumer.
- `TrustedTime` represents one confirmed observation from wall time, monotonic
  continuity and independent clock evidence. Network owns the two-second
  confidence bound and persisted whole-second floor. It never lowers that
  floor to accommodate a clock correction. The application owns sampling.
  A missing verification instant refuses opening or observation. Applying
  the floor must still leave the result within two seconds of the independent
  sample. A correction cannot consume that tolerance twice.
  Diagnostic `Current` retains the accepted digest and reports
  `clock-uncertain` when corroboration fails, including offline. A retained
  conflict takes precedence. There is no second calendar read to infer
  freshness. A diagnostic snapshot grants no work.
  Honest limitation: the default file-mtime clock observer is stamped by the
  same local kernel realtime clock as the wall sample, so its two-second
  agreement check detects rollback and staleness but is liveness-only against
  a same-machine forward clock corruption; a composition requiring forward
  independence supplies an `ObserveClock` fed from a genuinely external time
  source.
- `AcceptedState` binds the authenticated Epoch, accepted generation, profile
  identity/window, copied public issuer inventory and profile-bound membership.
  Its `ProfileFacts` requires the selected issuer's exact signed Node/duty
  relation; Admission's format owner retains SPKI/cohort validation. The public
  profile retains its signed interval even when a member becomes unavailable.
  It produces a `RuntimeView`
  only with confirmed current time. The view has private construction state,
  invalid zero value, copied public facts and bounded use; it is not a lease.
  `RuntimeView.Profile` and members come from the same accepted value; input
  and returned inventory slices cannot mutate that value. The application
  checks a particular issuer's live duty before issuance; that check is not a
  requirement for unrelated receivers to verify current-profile tokens.
- `RetainedDuty` identifies a Node assignment held by an execution owner.
	`RuntimeView.RetainDuty` constructs it from that same authenticated observation,
	including the exact Epoch interval, without a separate diagnostic read.
  `RuntimeView.MatchDuty` checks that assignment against current Network facts.
  Its Epoch and Record intervals must exactly match authenticated values.
  A live member may have a shorter interval than the signed profile; that
  interval bounds its work without rewriting the profile or token cohorts.
  Purpose, path eligibility and execution lifetime remain with consumers.

These are value objects and immutable aggregate values. Evaluating a proposed
change does not mutate committed authority. The application commits the
resulting decision before publishing new runtime facts; recovery rebuilds the
same domain relation from authenticated persisted evidence.

## Boundaries

The application accepts only the signed Network profile `ardents-route-v3` with an explicitly pinned
profile authority. Empty configuration selects that same profile; earlier
profiles cannot select live execution. Named historical grammar readers remain
for authenticated predecessor/recovery evidence. Retired current or pending
schemas refuse without replacing retained floors. The [Route protocol](protected-route-protocol.md)
owns the separate transport ALPN.

`CurrentRuntime` is the sole member-authority observation. The separate
`Current` Snapshot reports intake and finite-Source diagnostics and the local
Source exclusion identity; it has no member inventory or Node lifecycle view.
`AcceptClosedProfile` returns a `ProfileReceipt` containing committed identity.
Before accepting or acknowledging an exact repeat, State confirms time
against the retained floor after verification and the history read. It
checks the signed profile and Epoch through that sample's elapsed time.
Loss of confirmation refuses the receipt and retires outstanding local
handoffs. This includes an initial clock sample outside the original
admission's signed window even when verification rejects a repeat early.
Malformed input alone cannot retire a current admission.
An already authenticated conflicting digest still reaches durable
history. The receipt alone grants no work.
`RetainedDuty` contains exact identity and intervals;
caller-declared freshness/conflict/presence flags do not grant authority.

State retains one binding of exact signed profile bytes to the original
immutable Epoch decision and pinned authority. Each observation rereads the
durable profile and history, verifies the bytes and current binding, refuses
conflict, and samples trusted time after I/O. Replacing the decision rebuilds
the membership index. A clock sample binds the returned view and each member
lookup; enumerating members returns a private copy.

`OpenRetained` is the separate portable already-initialized opening used by a
subsequent installed Source invocation. Durable storage requires the existing ownership
marker, lease file, generation/control directories and complete retained control
pointer/generation before opening; it never creates missing semantic structure.
Under that same exclusive lease it removes only the staging names its own
interrupted transactions left, exactly as Open does: a live holder excludes it,
so nothing in progress is removed and no generation, pointer or closed profile
is touched. The read-only repair reader and the launch inspection remove
nothing: under the same exclusive lease they admit that staging, never read it
and refuse a staging name of another type. Any writable retained opening, a
role start or `network inspect` included, removes it.
State verifies the same signed/current/pending/conflict/time bytes as ordinary
Open. Source exposure operations use existing participation with `Create: false`,
so an emptied participation root cannot become a fresh journal after last Close.

A first initialization interrupted between creating one of its first files and
finishing it is refused and never completed in place. An ownership marker left
empty or partial refuses `Open`, `OpenRetained` and `OpenFresh`; a first control
generation renamed into place before its pointer was published is read by no
opening and adopted by no later commit, and no pointer is inferred for it.
Nothing removes or completes these entries. A root that already holds accepted
generations keeps them below the refusal, and a root that never did never held
history: its first preparation starts over on a new vacant root.
The first installed Source still uses ordinary Open after independently prepared
signed State and may initialize its originally empty participation root. Neither
opening supplies Installation permission or alters expired-Epoch distribution
or CurrentRuntime authority semantics.

Serving admission uses participation's atomic `Claim` for the State-root-bound
server producer, rather than replacing a retained producer. An original `live`
record, even past its time bound, causes `RecoveryRequiredError` with the
retained-producer cause before a listener is opened. The refusal changes no
producer generation. Only the original runtime's post-join removal permits a
new claim; a lease becoming available is not joined domain completion. Updates
within that original lifetime still use producer-scoped replacement. No stored
identity, wire format or duty schema changes, and no automatic repair/reset is
introduced. This check covers retained serving producers, not every possible
process failure or interrupted platform transition.

When the last accepted serving handler joins, the original State replaces its
own claimed producer with only the current Source duty, releasing predecessor
identity/family guards while preserving the current guard. This is not a new
producer Claim or whole-command completion. The update opens only existing
participation history; lost history retires State without recreating it. A new
serving State still refuses the retained original producer until its owning
completion removes it.

The platform Source command calls `RetainSourceCompletion` once on its original
serving State before supervision. This opaque lifetime does not grant a new
producer or borrow the State lease. State.Close joins its own physical work and
storage, retaining the existing live producer; a free State lease cannot admit
another serving claim or read-only SourceInspection. After supervisor Wait,
physical State join, private-key erasure and final diagnostic output, the
command calls `SourceCompletion.Finish` with the
actual additional terminal result. Only successful original State join and
successful command completion permit producer removal. Early Finish, State or
command failure preserves the producer; copies retain the same one-shot result
and cannot delete a successor's guard. This completion adds no persisted marker,
software identity or accepting receipt and cannot authorize recovery or reset. Other State
consumers retain their existing Close behavior unless they explicitly retain
this completion. Existing absent records from older runtimes are not retroactive
proof of that runtime's command completion.

State borrows `PermitWork` before effects and observation, outside its lock.
The callback may be concurrent and cannot call back into State. Process resource
sampling, protect/drain policy and process monitoring stay with the application
owner. State joins only its own Source and refresh work.
The Source Plan owns its copied client and server Ed25519 key buffers. State
cancels and joins its transport and refresh users before closing the Plan; the
Plan denies new borrowers and clears its buffers after admitted calls join.
Failed construction and validation clear owned copies; offline validation closes
its temporary Plan. Endpoint clears the parsed client input after State or the
offline Plan has copied it. This is an observable clearing of those specific Go
buffers, not proof that TLS internals, compiler copies, snapshots, swap or a
compromised process contain no key material.
Source verifies its plan, certificate, private key and CA at startup and closes
the input descriptors before State opens. State checks invocation cancellation after recovery and exposure
I/O and before opening the listener. State.Close joins transport, handlers
and exposure cleanup before the command clears its loaded key. State continues to read the declared clock file for live time evidence.
Closing an already active automatic Source wave retains the same orderly
retirement classification as refusing a new wave after Close. It still denies
authority and joins original contacts; independent terminal, durable-write and
resource-release failures remain failed Close results.

Unsigned record, Epoch and profile preparation remain explicit contracts for
subsequent provisioning composition, sharing the canonical grammar and
Candidate View rules. They hold no private signing key, cannot change a floor,
and cannot accept a generation. Private profile signing stays outside Network;
`closedprofile.SigningTranscript` validates the exact unsigned body and explicit
public context and constructs its one fixed domain-separated message. Verify
uses that same transcript owner. Neither operation accepts State or receives a key.

`ardents-next network prepare-initial-node-record`, `prepare-initial-epoch` and
`prepare-closed-profile` directly consume those public preparation contracts.
They accept closed, bounded public JSON declarations and emit exact unsigned
bytes for a generation-one ARNR-v2 Record, an AREP-v3 initial Epoch or
an ARDCPR03 or ARDCPR04 profile. Epoch preparation preserves the TCP/TLS or QUIC Carrier declared by
each signed Record. The command
does not decode Records, recompute assignment, redraw the seed or own SPKI rules.
Profile preparation rejects fractional or negative wire times before encoding;
it verifies public grammar, not live membership or State readiness.

The [profile plan](../reference/commands.md) selects the signing domain.
ARDCPR03 uses hourly token keys. ARDCPR04 requires the offline Permission
delegation, distinct Permission and schedule keys, one Issuer (2/6) and
one Authorization duty (2/7). Its three classes cover each consecutive
30-minute cohort from the start of the profile. State joins both duties
to the signed Records and checks their separate keys and families.
The [delegated profile](private-admission.md#delegation-for-short-permissions)
changes neither the Epoch format nor the Route version.

Node provisioning owns a fresh output directory under an explicitly selected
caller-owned 0700 Linux directory. The operator chooses storage for the
reproducible unsigned output.
Provisioning retains original directory
descriptors, refuses symlinks/replacements and exclusively creates one 0600
artifact. Exact write, file sync/close, readback, finite inventory, directory
and parent sync, final readback and original cancellation precede success.
Independent physical errors survive. An interrupted or uncertain directory is
retained incomplete; a later invocation cannot adopt, overwrite or clean it.
Its public receipt grants no signature, State authority or currentness. Private
purpose-specific signing remains a separate provisioning responsibility;
Admission issuer-profile signing is not that right.

The explicit `ardents-next network sign-initial-node-record` and
`sign-initial-epoch` operations consume exact prepared artifacts and separately
reviewed SHA-256 pins. Node provisioning retains original public/private
inputs and root-controlled ancestors, checks the fixed original reference and
live validity before signing and output commit, and signs only the canonical
Record message or initial Epoch digest. Network receives no private key.
Ordinary Epoch verification and all materialization verification precede output.
Finite exclusive durable outputs retain uncertain prefixes without adoption.
These offline operations create no State root, accept no State and start no
runtime. `sign-closed-profile` separately admits the exact public preparation,
reviewed commitment, original reference and independently pinned State authority,
matches its protected private key, signs the public owner's validated transcript
and verifies before durable `profile.bin` output. The Admission permission
authority carried inside the body is a separate right; it supplies no State pin.
The original interval (at most six hours for ARDCPR03 and three hours
for ARDCPR04), inputs and post-I/O custody/time checks remain binding
through acknowledgement. Receipt leaves State acceptance false. Profile
has no Carrier; genuine State membership/currentness and runtime transport
eligibility remain their owners' decisions. Key/trust preparation, operational
ceremony and installed qualification remain separate.

`CandidateView` owns individual eligibility, ordered rejection reasons,
collision exclusion, canonical Node ordering and family totals. The format
adapter supplies decoded public facts and signature examination results;
malformed input is the zero authentication value. Wrong Network precedes bad
signature, individual refusals precede collision counting, and every eligible
participant in a collision is excluded. An invalid-signature record cannot
poison another member. Duplicate Node identity precedes duplicate generation;
the retained generation rejection code remains reserved without a redundant
generation-counting pass. These priorities preserve rejection commitments.

The same View computes verification and unsigned initial preparation summaries.
Network assigns each whole family by the retained assignment transcript;
encoding, signature verification, accepted/rejected Merkle commitments and
materialization proofs remain in the Epoch adapter. Earlier profile and Carrier
names are interpreted for retained compatibility, not offered as new runtime
protection modes. The exact `candidate_evaluation.go` and `assignment.go`
bridges grant no imports to other Epoch files or back into the old tree.

| Owner | Responsibility |
|---|---|
| New Network domain | Candidate and acquisition policy; generation and profile acceptance, conflict/rollback, trusted time, exact membership and retained-assignment binding; separate local participation restrictions |
| Epoch and closed-profile authentication adapters | Canonical grammar, signatures, commitments and verified public document facts; successful verification alone does not select current state |
| State application adapter | Exclusive operation ordering, loading verified history, invoking domain decisions, committing their effects, publishing observations under one read lock, and coordinating joined background work |
| Durable adapter | Exclusive filesystem root, immutable bytes, transactions, sync and recovery reads; no decision about authoritative generations |
| Source transport | Bounded authenticated retrieval/serving and framing; no candidate acceptance or winner selection |
| Local participation restrictions | Separate durable local role/exposure exclusions and retention until their using work joins; not the global Epoch aggregate |
| Process resource owner | Resource observation, protect/drain signals and process sample rendering |
| Node / Endpoint / Route | Role/Purpose rules, participant and path selection, operation binding, transport, deadlines and joined execution |
| Admission / Hosting | Token issuance/spending and physical budget/reservations respectively |

The domain imports only the standard library. It cannot call State, Node,
Endpoint, Route, Admission or Hosting. The new State application consumes the domain only
through the exact adapters listed in package-map and enforced by architecture
tests. This migration boundary grants no general access to successor packages.
New runtime composition imports only its registered application or evidence
package. It gains no physical-root access from that import.
The State application cannot import token debit, private signing or Hosting.

The adapters have independent reasons to change: `epoch` owns authenticated
Epoch/View grammar and proofs, `closedprofile` the signed role profile grammar,
`source` the finite TLS protocol, `state/durable` the global root transaction
mechanics, `state/journal` the canonical ARDS1D4 distribution
journal bytes, and `duty` the distinct local restriction journal. The two physical
roots cannot be collapsed into one lifetime or transaction. Keeping these
byte mechanisms preserves recovery obligations; it does not preserve their
former ownership of Network policy. New command composition exercises the new
owner. Future Node, Endpoint and Route replacements consume explicit observations
and retained-duty contracts; they do not require changes to old consumers now.

The architecture gate permits only the State package to import its journal.
The journal holds neither the durable root nor authority to accept a generation.
Unlike the former nested Go `internal` boundary, this restriction is checked
by CI rather than by the compiler.

Within State, `distribution_commit.go` orders the verified Epoch write,
distribution journal commit, and active pointer mirror. The journal is the
durable acceptance floor. `distribution_recovery.go` verifies the retained
chain on the original exclusive lease and reconciles a stale mirror before
publishing State. Read-only inspection verifies the retained evidence and
refuses a mismatched mirror without writing it. Source acquisition and
exposure history stay in the same distribution journal.

The closed-profile public token-key adapter is the exact permitted consumer of
Admission's `issuerprofile` leaf. It delegates canonical SPKI validation there;
no second production RSA-PSS parser is retained in Network. This gives the
format adapter no quota, stock, spending, private keys or signing access and
does not grant an Admission import to the pure Network model.

## Application ordering

`LocalParticipation` is the separate installation restriction aggregate. It
owns producer-scoped replacement, identity/family collision decisions, ordinary
Initiator and same-producer Source-pair exclusions, finite limits and expiry.
Other producers may prune expired time-held facts but cannot expire or remove
a live Direct Source or `node-duty`. Its producer releases that live fact only
after dependent work joins. Prepared and quarantined Node facts remain time-held.
The original Node producer still refuses work at the earlier Epoch/Record bound;
retaining a live conflict after that bound grants no assignment or permission.
Lost or unresolved live-Node cleanup retains the conflict rather than inferring
join, automatically adopting its producer or resetting the root on restart.
Node restriction classification cannot choose the ordinary Initiator
exemption or turn an assignment into a Direct Source; it retains the earlier
Epoch/Record bound. Copied facts cannot mutate either aggregate.

Short operation acquisition preserves the original caller's cancellation
unchanged when its newly acquired native lease releases successfully. A real
release failure remains joined with that cancellation; consumers must not
classify arbitrary wrapped physical failures as ordinary caller retirement.

The participation lease records unconfirmed directory changes before creating,
renaming or removing journal entries. A failed directory sync leaves that
record in place even when staging names have disappeared. An empty lease
record from an existing journal requires confirmation. A live Node check
reuses directory confirmation only for the previously observed generation,
with a clean lease record and no staging entries. It still acquires the same
exclusive lease and verifies the current generation and producer. Recovery
continues to synchronize the directory and restore a pointer from its durable
watermark before a check can publish the recovered observation.

`NodeParticipationFacts.OriginalNodeRestriction` is the separate Network-owned
projection consumed only by the private `duty.OpenNodeProducer` invocation.
It validates the same assignment/family/bounds and produces one `node-duty`
restriction, including for an Issuer's authenticated Rendezvous assignment.
The caller supplies no class. This live restriction conflicts through actual
joined producer release even after work expiry; it never extends NotAfter or
allows expired work/fresh mint. Existing assignment-specific `Restriction`,
`RetainNode`, persisted facts and their pruning remain unchanged. No additional
fence record bypasses producer/identity/family duplicate policy, and Node never
removes a foreign Source record. Its native journal control requires expired
Rendezvous work refusal, retained conflict before join, failed same-family Source
replacement, expired fresh-producer refusal and fresh Source success only after
original joined removal. Supplied facts qualify this local mechanism, not signed
State or live Issuer/Carrier/native-process acceptance.

The exact `duty/participation_policy.go` adapter applies these decisions to the
existing role journal. Root leases, watermark/generation continuity, canonical
schema and strict version-1 conversion remain with that physical owner. Retired
class names are recovery inputs, not new role modes. Record, producer, Source
capacity and conflict refusals remain separately identifiable to consumers.

`Acquisition` owns the immutable two-Source/four-selector cycle, original
deadline and order, exposure-history bound, consumed and interrupted attempts,
terminal outcomes and bounded backoff. A received BY_DIGEST response without a
recorded verified outcome remains consumed on recovery. Resumption uses the
recorded deadline and seed; expiry terminalizes the cycle and records failure
rather than extending its contact horizon. Transition proposals own their
copied exposure slices. Invalid Source indices and new exposure growth refuse
before contact; terminal outcome values and exact digest selectors are checked.
Closure also marks consumed attempts with missing results as interrupted;
absence of a new observation cannot erase an already recorded outcome. A wave
with no valid observation enters backoff instead of clearing failure history.
The domain itself refuses a new cycle before its durable retry time.

The State adapter translates this value through `source_acquisition.go` into
the existing distribution journal. Its sequence, Epoch/profile facts and time
floors retain one ordered commit boundary. Source transport supplies bytes;
the application draws randomness, commits before contact and retains local
live exposure guards until its dependent work joins. Status/outcome numbers,
journal bytes, jitter and whole-second deadlines remain compatibility duties.

The live State application's `CurrentRuntime` supplies coherent authenticated inputs while holding
its existing lock. It performs durable profile reads before sampling trusted
time. It asks the domain to bind and observe the accepted state; consumers
cannot combine independently read profile and diagnostic snapshots into a view.
State releases its lock before network I/O, token debit or Hosting operations.
Consumers obtain another observation at their existing recheck points.
Route obtains the current member and validates its retained duty in one
lookup against the same observation and time sample.

Source and offline intake authenticate candidate content, signatures and
committed View before history reconciliation. Successor checks must not discard
a signed second identity at a retained number before the domain sees it. Live
schema, requested object/index and time checks still precede acceptance; invalid
signatures or a different Network cannot create an authenticated conflict.

Offline intake requires confirmed time before verification and rechecks it
before publishing. A signed validity start may be used to authenticate future
bytes, but cannot serve as clock evidence. Offline activation requires both
the monotonic estimate and independent observation to have reached that start;
expiry uses confirmed time. A future genesis leaves no accepted generation.
A future successor is retained as pending; only a complete Source wave can
promote that exact pending digest. Offline intake never changes the retained
time floor, including on replay, pending publication, or authenticated conflict.

A discovered conflict must be committed or the live owner must retire. The
application retains the original failure and joins its work during Close.
An uncertain publication never becomes accepting authority. Source publication
must preserve local exclusion guards for any generation that may still serve
work, including predecessors with active users. Separating domain decisions
from effects does not change this ordering or permit early guard release.

A new generation never extends an existing operation deadline, selects a new
path implicitly, refunds durable token debit or prematurely releases a Hosting
reservation. Those effects remain with their respective owners.

`cmd/ardents-next/network_authority.go` maps one fresh new State observation to
new Admission facts. Its issuer provider checks the exact profile-selected
Node, duty, role and provisioned signing public key. Its receiving provider
checks the retained generation/Epoch/profile/Node/duty binding and separately
bounds work by the member's validity, profile and retained horizon. It preserves
the original signed profile and all cohorts. A current profile cannot revive
an expired member. The command closes Admission-owned roots before its Network
root and retains closure failures. There is no old Node adapter on this path.

## Contracts for subsequent domain replacements

| Consumer | Network contract | Consumer-owned responsibilities |
|---|---|---|
| Admission composition | Fresh `CurrentRuntime`, copied `ProfileFacts`, exact live issuer/member lookup | Translate public facts; compare provisioned signer; issue/debit/verify/spend in Admission; no fallback on authority failure |
| Node | Fresh observation, `RetainDuty` and future `MatchDuty`; separate local participation owner | Check role, Purpose, local exclusions and private identity; start/stop/join duties and keep physical reservations until join |
| Endpoint | Same-generation copied membership/profile; ambiguous identity/key lookup refuses | Select participants and recipients; retain operation identity, channel binding and original deadline; recheck before and after durable presentation |
| Route / Carrier | Current selected peer identity, key, signed address/Carrier facts and bounded validity | Apply path/Purpose rules, authenticate the actual peer/channel, perform transport and enforce original lifetime/byte limits |
| Hosting composition | No Network-to-Hosting call; current authority is checked by the work application | Reserve physical work and termination before effects; transfer ownership once; release only after joined work |

Observation is a value at a checked time, never a live lease. Each consumer
obtains another observation at admission and post-commit boundaries. A retained
binding cannot be silently rebound to a successor. A change refuses new effects;
the execution owner cancels and joins dependent work. Observer callbacks cannot
reserve Hosting, execute transport or call back into the Admission owner whose
lock is held. Network never calls consumers under its authority lock.

`CurrentRuntimeWitness` performs that same full observation and additionally
returns an opaque original-State refusal witness. Concurrent requests already
waiting for physical I/O may share one observation. State closes that set of
requests before opening either original file and samples trusted time after
the reads. A request arriving during a read requires a subsequent read.
Every caller checks its own work permission. A caller of
`CurrentRuntimeContext` can withdraw while waiting for a State writer or while
its round is queued. A waiting or active writer blocks new observations.
Writer release only wakes waiting callers to retry the State read lock.
Withdrawal before acquiring it leaves no pending read. State
serializes withdrawal and admission under the queue lock and drops a round
when its last waiter withdraws. Once admitted, each caller retains its State
read lock until the physical read completes. An uncontended caller reads directly. During contention one
State worker drains successive queued rounds and exits when the queue is empty.
State may reuse one empty round after its last caller has copied the result
or withdrawn before admission. Each reuse has a fresh completion signal and
retains no profile, observation or refusal from the previous round.
Sequential observations always reread disk. Each immutable `RuntimeView`
has its own observation time on a single copy of the bound membership.
Views share immutable member records and indexes. State compares the verified
digest of the exact bytes with the freshly read acceptance record.
When the read bytes equal the entire original
authenticated profile for the same authority and Epoch, State uses that
profile's verified digest. Any different bytes require signature verification.
The witness cannot replace fresh reads, authenticate copied
facts, renew a deadline or grant an operation. Its local `CheckCommit` compares
the exact profile and an atomic retirement projection without storage I/O,
callbacks or acquisition of the State mutex. State captures a local origin
after the durable read and before the clock samples. It advances the confirmed
instant for refusal by the greater of elapsed monotonic time and the change
in the local calendar. This includes sampling and verification latency.
The host's absolute date never replaces the confirmed instant at handoff.
An expired projection retires the original admission. A simultaneous loss of
both elapsed measurements still needs independent continuity evidence.
Close, unsafe retirement,
authenticated profile/conflict or active-generation change, and a failed full
observation invalidate existing witnesses synchronously. A later successful
observation cannot revive an invalidated original witness. An exact repeated
profile does not revoke it. Source/Responder retain the original witness across
physical replacement and refuse a different owner or invalidation generation.
Network still owns its own roots and joins; the witness transfers neither.
The active observation round reuses one signed-profile buffer, bounded by the
maximum profile size plus one overflow byte. Its acceptance-record reader uses
separate fixed-size scratch. Each original file is reopened and read through
EOF or the overflow byte. The verified profile and returned RuntimeView own
their data and cannot be changed by the next round. Under its storage mutex the
durable root reuses the two path strings for the exact generation and a fixed
acceptance-record buffer. It clears that buffer before unlocking, including
on read failure.
On Linux the bounded reader owns one private blocking descriptor at a time and
reads it directly through EOF or the overflow byte. It preserves the original
open, read and close error boundary. Other platforms use the same bounded
read with their native os.File handling.

## Verification boundary

Domain behavior tests exercise reconciliation, ambiguity, observation expiry,
returned-data isolation, profile conflicts and clock evidence without clocks
or I/O hidden in the model. New signed-input State tests exercise the
application boundary, real durable roots, failed/sync-uncertain publication and
reopen. Integration uses only opened new Network, new Admission and new Hosting,
real blind issuance and durable roots. It proves pre-spend refusal, retained
burn after a signed successor, root recovery and reservation retention through
joined socket work. It does not qualify a Route or either selected Carrier.
Those integrations belong to subsequent domain replacements.

This change does not alter wire bytes, signed identities, stored generation
names, root formats or recovery rules. Existing physical data mechanisms may
be reused without preserving their former ownership of domain decisions.

## Direct-Origin distribution composition

The offline `source prepare-trust` command emits the existing two serve plans
and installed Source acquisition declaration from supplied public credentials
and independent commitments/pins. Source owns the public observation and shared
transport-key transcript; preparation owns original input/output custody. It
opens no State/participation root and receives no private key. Its
`reference_time` is separate from runtime `clock_observed_at` and grants no
clock override. Runtime uses the existing pure installed Network declaration
projection followed by actual key loading and State.Open; only State authenticates
the returned AREP-v3 material, accepts profiles and owns time/exposure/floors.
Neither a public observation nor the generated headless declaration supplies
Installation/startup permission. The native two-Source test composition uses
that same projection explicitly without claiming qualified installed startup.

The canonical `ardents-next source prepare-state` finite producer adapts the
same public serving declaration to State with no acquisition or serving half.
State owns the finite `PrepareInitialSource` operation and its public pin
projection. The invoking non-root UID and primary GID must own both vacant
roots. The IDs may differ. With no additional groups, the CLI retains the
original public input and ancestor descriptors and both runtime-owned 0700 directories through genuine `State.Accept` and
joined Close. `State.OpenFresh` and its durable owner exclusively create the
first State lease and refuse every previous or partial claim before recovery.
After signed acceptance and fresh original-input checks, `duty.Initialize`
creates only an empty first participation generation with its own exclusively
born lease. Participation is not a Source producer or exposure permission.
Existing histories refuse before State mutation; a competing/failed later
participation initialization leaves accepted State intact, and another
`prepare-state` refuses rather than completing or resetting that partial pair.
Every original owner closes before the preparation receipt. The command opens
no runtime TLS key, serving/acquisition transport, Guard or Installation Startup.
The Source response needs the accepted Epoch and materialization;
this producer does not accept a Route profile or establish current membership,
duty or effective-family eligibility. Partial acceptance remains durable state,
never permission to reset or automatically repeat initialization. Native operator
preparation and the complete signed producer/client chain need their own evidence.

The root-only Linux `OpenSourceInspection` supports explicit stopped Source
replacement through the canonical Node composition. It retains the original
finite caller, independently opens existing read-only State/participation
descriptors under their own exclusive leases, and binds checks to the exact
serving declaration and observed numeric principal. It validates the retained
signed chain, security floor, pending evidence, trusted currentness and absence
of unresolved participation producers. Missing markers, pointers or floors,
unknown/partial entries, substitution and original native failures refuse;
opening never initializes, repairs, prunes, clears exposure or activates a pending
generation. It constructs no mutable State runtime, Source listener, acquisition
plan or `CurrentRuntime` observation. Copies share synchronous local denial,
first failure and joined descriptor/lease release. Installation owns the separate
original retirement and replacement transaction; it closes the inspection
before publishing successful completion. Native component tests belong to
`network-signing-linux`; they do not establish installed replacement acceptance.

There is no separate stopped-Node read-only inspection after retirement of its
last orchestration consumer. Live Node duty, State retained opening, signed
history and role-specific repair continue to own their existing checks. Source
retains the separately scoped inspection above; its result does not establish
Node retirement, recovery or installed replacement.

`ardents-next source inspect-latest` calls `internal/domain/network/source/inspection`
for Source's finite `InspectLatest` contact. The inspection owner retains
original local public inputs and its own
protected client key, uses the shared complete declaration/key-separation/mTLS
checks, and returns only one bounded response after original socket/callback
join. That response is private local unaccepted evidence, not a Plan, State
observation, independent-family claim or two-source acquisition. New State's
ordinary acquisition rule still requires two fully declared distinct families;
inspection creates no second Source or accepting fallback.

Both Source TLS roles require a nonzero verification instant. Go treats a
missing TLS clock or a zero X.509 reference as permission to read host time.
The TLS time hook cannot return an error. On missing evidence the adapter
returns a rejection value beyond every encodable certificate validity end
so normal chain verification fails. That value never becomes a Network
observation, changes the OS clock or enters durable history.

`ardents-next source serve <plan>` consumes State's existing serving configuration,
Current/Wait/Close and PermitWork with the original caller lifetime.
It opens independently prepared State, borrows no old runtime root, and supplies
no new acquisition or refresh policy. State joins listener/handlers/background
work and releases its own guards before composition clears the loaded key.
Cancellation interrupts original Source sockets and joins their callbacks before
active-handler release. Output success is diagnostic and grants no authority.
Each socket retains one physical TCP Close result across cancellation and normal
retirement. Client cleanup failure discards the response; a serving handler's
native cleanup failure stops further accepts and remains in the joined serving
result. TLS close-notify output remains a peer-controlled exchange outcome,
separate from the original TCP Close. Successful physical retirement preserves
the original cancellation identity consumed by State's shutdown classification.
Actual TCP and mTLS shutdown controls cover late native failure, peer reset and
callback join; they do not qualify an installed Source invocation.

A five-second retirement notice reports unavailable physical completion while
composition keeps waiting for the original Close. It retains State/process/key
custody and the failed outcome; later join cannot convert the notice to successful
cancellation. The reporting interval grants no operation or cleanup completion.

State retains its exclusive root lease through all original serving-producer
cleanup and the local guard transaction's joined Close. Only then does it release
the State root. The serving producer is root-derived: releasing the root earlier
would let a successor start while an older Close could still remove its guard.
A fresh invocation therefore cannot acquire that root during original guard
removal. Physical handler join still precedes removal, and uncertain removal
retains its failure/collision semantics; no producer identity or format changes.

## Explicit Source producer recovery

Linux infrastructure launch retains an actual original `systemd.SourceRuntime`
and supplies its repeatable quiescence check to State repair. State holds a
no-write retained State reader and participation
operation simultaneously, authenticates the signed chain/time/exact floors,
and refuses pending/wave/conflict/exposure/partial history or any other duty.
The sole serving duty must exactly match the authenticated current generation.
The native adapter binds the fixed service account, exact roots, stopped manager
facts, independently empty kernel cgroup and absence of any other process of
the Source principal before the one producer removal. The process check excludes
old manual invocations outside the unit with a still-live volatile completion.
It abandons a dead invocation without asserting successful SourceCompletion.
The latter is volatile and is acquired before supervision, not after a crash.

`durable.OpenRetainedReader` creates no writable probe and exposes no writes.
It reads below the staging that an interrupted State transaction left and
leaves that staging in place: repair never writes State, and the exclusive
lease proves that none of it is in progress. `duty.OpenRetainedOperation` keeps
refusing participation staging and a mismatched pointer/watermark, because the
repair commits to participation and ordinary recovery would modify them first.
The repair needs no full State Open before or after a crash. `CheckSourceProducer` is read-only;
it cannot claim/remove a producer or establish native quiescence. The repair
uses the existing participation commit, preserving generation continuity and
State floors. Pre-commit refusal preserves every original file; post-commit
cleanup/commit uncertainty returns failure without pretending rollback.
The [operator contract](network-route-node.md#source-lifecycle-and-forward-program-change)
owns its bounded conditions; actual installed evidence is separate from these
domain-admission tests.

## Retained history at command boundaries

`network inspect`, Admission authority consumers and standalone Node commands
use `state.OpenRetained`, which requires existing State/security/participation
history and its original native lease. A missing lease is not recreated; symlink,
reparse-point and hardlinked leases refuse. Explicit initial State preparation
retains `state.Open`. These boundaries do not infer whether an entirely absent
root existed previously, and do not qualify a new native platform.
