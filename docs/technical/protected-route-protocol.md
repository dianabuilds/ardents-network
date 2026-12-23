# Protected forwarding protocol

**Development candidate.** This tree builds only the ADR-0143 combination
of Connection v4, JOIN 3 and the kind 17 parent exchange. References to A
describe the separately pinned serving predecessor. No build option restores
it here. Installation and traffic still require the separate adoption decision.

[ADR-0143](../adr/0143-separate-receive-limits-replay-and-paid-join.md) governs
Route framing, paid JOIN and Forwarding in isolated development of S only.
The serving rules below remain in force for A. No S traffic is authorized.

Status: **closed successor design contract**; authenticated generation 3,
profile name `ardents-route-v3`. It is the one construction for the
[selected workload](../product/protected-service-workload.md).
The maintained tree already contains closed v3 Node duties, Carrier/ARDP
owners, and the protected Endpoint's v3 composition. This contract does not
claim that their combined installed C0 journey has been qualified. Retained
generation-2 records and readers have separate retirement or migration
obligations; they do not define a fallback Route.

The isolated new-domain retained-prefix operation and its command composition
are described in [the retained-prefix owner](successor-route-prefix.md).
Installed Service transfer and recovery have separate
[verification profiles](../development/testing.md#installed-stream-throughput).

## Carrier, cryptography and information flow

For the nearest closed release, [ADR-0136](../adr/0136-return-quic-from-patched-official-source.md)
returned QUIC to the Carrier set on 2026-11-28, superseding
[ADR-0122](../adr/0122-select-tcp-only-closed-release.md) for the Carrier set
and restoring ADR-0048/ADR-0081's dual-Carrier selection. The return is delivered
in stages. The Carrier selection admits QUIC again (#1081); until the
both-Carrier qualification is accepted (#1082), no installed role is qualified
on QUIC. Historical QUIC identities keep their bytes and are not reinterpreted
as TCP.
The original ADR records the historical dependency version; the
[dependency register](../development/dependencies.md) owns subsequent version
acceptance and `go.mod` records the candidate's actual version. Historical
exact-version evidence does not qualify a changed candidate.
ADR-0081 selects successor Carrier profiles
`ardents-carrier-tcp-tls-v2` and `ardents-carrier-quic-v2`.
[ADR-0137](../adr/0137-reserve-forwarding-credit-before-admission.md)
selects advance reservation for Forwarding credit and larger dedicated JOIN
frames. The Carrier and ordinary inner role TLS use ALPN
`ardents-route-v3-join-refill-1` under signed Network profile `ardents-route-v3`.
[ADR-0139](../adr/0139-expand-the-funded-data-join-receive-window.md) selects
`ardents-route-v3-data-join-2` only for the inner TLS channel on an authenticated
data JOIN OPEN. The holder and Rendezvous pin that ALPN before the role's
HELLO and ADMIT. A peer of an incompatible JOIN edition fails this handshake.
For the isolated S profile only, that inner ALPN is
`ardents-route-v3-data-join-3` with no downgrade; see
[the isolated S amendment](#isolated-s-route-and-admission-amendment).
Both Carriers carry the same protected lane and inner TLS
composition. The old v1 identifiers retain their generation-2 meaning; a new
ALPN/binding must not silently change that signed identity. Retain the QUIC
profile's single ordered bidirectional stream, disabled datagrams, 1200-byte
initial-packet configuration and bounded cleanup. ARDP multiplexes inside
that stream; QUIC streams do not become a second lane authority.
The stream and its connection each start with a 192 KiB receive window.
Both windows have a fixed maximum of 192 KiB for the lifetime of the Carrier.
The authenticated receiving Node Record selects exactly one
Carrier for an attempt; no race, negotiation or failure-triggered fallback
selects another. Replacement requires a separately authorized fresh Attachment
under the same protection generation. Qualify both Carriers for this release
(#1082). The reply-budget correction of the Carrier source is exercised by the
required session test against the production listener and client.

Adjacent Node Carriers retain exact current Node-key authentication.
Endpoint-to-Entry and inner Endpoint-to-role TLS use authenticated server keys
without stable Endpoint client certificates. The issuer authenticates an
issuance holder only inside its confidential operation. Disable tickets,
resumption, 0-RTT, session caches and peer-supplied certificate roots.

Each literal successor endpoint has one v3 listener for both direct role TLS
and Node Carrier TLS; a second listener, endpoint or ALPN is not implied. The
listener requests but does not require a client certificate. After TLS and
before an ARDP frame, exactly one current State-authorized Node certificate
selects the outer Node-Carrier state; no client certificate selects only the
direct Endpoint-to-role state. An unexpected, malformed, multiple, expired or
non-current certificate is unavailable and closes before ARDP work. Direct
role state refuses a certificate and Node-Carrier state never falls through to
direct role handling. The shared finite TLS-handshake reservation applies
before this classification; source identity or a rejected certificate cannot
increase it. The shared listener starts each bounded TLS/first-stream
acceptance interval when that connection arrives, not when the listening duty
begins waiting. Its maximum remains ten seconds. The listener owns independent
handshake work within its existing capacity, and cancellation of an individual
Accept bounds only that caller's wait. Closing the listener interrupts and joins
work it still owns. Listener idle time consumes no peer handshake allowance.
No HELLO, admission, parent or authority deadline is extended.
Use the exact Node/role key from authenticated State, not Web PKI or DNS.

Use the Go 1.27.2 build baseline selected by the
[dependency register](../development/dependencies.md), which supersedes the
Go 1.26.8 successor baseline. Historical component evidence retains its actual
compiler. Fix TLS key exchange to X25519MLKEM768 and
X25519, in that order, for
this closed profile. Both are part of one configured TLS profile; selection
cannot cross an authentication or privacy generation. Go's TLS 1.3 cipher
selection remains its maintained implementation. No post-quantum anonymity or
security claim follows. Service recipient HPKE is the existing X25519,
HKDF-SHA256, AES-128-GCM suite with independently generated short-lived keys.
Do not implement these primitives.

The five data positions remain User Entry, User Interior, Rendezvous,
Service Interior and Service Entry. A separate Introduction path carries no
Application Data. Each Endpoint selects its own leg; a Node sees only its
adjacent peer and the next hop it must open, not a supplied complete path.

Preserve the current Role Domain and Entry/Interior Set contracts. In the
closed profile, duty subroles are disjoint for the assignment lifetime:
endpoint adjacency, interior forwarding, Introduction delivery, data joining,
resolution, issuance and Permission authorization cannot be combined on the same Node to bridge a
forbidden observation. Known-family exclusions apply as well. A role change
requires expiry/drain of every old assignment, not a new advertised key alone.

## Selection and readiness

A signed profile fixes eligible duty sets, exact Node addresses/keys, common
admission configuration, finite validity and the profile digest.
A profile cannot be accepted without the existing State/enrollment/time
checks. A Node's advertised IP is a dial input only after this verification.
No hostname, arbitrary IP, URL, route list or replacement trust root comes
from an Application, Descriptor, Introduction capsule or relay.

### Authenticated closed profile

The profile is public configuration authenticated by the same independently
pinned closed State authority, under a distinct signing domain. A distributor
has no signing or acceptance authority. Verify the existing current Epoch first,
then verify the profile against that exact Epoch and its authenticated authority;
an Application, issuer or Node certificate cannot supply this trust root.

All integers are unsigned big-endian. The hourly profile body is `ARDCPR03`[8],
version u16=3, Network[32], State-generation[32], Epoch u64, Epoch-digest[32],
not-before u64, not-after u64, issuer-Node[32], issuance-authority-key[32],
Node-count u16, that many Node entries, key-count u16 and that many token-key
entries. Append one Ed25519 signature[64] over the domain
`ardents-closed-profile-v3\0` followed by that body. Profile digest is SHA-256
of the complete signed record. The closed State verifier owns acceptance and
returns an immutable verified profile; credential code consumes its narrow
issuer/key/permission projection, never an unchecked raw-profile callback.

[ADR-0140](../adr/0140-renew-admission-on-live-connections.md) adds the
[delegated profile](private-admission.md#delegation-for-short-permissions)
for short Permissions. Its magic is `ARDCPR04`[8], version u16=4 and State
signature domain `ardents-closed-profile-v4\0`. After issuance-authority-key
and before Node-count it inserts the Permission signer key[32], schedule
signer key[32] and offline delegation certificate[176], in that order.
The certificate binds the Network, Issuer Node, Issuer duty generation
and Permission signer. State checks the separate signing purposes and
joins the public facts to its authenticated Epoch. All other field widths
and the digest rule remain unchanged. The signed profile version selects
the grammar. Neither a failed verification nor a missing duty permits
fallback. The Epoch envelope and Route framing remain generation 3.

The pinned closed State itself has one accepted envelope: new closed Epochs
are admitted only as AREP v3, and a retired v1/v2 envelope is refused with a
typed error before any durable effect (ADR-0111).

`ardents-next network prepare-closed-profile` renders the canonical
unsigned body from a bounded public plan. `network sign-closed-profile`
reconstructs that body, checks the reviewed prepared artifact and its digest,
and signs with the protected PKCS#8 Ed25519 key matching the independently
pinned State authority. The Admission authority in the profile is separate.
The command commits and verifies a fresh signed profile artifact and reports
its digest. `ardents-next network inspect-closed-profile` verifies the exact
context and signature using public inputs. Network State separately owns
durable profile acceptance.

Each Node entry is Node-ID[32], SHA-256(exact signed Node Record)[32],
Role-Domain u8, subrole u8 and duty-generation u64. Sort by Node-ID and reject
duplicates. Domain values are Initiator=1, Rendezvous=2, Responder=3,
Introduction=4. Subroles are adjacent=1, interior=2, Introduction delivery=3,
data join=4, resolution=5 and issuance=6. Adjacent/interior use one of the three
adjacent Domains Initiator (1), Responder (3) and Introduction (4); Rendezvous (2) is never adjacent. Delivery uses Introduction; data join/resolution/issuance use
Rendezvous. The issuer entry is the sole issuance subrole.
Only the delegated profile admits subrole 7 (Authorization). It requires
exactly one such Rendezvous duty, with a different Node key and family
from the Issuer. Current Node Records
supply the exact address, Ed25519 key, family and selected Carrier; their digest,
identity, assignment and duty must match: the State verifier joins each entry's Role-Domain to the assignment the accepted Epoch gives that record's family, refusing an unknown or mismatched assignment before durable acceptance and on every read-back (ADR-0103). No address/key is duplicated in this
profile. Subroles refine existing Role Domains; they do not create new ones.
Node Record schema 2 retains its canonical byte layout, but this generation
requires one of the two successor Carrier identifiers above. Schema 1 and the
old v1 profile values remain generation-2 compatibility inputs only. State
must reject them for a generation-3 duty before any dial.

Token-key entries are window-start u64, class u8, DER-length u16 and the exact
RSA-PSS SPKI bytes from the [admission contract](private-admission.md).
Sort by window-start then class and reject duplicate pairs or reused keys.
Both profiles allow at most 32 Node entries and 18 token-key entries.
The hourly profile uses three classes per aligned hour for up to six hours.
The delegated profile requires consecutive 30-minute cohorts starting at
not-before, each with classes 1, 2 and 3 in order, ending exactly at
not-after. The same key-count limit thus covers at most three hours. No individual holder
gets a different configuration. Each token window lies inside the signed
profile and Epoch validity. The complete public State/profile inventory remains
inside the qualification owner's 64 KiB cap.

Exactly one profile digest is accepted per current Epoch. Persist its digest
beside State's existing generation/epoch floors before exposing it. Two valid
digests for that Epoch are a durable conflict; do not choose by arrival order.
A successor Epoch may bind a new profile only after normal State acceptance.
Expiry, withdrawal or conflicting authority prevents new work; existing leases
obey their original terminal bounds. This new persisted projection must be
included in migration and crash tests; it cannot reset State's existing floors.

For each activated adjacent Role Domain, select two eligible Entry Set members
once per installation from current State using a CSPRNG; hold for 6 hours or
the earlier assignment expiry. Choose one active member. Failure may use only
the already selected second member within the operation's retry bound; it
cannot sample a third or rotate the set. Choose a two-member Interior Set per
Isolation Context or Service role for 30 minutes, bounded by duty validity.
The Endpoint fixes the initial member and permitted alternative before dialing.

Select a Rendezvous uniformly from current eligible data-join duties after
excluding all known conflicting Node/family observations. Retain that public
Node choice only within the same local Isolation Context for at most 30 minutes
or earlier duty expiry. Select at most one eligible alternative at the same
time; failure cannot sample an expanding set. This retains a Node choice, not
a join, admission, terminal TLS session or cross-context identifier. An Introduction
request cannot force Publisher Entry/Interior resampling. The closed duty
partition makes a Rendezvous candidate ineligible to be a Publisher Entry.
A fresh Connection always has a new join secret and terminal channel.
A Node may host other Connections; completed Rendezvous state is never reused.
Exact-duty validation checks exclusions in their existing lists, together
with the original Entry and Interior, without building a combined list.

The inspected Endpoint client currently requires a unique current terminal
duty and refuses multiple matching assignments; it does not implement the
general Rendezvous choice and preselected-alternative lifecycle above. Its
Interior pair is deterministically derived from the retained Entry pair and
Role Domain, then retained by the local owner; independently owned contexts
can therefore derive the same pair. The
[Route boundary analysis](../development/domain-map.md)
distinguishes that implementation limitation from the unresolved interpretation
of Interior selection independence. These observations do not narrow the
selected contract or authorize resampling during a package move.

One target-free Entry/Interior prefix may remain prepared per admitted local
context for 120 seconds after actual work. A prefix belongs to one outbound
Isolation Context or one Publisher role. Fresh terminal TLS lanes separate
Name resolution, reachability, Introduction, issuance and data joining within
that owner. Reusing this outer prefix does not reuse a Gateway session or mix
private caches. It may host concurrent child lanes for the same operation.
Source bootstrap and Publisher Introduction/data Role Domains remain separate.

The source owner serializes terminal OPEN allocation with emission order and
retains a separate reader, credit and deadline for each child. The retained
Entry/Interior framing reapplies its original parent deadline to its own CREDIT;
a completed child's payload deadline cannot poison later parent consumption.
Source child CREDIT likewise uses the child's admitted lifetime rather than
the deadline left by a completed inner payload write. This does not extend
payload write authority; a changed payload deadline still interrupts its
already started payload frame and retains any resulting write failure.
Waiting for the physical writer or payload credit remains bounded by the exact
payload deadline, including concurrent deadline updates. Updating a deadline
still interrupts an already active physical frame. Cancellation removes
unemitted work without sending a CLOSE for an unknown lane. An already emitted
CREDIT may finish within the earlier of its original write deadline and the
same one-second cleanup bound; later deadline updates cannot extend that bound.
That already selected control keeps the same bound through nested TLS/BYTES
framing using private whole-write ownership, without inspecting ciphertext or
granting another frame or credit effect. It still retains every actual failed
write; lower framing must not reclassify it as interruptible new payload solely
because TLS carries its original bytes inside a BYTES frame.
A received complete next-peer CLOSE retires queued forwarding work independently
of downstream delivery, while physical write failures remain terminal errors.
The reverse copier may join that CLOSE after the dispatcher selects a child
frame but before emission starts. That terminal witness retires the selected
unemitted work without failing the shared parent; generic transport loss does
not supply it, and an existing physical write retains its error.
A local child or parent deadline also retires reverse receive authority. Late
frames for that owner consume no new queue reservation and cannot invalidate
other owners sharing the physical Node Carrier. The shared reader checks that
retirement before queueing and again after a physical queue-full refusal, since
expiry may occur while waiting for the queue lock. A live owner's exhausted
queue or invalid frame remains a failure; expiry grants no further work.
If a queued child CLOSE has not begun emission when its parent fails, cleanup
joins physical retirement without replacing the original traffic error with a
new cleanup error; a failed physical retirement remains a cleanup failure.
If an emitted child cannot send its required terminal CLOSE within the cleanup bound, the source
retires and joins the physical prefix; it cannot report that child as cleaned up
while retaining a usable parent.
A counted source lifetime worker expires idle readiness after 120 seconds.
An admitted child's completion starts the next idle interval; rejected or
unemitted children cannot refresh it. Live child work still obeys the original
parent deadline. Autonomous retirement joins the source and nested readers
through the same terminal path as explicit Close before notifying Endpoint.
Endpoint observes that completed retirement before new private work; it keeps
the context's source members, allocation and exact pending-batch binding.
Retirement never creates another bootstrap allowance or starts an idle refill.
Endpoint retains that live Source and any in-progress opening in one concrete
lifecycle owner. Other local operations receive only a read-only handle bound
to the exact published opening; retirement invalidates it before joined Route
cleanup, so a retained consumer cannot act through a retired or replacement
prefix. Opening completion publishes only while its exact reservation remains
current. A late completion closes its own result without changing replacement
state, retained members, allocation, deadline, or bootstrap-batch count.
Descriptor lookup takes a separate exact Source acquisition for its one Control
exchange. Its completion must still match the live Source and lookup operation
before verified proof or conflict-floor state is committed. Stop, cancellation
or Source replacement invalidates that acquisition; releasing it cannot release
or revive the replacement. Descriptor publication and JOIN retain their current
separate consumers until their bounded ownership slices.
An idle Publisher checks an incoming capsule's independently selected current
Rendezvous and control-family separation without opening a Source. Only an
accepted capsule may prepare Source/Responder forwarding. Source readiness and
ordinary token issuance share a cancellable context-local operation reservation;
Descriptor acknowledgement and Service streams do not hold it. Admission,
registration and publication revalidate their own authority after waiting for
actual issuance instead of treating another valid issuer operation as lost
publication authority. A private local pair lifecycle makes a Registration
current only after the Descriptor ACK is revalidated, preserves the monotonic
durable Publication/Instance floors on failure, and rejects every late commit
after the withdrawal drain barrier. Existing pending batches and finite allocations remain
unchanged. A cancelled waiter cannot release the active operation's reservation.
During explicit reader resolution or scheduled publication, Endpoint ensures
an unspent forwarding token is available per retained Source receiver for the
next open, obtaining only missing tokens through the current admitted Source and
existing allocation. Observing a joined Source precedes the decision to reopen;
no idle task replenishes stock or resets the two-batch bootstrap limit.

Node-to-Node Carriers established by real work may be retained for 120 seconds
after their last child closes. Key the local pool only by exact current
Network/profile, two public Node identities and selected Carrier; at most one
Carrier per directed peer pair and 32 per Node. Do not pre-dial unvisited peers
or refill an idle pool. A fresh child gets a fresh inner role TLS channel,
HELLO, receiver admission and hop-local lane ID. The Node-authenticated outer
multiplexing allocates only bounded pre-admission handshake lanes; it grants
no Endpoint admission or right to bypass an inner receiver. Changes to the
verified HELLO binding or State/duty invalidate reuse. Pool queues and children count against
the same whole-Node limits. Last-child cancellation does not erase another
child, but withdrawal/expiry joins all children before closing the Carrier.
Each frame checks both original Node duties against one fresh signed State observation. An Introduction Registry check keeps the State observations on both sides of that external operation.
The shared Carrier reserves 32 MiB for traffic without a verified paying role.
An ordinary lane transfers its own setup debit out of this reserve only after
local Admission at the receiver or forwarding from a verified parent at the
sender. The responsible role continues to charge its full frames under the
original grant and exact refill rules. Restricted bootstrap, failed opens and
unassigned frames keep consuming the Carrier reserve. These independent
charges let successive authorized segments reuse an established Carrier.
This is finite reuse of useful-work setup, with no reserved Service Connection.
The pool and its session borrowers share one physical close operation and retain
its original result; concurrent withdrawal joins that same close.
An in-flight dial occupies the same finite pool bound as a retained Carrier.
One opening or retirement operation may own a directed pair; a caller for the
same key waits with its own cancellation context, while unrelated ready keys
may acquire and release. A changed binding waits for that pair operation, then
revalidates before replacing its prior incarnation. The dial and State revalidation run outside the pool mutex. A changed binding,
withdrawal, failed revalidation, or late result closes the unpublishable
Carrier; Close waits for owned in-flight dials before its retained close result.
The outer HELLO lifetime is bounded by the current signed profile and receiving
State/duty bounds, independently of the first child's ten-second handshake.
The initial HELLO/ACCEPT exchange and sending a new OPEN use a separate
at-most-ten-second I/O deadline within the current authority. An ordinary
OPEN declares its maximum child lifetime within the parent; the receiver
independently limits pending TLS, HELLO and admission to ten seconds. Only the
actual receiving admission may extend that child's I/O beyond the pending
interval: class 2 for forwarding, or class 1 for a single Issuer, Authorization or
resolution Control exchange. Each remains bounded by its own lease. The receipt is matched
to the exact inner TLS object, HELLO and exporter before the outer child accepts
that lifetime.
HELLO alone cannot extend a child. Restricted issuer-bootstrap OPEN and its
entire child remain limited to ten seconds.

For a single effect on paired Source and Responder legs, Prefix can check
both retained legs and any exact JOIN recipient against one fresh Network
observation. Both legs must share the original observation operation and
State witness. Each leg retains its own caller, deadline and local retirement
checks. A separate effect or a later I/O boundary obtains a fresh observation.
Forwarding selects its next hop from the same observation that verifies the
parent HELLO, then rechecks current authority at the Carrier pool boundary.

A role writer that exhausts its child's outbound credit waits for the actual
peer CREDIT within its current write deadline. It holds no shared Carrier
writer while waiting. Each emitted BYTES frame fits both the available credit
and the 16 KiB frame bound; consumption is never refunded after a failed
physical write. Incoming credit, a changed deadline and child close wake that
lane's waiter. Temporary backpressure alone does not retire a live channel.

A child's changed write deadline updates only that child's active physical
frame. The receiving Node outer writer also observes each queued frame's live
deadline and changes while a sibling remains active. Expiry removes unemitted
work under the same lock that selects physical output, then returns timeout
without changing the sibling's physical deadline. The writer rechecks the live
deadline after obtaining serialization; canceled work cannot emit later or
retain caller-owned frame memory. Queued deadline resets remain bounded by
the child's current admission and parent authority; a terminal CLOSE retains
its own fixed cleanup deadline. Original outer-Carrier retirement seals writer
admission and removes unemitted queued frames before physical interruption.
Their caller receives refusal; they cannot invent a physical cleanup failure.
An already selected writer still joins with its original result. Once
physical output starts, a failed frame still retires the Carrier, including a
partially emitted CREDIT. Incoming child CLOSE can retire its state while a payload
writer is blocked. A terminal CLOSE has its own one-second cleanup write
bound after payload expiry; it grants no further payload credit or authority.
Failure of a partially written physical frame invalidates the Carrier framing
boundary and joins its children; ordinary child expiry does not itself close
a healthy shared Carrier. If the lower authenticated parent has already sent
CLOSE(0), an upper CLOSE that never began physical output is discharged by
joined parent retirement. The retained lower framing's monotonic payload-attempt
count must remain unchanged across the complete encoded write, with no active
lower writer at either observation. Independently successful CREDIT does not
count as payload output, but any failed physical write, including CREDIT,
permanently vetoes this clean witness. This evidence spans nested TLS records; zero
returned bytes or EOF alone is insufficient. Preserve the parent's cause and
any retirement failure. Peer refusal, raw EOF and any started physical frame
remain failures.

For a joined stream, a late CREDIT may become unnecessary after the exact outer
lane receives CLOSE(0). Discard only an unemitted CREDIT: the outer lane's
monotonic physical-attempt count must be unchanged across the entire encoded
write. An already counted outer write may finish between observations; the
final observation requires no active writer, no parent failure and no earlier
failed physical write. A concurrent local close may appear only after this
attempted CREDIT itself returned EOF from the already authenticated CLOSE(0);
the caller checks that exact result. A local close before the attempt returns
its own closure error and cannot become peer success. Keep the reader and its bounded reservation alive to consume
already accepted inner records and validate their terminal. Raw EOF, refusal,
partial output and missing inner completion cannot become document success.
For a wholly unemitted local JOIN CLOSE, the outer-lane cleanup witness counts all non-CREDIT physical attempts across the entire encoded write. A concurrent CREDIT may exist at the initial observation, but the final observation requires no active write, an unchanged count, actual CLOSE(0), no local close or parent failure, and no earlier failed physical write of any kind. Only then may joined parent retirement discharge that CLOSE. Refusal, partial output and failed CREDIT remain failures; cleanup grants no payload success.
A registered Publisher may maintain one Introduction prefix and one data-role
prefix as finite publication readiness. These count as publication background
work; no unvisited Service is kept ready by an idle User. Publication refresh
may renew this readiness; an idle User's expired prefix never self-refills. One
private refresh lifecycle owns its single scheduler, coalesced wake-up and
joined stop result. Repeated Descriptor acknowledgements or wake-ups cannot
create another scheduler or move the original refresh and expiry bounds; stop
prevents any subsequent network attempt. Separately, one private Introduction
lifecycle owns the exact live prefix, its in-progress
opening and joined retirement. Registration and refresh use its read-only exact
handle; cancellation or retirement invalidates that handle before cleanup, so
a late opening or registration cannot attach to a replacement. This lifecycle
does not close or recreate the sibling Source or Responder owners.
The Responder has its own exact-handle lifecycle with the same isolation: a
failed or cancelled opening cannot publish a usable prefix or close the sibling
Introduction or borrowed Source. Publisher JOIN retains an acquisition for the
exact admitted Responder handle and Source issuer until joined transport cleanup.

A forwarding-channel admission reserves its own aggregate byte/time budget
and permits at most 256 simultaneous work lanes and two reserved control lanes
within that reserve. Each
child has its own next-recipient admission. An additional child cannot multiply
its parent's allowance.

While a selected child waits for downstream HELLO/ACCEPT, its BYTES, CREDIT,
EOF and CLOSE stay in the parent's existing bounded queue accounting. The
reader may serve lane-zero control and another eligible child; no unaccounted
asynchronous forwarding queue exists. CLOSE cancels and joins that pending
child only before releasing its lane reservation.

Under [ADR-0141](../adr/0141-carry-forward-paid-bytes.md), the complete later ADMIT must leave a positive
parent balance of at most 32 MiB. A successful refill adds 32 MiB to it. It never changes the peer, purpose, context, child
allocation or original terminal deadline.

An already selected forwarding EOF uses the same control classification at
physical output as at frame scheduling. Peer/local retirement joins that exact
directional terminal under the earlier original bound and one-second cleanup
ceiling; it cannot expire a nested TLS writer as if the EOF were payload and
poison a live sibling's parent. A decoded peer CLOSE before physical start
still refuses a new EOF. Raw EOF, refusal, stalled output and late physical
write failures keep their original outcomes; no new lane, bytes or retry is
admitted by cleanup.

## Bounded lane framing

Every TLS channel terminating at an Ardents role carries the same lane grammar.
Header: ASCII `ARDP`[4], generation u16=3, kind u8, flags u8=0,
lane u32, body-length u32, followed by exactly body-length bytes.
All integers are unsigned big-endian; there is no varint, optional field,
compression, trailing data or extension negotiation. Header length is 16.
Reject an unsupported generation/kind/flags/length before allocation.

Lane zero carries the one HELLO and initial admission handshake. Under
[ADR-0141](../adr/0141-carry-forward-paid-bytes.md), an admitted forwarding parent can receive class-2 replenishment on lane zero.
[ADR-0135](../adr/0135-continue-byte-transfers-across-admitted-connections.md) also permits
the holder of an active dedicated JOIN to replenish its own channel on lane zero. Endpoint-initiated
child lanes use monotonically increasing odd IDs; role-initiated lanes use
even IDs only for already authorized publication delivery. IDs are local to
one TLS channel and never reused there. Exhaustion closes the channel. No lane
ID or nonce is copied into a different hop's identifier namespace.

| Kind | Body and valid use |
|---|---|
| 1 HELLO | Network[32], State-generation[32], State-digest[32], profile-digest[32], recipient-Node[32], recipient-duty-generation u64, purpose u8, fresh channel-nonce[32], absolute-deadline u64. Exactly 209 bytes; lane zero, once after TLS. |
| 2 ADMIT | class u8, token[354]. Exactly 355 bytes; lane zero once for initial admission. A later class-2 ADMIT on lane zero replenishes the original admitted forwarding parent or the requesting side of a paired JOIN. Other purposes and child lanes reject it. |
| 3 BOOTSTRAP | operation u8: public evidence=1 or restricted Admission bootstrap=2 (Issuer or Authorization). Exactly one byte; lane zero only, under the finite bootstrap contract. |
| 4 OPEN | next-Node[32], next-duty-generation u64, next-purpose u8, deadline u64. Exactly 49 bytes on an Endpoint-role channel. On an authenticated Node Carrier append mandatory restriction u8 (0=no additional restriction, 1=restricted Admission bootstrap only), exactly 50 bytes. The authenticated channel state fixes the grammar; fresh child after the corresponding parent admission or bounded Node allocation below. |
| 5 ACCEPT | status u8 (0 accepted, 1 unavailable, 2 exhausted, 3 stale/incompatible, 4 withdrawn), credit u32. Exactly 5 bytes; credit zero on refusal. No detailed path-conflict oracle. |
| 6 BYTES | 1 through 16,384 bytes on an accepted lane. An activated dedicated JOIN lane 1 permits up to 65,536 bytes. Both require current credit and parent budgets. A pending OPEN permits at most 4,096 total bytes of the next TLS handshake under the separately reserved handshake allowance. Until the terminal role these bytes are opaque to the forwarding role. |
| 7 CREDIT | u32 additional byte credit, from 1 through 65,536, only for a live accepted lane. Reject overflow or credit above its fixed receive-window maximum. |
| 8 EOF | Empty body; closes only the sender's lane direction after preceding BYTES. |
| 9 CLOSE | One terminal status byte using ACCEPT's classes plus cancelled=5 and timeout=6; closes the lane and all its descendants. No child creation afterward. |
| 10 OPERATION | For Authorization use the Permission envelope below. Otherwise terminal-operation u8, request-nonce[32], payload. Total body exactly 4,096 or 16,384 bytes as selected below. Allowed only at the exact current recipient role; private payload sizes are fixed as below. |
| 11 RESULT | For Authorization use the Permission envelope below. Otherwise matching request-nonce[32], status u8, result-length u32, result bytes and zero padding to the operation's fixed bound. |
| 12 KEEPALIVE | Empty body, lane zero; answered once with the same kind only on a role-designated initiator/responder direction to prevent echo loops. |
| 13 FORWARDING_CREDIT | Exactly u32 = 1,572,864. On lane zero the holder offers and the receiver echoes it after each reserves its receiving memory, before initial paid Forwarding ADMIT. On an eligible child of that admitted parent it raises one direction's window from 64 KiB once after that child claims the original reservation. Other roles and Node Carrier lanes refuse it. Under the isolated S profile only, kind 13 is confined to that eligible child grant and lane-zero paid exchange uses kind 17. |
| 17 PARENT_WINDOW | Exactly u32 = 1,572,864, big-endian bytes `00 18 00 00`, lane zero only. Under S only, it replaces lane-zero kind 13 for the paid Forwarding parent exchange and is the Node Carrier edition exchange before the first OPEN. Serving A rejects it. |

Purposes are issuer=1, Name=2, reachability=3, Introduction registration=4,
Introduction submission=5, data join=6, forwarding=7 and Permission authorization=8. Unknown purposes
are rejected. For generation 3, the following is the normative purpose-to-duty
assignment table. It checks only that a recipient assignment is eligible for a
purpose; it is additional to the Role-Domain/known-family and role-transition
rules, the exact accepted profile/Node Record/duty/digest match, admission and
every resource budget. A matching subrole never independently authorizes an
arbitrary route.

| Purpose | Permitted recipient assignment |
|---|---|
| issuer | Rendezvous / issuance |
| Permission authorization | Rendezvous / Authorization, only the unique recipient in the current delegated profile |
| Name | Rendezvous / resolution |
| reachability | Rendezvous / resolution |
| Introduction registration | Introduction / Introduction delivery |
| Introduction submission | Introduction / Introduction delivery |
| data join | Rendezvous / data join |
| forwarding | one of Initiator, Responder or Introduction / endpoint adjacency or interior forwarding |

The table interprets the signed Role-Domain and subrole fields.
Purpose 8 is valid only on the inner role channel for the exact
Authorization duty. The hourly profile retains its original assignments. The HELLO is itself protected by the recipient TLS channel.
It binds the full channel to current verified public facts; it contains no
Name, Target, Persona, permission ID or Isolation Context identifier.
Before ADMIT/BOOTSTRAP, a role channel permits HELLO and termination.
Ordinary paid Forwarding also requires its lane-zero reservation exchange.
Authenticated outer Node Carriers have the separate bounded handshake state
below. Node identity cannot satisfy an Endpoint's ADMIT.

OPEN and the bounded initial TLS handshake may be sent in one flight; they do
not wait for an extra OPEN acknowledgement. The forwarding role validates the
parent authority, next recipient and handshake reservation before dialing or
forwarding those bytes. The next Node can process its authenticated Carrier
binding and the incoming TLS handshake in one flight. This is bounded handshake
forwarding, not TLS early Application Data. It is needed by the latency model.

On a successor Node Carrier, mutual TLS verifies both exact current Node keys
and their State-authorized duties. The dialer sends HELLO on lane zero with
purpose=forwarding, the receiving Node/duty and the exact current State/profile
binding; the receiver verifies every field before ACCEPT. This outer
`HELLO=forwarding` is its own Carrier state, not a lookup of the inner OPEN's
recipient assignment: it may establish a bounded Carrier to an Issuer, Authorization or
Introduction duty even though those duties are not forwarding destinations.
It authorizes only bounded creation of inner channels. This HELLO and the
TLS-authenticated public peer identities replace the old LegBinding record;
no generation-2 LegBinding bytes or Endpoint context label cross this Carrier.
The receiver cannot substitute a peer or return a different profile in ACCEPT.

[ADR-0082](../adr/0082-bind-bootstrap-restriction-to-node-child.md) amends the
outer OPEN with a mandatory child-local restriction byte. An honest forwarding
Node derives it from the actual incoming channel reservation. Restricted
Bootstrap sets 1 and ordinary admission sets 0. Value 0 grants nothing at
the recipient. Bind a restricted child before TLS allocation. Only the
exact Bootstrap forwarding path and its Issuer destination are eligible,
plus the one pinned Authorization destination under ADR-0140 for a
delegated profile. A restricted child refuses private ADMIT even with a
valid token. Every further child retains the restriction. The Endpoint's
49-byte role OPEN cannot supply, remove or replace it. No frame or successful
issuance relabels an existing child; private work uses fresh children after real
admission at every required hop. Mixed restricted/ordinary children share the
same exact Node Carrier pool without sharing authority.

The former 49-byte Node-outer OPEN is explicitly retired, not decoded as an
implicit zero. Old and revised Node peers fail closed before child effects;
there is no fallback or changed generation 2 meaning. Adoption of this amendment
requires the exact revised artifact and fresh signed profile/duty bindings,
quiescence and preserved floors under the existing migration contract. Prior
receipts do not qualify the amended bytes. The Endpoint-role OPEN remains 49
bytes and rejects an injected restriction byte.

Only this authenticated outer channel may use OPEN to allocate an inner TLS
handshake lane without an Endpoint token on the outer channel. Such an OPEN
must name the receiving Node itself, its exact duty and a purpose permitted by
the assignment table. A different Node, duty or digest is unavailable before
dial, reuse of a ready Carrier or forwarding any bytes. It never authorizes
that receiver to dial another Node. The fresh inner role TLS HELLO must name
the same receiving Node/duty and the exact purpose assigned by that OPEN; a
mismatch is unavailable before admission or bytes. The Name row does not make
Names available: terminal Name handling remains reserved and refuses this
generation's requests as specified below.
Its nonce/IDs are local; its initial bytes use the same 4,096-byte handshake
allowance and whole-Node caps, with a deadline no later than ten seconds or
the earlier parent/authority deadline. HELLO, OPEN and initial handshake bytes
may be pipelined after mutual TLS; all receiver checks still precede effects.
Under the isolated S profile only, a lane-zero kind 17 offer and
matching echo complete after ACCEPT before the first OPEN; OPEN and initial
handshake bytes may pipeline only after that echo. See
[the isolated S amendment](#isolated-s-route-and-admission-amendment).
A fresh inner role channel must independently pass HELLO and ADMIT or bounded
BOOTSTRAP before it receives further credit or authorizes any forwarding.

An Endpoint has no Node client certificate. Its server-authenticated direct
channel is accepted only by the endpoint-adjacent duty; non-adjacent public
listeners require the authenticated Node Carrier above. Inner Endpoint TLS
arrives inside an authorized Carrier child. On an admitted inner forwarding
channel, OPEN names the actual next eligible Node and opens or reuses that
Node's Carrier. The authenticated channel state fixes which OPEN semantics
apply; there is no peer-supplied switch. Do not reuse a generation-2 session
or automatically fall back to it.

A forwarding role opens only the exact next public Node/purpose allowed by
the profile. The next authenticated Node Carrier provides a bounded incoming
lane for a fresh Endpoint-to-role TLS handshake. It supplies no origin field.
The recipient enforces handshake and pre-admission budgets before allowing
another hop. The same code owns User and Publisher forwarding; purpose never
enables arbitrary Internet dialing.

Use TLS exporter label `EXPORTER-ardents-channel-v3` and
SHA-256(exact HELLO body) as exporter context, returning 32 bytes.
Admission and local lane state retain this binding. Do not publish it, put it
in a token challenge, or compare exporters across roles.

### Permission exchange

After restricted Bootstrap or paid Control admission, the Authorization
role handles one exchange on lane zero. The [role codec](../../internal/domain/route/role/permission_exchange.go)
uses a big-endian u16 length, the exact body and zero padding. OPERATION
is 4,096 bytes including a 286-byte proof bound to the current TLS exporter.
RESULT is 16,384 bytes including a 208-byte activation receipt or a
237-byte short Permission. Reject any other length or nonzero padding.
Admission verifies the request and owns the decision and retained result.
Both peers finish the exchange with a TLS write half-close and require
peer EOF. A new exchange requires a fresh role channel.

## Flow control and scheduling

Each ordinary lane starts with 64 KiB receive credit. Each end of a paid
Forwarding parent reserves 1.5 MiB before advertising readiness. The
holder waits for the matching reply before presenting Stock. Both offer
frames charge the original admission, and both sides recheck authority
around the exchange. The receiving reservation exchange is bounded by the
original deadline and ten seconds from the offer. Bootstrap retains its
original exchange and cannot reserve this paid window.

A paid parent's child to a Forwarding or data JOIN role can borrow this
reservation and advertise the larger window on its own lane. Siblings
retain the base window while another child holds the reservation. The extra
credit becomes usable at physical output of the child grant. The parent
retains the allocation through joined close. A retired child with a remaining
reader keeps the reservation until its readable bytes are consumed. A joined
handler with no remaining consumer discards unread bytes and returns the
window once any physical frame read into that allocation has joined.
An eligible child that opened with the base window can claim the same
reservation on read after the previous child returns it. The new borrower's buffered bytes move into that
allocation in order. The existing child grant still passes the original
output checks.
A dedicated JOIN lane uses its authenticated directional offers of 768, 704,
256, 128 or 64 KiB. Each holder picks the largest offer that fits its original
framing budget with the existing JOIN staging and reserves it before advertising.
The choice leaves queue space for a maximum JOIN frame and one maximum
enclosing frame on each of its two Forwarding levels.
CREDIT is granted only after bytes leave that queue for the actual consumer.
Prefix queues total at most 4 MiB; complete Node queues remain within the
admission owner's 64 MiB ceiling.
Consumption accumulates a CREDIT batch until at least 32 KiB have been
consumed. A Forwarding or data JOIN child borrowing the expanded receive
reservation batches 64 KiB outside protected nested JOIN accounting.
Protected nested JOIN keeps its 32 KiB cadence. For the 64 KiB batch,
any pending grant is eligible immediately when the advertised remainder
cannot hold a maximum BYTES body and the input direction remains open.
Each frame returns at most 64 KiB.
The consuming read can return already admitted bytes while the lane's writer
returns the grant. At most one grant per lane leaves the pending counter at a time. The peer retains the
unspent part of its original window while the batch accumulates, so batching
needs no timer or background reader. Consumed and queued-but-unemitted credit
cannot authorize additional incoming bytes. The grant becomes usable only
when its frame enters physical output. Pending handshake bytes grant no extra
credit. Retirement discards unused batches and joins any selected writer.
A slow lane cannot block reading another lane's bounded control/termination.
Funded Forwarding and JOIN lanes reuse the vacated slots in their original
receive allocation. Refilling a partially consumed window leaves unread bytes
in place and preserves their stream order across the end of the allocation.
The physical reader borrows contiguous free space in this allocation after
decoding a BYTES header. The span becomes readable only after the entire body
arrives and passes the existing checks and debit. A body that crosses the
allocation boundary uses bounded staging. A forwarded lane retains the
allocation until its readable bytes and any physical read into that allocation
have joined, including when a closed lane's late body is discarded.

The inner TLS consumer uses one bounded 16 KiB ciphertext input buffer without
background reads or timed accumulation. Retained TLS 1.3 writes split plaintext
so that each encrypted record, including its header and authentication overhead,
fits one 16 KiB BYTES body. The original Lane projects its fixed framing overhead
through the enclosing TLS/Carrier chain, so this bound includes lower nested
headers rather than restarting at each layer. This projection grants no live
credit or authority and performs no observation or I/O. Lane writes also apply
this capacity before framing opaque relay bytes; they do not depend on an inner
TLS writer at the forwarding peer to account for the enclosing headers.
The serving forwarding relay sizes each source read to the destination lane's
projected frame capacity and forwards a short read immediately.
The relay reads into the outgoing frame's body area. The destination lane
fills its header in that buffer and retains it through the physical write.
If available credit splits the read, the next header reuses space from bytes
whose write has returned. The scheduling and debit rules apply to every frame.
For the isolated ADR-0143 profile only, [the Forwarder](successor-route-join.md#isolated-forwarding-boundaries)
keeps the verified BYTES boundaries of the data JOIN and its enclosing
Forwarding leg and waits for whole-body CREDIT before taking a turn.
Complete concurrent writes remain serialized. These mechanisms preserve stream
bytes, original deadlines and physical retirement;
they add no lane credit, authority cache or alternative authentication profile.
QUIC adapters attach the current local monotonic clock to the same absolute
deadline before native conversion, so clock corrections since dependency
startup cannot shift that physical timeout. Zero still clears the deadline.

Schedule one at-most-16-KiB frame per ready lane in round-robin order. Reserve
a separate 16 KiB/channel control queue. Give a newly available control frame
first service, then one already queued data frame before another control frame,
with control-rate admission to prevent priority flooding or data starvation.
The same lock reserves queue capacity and selects the output turn. Preparation
holds that queue charge while it encodes the frame and observes fresh original
authority. Only prepared frames enter the round-robin and control scheduling
order. A frame selected after intervening output keeps its place while it
reobserves original authority. That check completes before any debit or
physical write. The selected writer checks original retirement, deadlines,
credit and allowance at admission, then owns the entire physical write
including its nested TLS and lower Lane output. While the selected BYTES frame
installs its deadline, the channel holds its wire charge outside the cumulative
usage that a replenishment observes. If the deadline gate refuses the frame
before the first physical Write on a live lane, the hold returns to its original
account and the lane keeps its send credit. A replenishment still accounts for
the hold against usable capacity. Once the gate admits the write, a partial or
failed write retains the frame's full charge and payload credit debit.
An authenticated terminal that becomes ready while another control is already
physically active may take the next service before queued data so the active
frame cannot strand teardown. That terminal consumes the one priority turn:
one queued data frame precedes every further terminal or control frame. This is
scheduling only and changes neither wire kind nor control/data accounting.
The receiving-duty governor reserves that 16 KiB for each admitted channel
inside its existing 64 MiB total before admitting data. Forward and reverse
control frames share this reservation, including their complete headers;
data cannot borrow it. Another channel must fit its control reservation
before admission. Retirement releases it with the owning channel, and late
reverse-writer completion cannot release another lane's capacity. Coalesce already
available bytes for at most 1 ms, never wait to manufacture traffic.
A peer exceeding credit, frame bounds or the channel's ownership closes that
channel; accepted Service bytes are never silently dropped.

The forwarding and Source owners debit initial HELLO/ADMIT/ACCEPT and every
complete ARDP input/output frame, including control, from the channel byte
allowance. A replenishment ADMIT is first debited from the old
remaining reserve; only a verified, durably spent class-2 token with the
required host reservation then adds exactly 32 MiB to that reserve.
A semantic refusal after receipt or failed attempted output does not refund a
debit. Carrier/TLS and whole-interface costs additionally belong to the
complete hosting and qualification accounting.

A child cannot extend its parent's deadline or byte reserve. Child cancellation
joins its reader/writer/next-Carrier cleanup. EOF preserves the reverse
direction; terminal CLOSE prevents more data and joins both directions.
No parser error can create a child, perform a dial or consume an unlimited
signature-verification budget. Retry cleanup does not erase a prior failure.

## Complete connection sequence

1. A trusted local owner authorizes the job; the selected worker is confined
   before it receives an attachment or remote Application effect.
2. Endpoint obtains current public facts and finite token stock through the
   bootstrap/issuance contract. Retire bootstrap channels and establish genuinely
   admitted channels with fresh children before private use.
3. Parse the authorized Target Link and verify its Network binding locally.
   Verify a fresh/scoped Descriptor through a confidential terminal lane.
   Canonical Name resolution is a later composition with a real authenticated
   Namespace producer; the closed job returns unavailable for Name input before
   any network effect. It does not use an alpha alias or simulated close proof.
4. In parallel, open fresh terminal channels for data Rendezvous and
   Introduction submission over the context-owned prefix. After durably marking
   their independent tokens and reserving the join locally, send the one JOIN
   and one capsule concurrently. Do not wait for a Rendezvous acknowledgement
   before capsule delivery. Each receiving role validates its own admission
   before effects; a refusal cancels the complete bounded attempt. A malicious
   Rendezvous could withhold despite an acknowledgement, so no security claim
   treats that acknowledgement as authority to create Publisher work.
5. The Introduction role forwards the recipient-confidential capsule through
   the Publisher's registered Introduction channel. It never sees the data
   join secret, chosen Rendezvous, handshake binding or Publisher origin.
6. Publisher validates the capsule, current publication and independently
   verified Rendezvous eligibility, then opens the data leg through its
   separate Responder-domain prefix. The same token rules apply.
7. Rendezvous pairs exactly two matching live joins. Each endpoint then
   authenticates the existing end-to-end Service TLS and Connection binding.
   Only now may the Application exchange its request/response. Completion also
   includes the retained directional Terminal receipt and peer confirmation;
   they cannot be excluded from the useful-response clock.
8. Completion, cancellation, withdrawal, expiry or failure follows one joined
   terminal lifecycle. Bounded Connection recovery may acquire a fresh
   Attachment; it cannot repeat the Application request or switch generation.

## Terminal payloads and private reachability

A private operation's fixed size counts its complete OPERATION body:
operation byte, request nonce, canonical payload and zero padding. The 16-byte
lane header and TLS records are additional accounted bytes. Descriptor requests
are exactly 4,096 bytes by this rule.
Their replies are exactly 16,384 bytes including the RESULT fields.
The selected closed Descriptor proof must fit that bound; reject an
oversize result rather than return an incomplete proof or direct URL.
Retain current proof, Target, currentness, conflict-floor and cache validators.
Success, absent, stale and refused responses use the same public size.
The Name purpose is reserved and refused in this closed generation until a
separately accepted canonical Namespace composition supplies its authority.
It cannot redirect to a Target Link, local alias or an unprotected resolver.

A successor Descriptor retains the existing exact Target/Instance/Credential
and publication-generation proofs. Add revision ordering within the same
publication generation: a larger valid revision replaces the current one,
a same-revision conflict persists as unavailable, and a lower revision cannot
return. A refresh cannot bypass the existing no-overlap Instance-generation
rule. Store and local cache keep both the publication and revision floors.
Ordinary reachability publication and lookup use the one State-selected
resolution duty; that duty learns the queried Target but not Endpoint origin. Its replacement reachability fields are:
revision u64, Introduction-Node[32], slot[32], recipient-HPKE-key[32],
not-before u64, not-after u64 and Instance Ed25519 signature[64].
Sign the domain `ardents-private-reachability-v3\0` plus Network[32],
profile-digest[32], SHA-256(existing public publication proof) and those fields
in order excluding the signature. It has no data Rendezvous or reusable join.
Revision strictly increases within an Instance; retain its conflict floor.

The maintained v3 Descriptor envelope is version u16=3, Network[32], Target[32],
Authority[32], Publication-digest[32], profile-digest[32], the revision/recipient/
validity fields above, publication-length u16, exact Publication bytes, then
Instance-signature[64]. Integers are big-endian; no trailing bytes are accepted.
The Publication digest must equal SHA-256 of those complete Publication bytes.
The private verifier requires the current expected profile as well as Target
and Network. Lookup and publication OPERATIONs are carried on lane zero inside
their dedicated, already admitted terminal TLS channel; the receiving purpose
and exact body decoder remain mandatory after generic frame validation.
Outside the [Permission exchange](#permission-exchange), terminal
operation IDs are issue=1, Descriptor lookup=2, register=3,
submit capsule=4, join=5, publish Descriptor=6 and withdraw slot=7. No other
operation is accepted. One operation uses one admitted terminal channel;
publication registration alone keeps its bounded delivery channel open.
Issuance carries exactly the permission/request encoding in the admission
owner, padded to 16,384 bytes; bootstrap permits at most two such batches for
one permission, within its aggregate limit. Descriptor lookup carries Target[32]
and zero padding to its fixed request size. Publish carries u16 descriptor
length, the exact signed successor Descriptor and zeros to 16,384 bytes; the
existing reachability Store verifies authority and durable conflict floors
before returning success. Private control recipients never accept an unchecked
storage callback. A complete Descriptor is at most 15,000 bytes before padding.

Register carries slot[32], revision u64 and expiry u64, padded to 4,096 bytes.
A class-3 admission creates one random vacant slot bound to that exact terminal
TLS channel. It does not prove Service Authority: the independently signed
Descriptor supplies that authority to readers. A duplicate slot is refused.
A refresh always creates a new random slot and recipient key, then publishes
a strictly higher Descriptor revision before reporting readiness. Losing the
registration channel closes its delivery state; reconnect cannot reclaim it.
Withdraw carries slot[32] and revision u64 on its owning registration channel.
Delivery is an even recipient-initiated child carrying exactly one fixed-size
capsule. Bound its acknowledgement and lifetime by the original registration;
no application payload or remote-selected callback address is accepted.
Within that already admitted registration, Introduction sends one OPERATION
on a fresh strictly increasing even lane ID, Publisher returns exactly one
RESULT on that ID, and Introduction terminates the child with CLOSE carrying
the same outcome. This does not send OPEN or create a new next-hop authority.
The OPERATION request nonce is freshly generated for this registration channel;
the submitter's nonce is used only for its own RESULT. The sealed capsule,
including its separate delivery nonce, is unchanged. Lane allocation and frame
emission share one writer so concurrent submissions cannot reorder IDs.
At most 16 deliveries, including those waiting for that writer, may be pending.
Reserve each operation, fixed RESULT and CLOSE against the original class-3
byte allowance before dispatch; retain owning-withdrawal capacity separately.
Missing or invalid acknowledgement makes that delivery unavailable; if an
expired or failed write cannot complete the child protocol, retire its
registration channel without allowing slot reclamation.

Submit carries the following outer capsule, padded to 4,096 bytes; join carries
the JOIN body below, padded to 4,096 bytes. All ordinary operation outcomes have
16,384-byte RESULT plaintexts. Parse the selected operation's exact inner length
and zero padding; no request may concatenate a second operation. A payload
length prefix, where needed, is u16 and part of that operation's fixed envelope.
Thus payload plus padding has 4,063 or 16,351 bytes; never add another fixed-size
block after the operation/nonce. RESULT's 16,384-byte bound includes its nonce,
status and length fields. The complete Descriptor ceiling above fits both.
The OPERATION request-nonce is channel-local and never copied to the next hop.

The outer Introduction payload is slot[32], revision u64, expiry u64,
delivery-nonce[32], HPKE encapsulation[32], ciphertext-length u16 and
ciphertext. The complete capsule is carried inside the fixed 4,096-byte operation payload.
HPKE associated data is the generation/profile domain plus that header before
encapsulation. The recipient-only plaintext is Network[32], Target[32],
publication-digest[32], revision u64, Rendezvous-Node[32],
Rendezvous-duty-generation u64, join-secret[32], handshake-context[32],
profile-digest[32], Connection-nonce[32], Attachment-generation u64 and
deadline u64, initiator-binding[32], WorkSafetyNotAfter u64,
WorkSafetyMaximum u64 and NoNewRecoveryAfter u64. Connection-nonce is fresh CSPRNG material for the logical
Connection and is carried only inside this capsule/Service encryption.
The canonical plaintext is exactly 344 bytes and the selected AEAD ciphertext
is exactly 360 bytes, including its tag. The complete outer capsule is 474
bytes; its 4,096-byte OPERATION therefore has 3,589 zero padding bytes after
the operation byte, channel request nonce and capsule. HPKE info is the exact
ASCII domain `ardents-introduction-capsule-v3\0` followed by profile-digest[32].
Associated data is that complete info followed by the exact 80-byte outer
header (slot, revision, expiry, delivery nonce), excluding encapsulation. The
recipient-only deadline equals the outer expiry and cannot exceed the signed
registration or Work Safety deadline. The sender selects one absolute setup
deadline no later than thirty seconds from sealing preparation and clamps it
to the original caller, registration, Work Safety and recovery bounds.
Receiving owners enforce the same thirty-second ceiling; no hop renews it.
The channel request nonce is independent
of the capsule delivery nonce; changing either does not alter the other's
identifier namespace. These fixed bytes have no legacy format fallback.
Handshake-context is independent fresh 32-byte CSPRNG material per Attachment;
no stable logical Connection label reaches Rendezvous. No candidate-provided
IP is honored.

Rendezvous JOIN carries join-secret[32], side u8 (User=1, Publisher=2),
handshake-context[32], deadline u64, credit version u8 (2) and receive-credit
offer u32 (65,536, 131,072, 262,144, 720,896 or 786,432), followed by zero padding. The endpoint
reserves the largest supported offer its original framing budget can hold.
Both independently authenticated
terminal lanes must match the secret/context/profile and opposite side.
At most two joins exist; third or duplicate-side joins are refused and do not
replace an accepted side. Expire unpaired state no later than 30 seconds from
its original reservation.
The secret is 256 random bits. Each recipient independently generates its
admission nonce; the join secret is never an issuer input or a hop label.


### Rendezvous JOIN data-lane transition

[ADR-0083](../adr/0083-activate-joined-rendezvous-data-lane.md) selects the following
transition for the closed candidate. Each side opens its own fresh role TLS to
the State-selected Rendezvous through its Source or Responder prefix. Lane 0
carries existing HELLO, class-2 ADMIT and ACCEPT with the channel-local nonce
and TLS exporter binding. Admission alone enables no Service data.

On this dedicated one-JOIN channel, the Endpoint allocates local odd lane 1
and sends exactly one OPERATION with operation=5, a fresh request nonce and the
canonical JOIN body/padding above. It sends no OPEN. Other child IDs and a
second JOIN on the channel refuse. Rendezvous retains at most two live sides
with matching secret, handshake context and profile and opposite side values.
Duplicate/third sides or context mismatch refuse without replacing a retained
side. Unpaired state expires at the earlier original JOIN deadline or thirty
seconds from reservation, as amended by
[ADR-0121](../adr/0121-bound-installed-connection-setup.md).

Only after pairing may Rendezvous emit the fixed 16,384-byte RESULT on local
lane 1. It carries that channel's matching request nonce[32], status u8,
credit version u8 (2), send-credit u32, echoed local receive-credit u32 and zero
padding. The send grant is the other side's receive offer. Refusal has the same
fixed size, zero credits and activates nothing. An incompatible version or
an echo differing from the original offer refuses before payload. The
pairing owner maps local lanes; it never copies operation nonces or lane IDs
between the two TLS channels.

A verified accepted RESULT activates lane 1 with the exact paired credit
in each direction, within the original parent reserve. The holder reserves
both the advertised receive storage and 128 KiB of frame and TLS staging
memory before sending its offer. One retained TLS batch writer and the
original frame reader can use that reserve until joined cleanup. The
receiving relay reserves two maximum-size frames per side before spend.
The writer additionally charges the encoded frame to its existing output
queue before encoding and charges the actual frame to the live byte allowance.
Carry Service TLS
ciphertext exclusively in existing BYTES/CREDIT/EOF/CLOSE frames on this lane;
return credit only after bounded queue consumption. No raw Service bytes are
written directly on role TLS. JOIN bounds setup; paired data keeps its original
HELLO/class-2 lifetime and byte reserve, already bounded by parent, State, duty
and Work Safety. Pairing never extends a lease or truncates a permitted data
workload to the capsule's thirty-second setup ceiling.

Accepted JOIN receive bytes remain readable before a subsequent transport EOF,
within their original bounded reservation and lifetime. Without a verified inner
CLOSE, draining those bytes still ends with an unexpected-closure error; transport
EOF alone does not establish successful JOIN or Service completion. Cancellation,
expiry, or consumption releases the retained bytes through joined cleanup.
EOF closes one direction. CLOSE retires the lane and joins both directions and
their readers/writers. Count JOIN, RESULT, frame headers, data, credit and terminal
traffic against paid admission and aggregate bounds. A holder may send one
in-flight class-2 ADMIT on lane zero while its own side is active. Charge all
of ADMIT to the old allowance, keep the current receive credit and absolute
deadline, and add 32 MiB to that side’s positive remainder (at most 32 MiB) only after
durable spend and any additional capacity required by the [configured provider quota](../adr/0138-make-relay-provider-quotas-optional.md). Charge the serialized lane-zero
ACCEPT on that same side to the new allowance. Traffic charged concurrently
survives the transition. An ambiguous exchange retires that channel. Reserve
before allocation or effects; exhaustion refuses. Source JOIN and Introduction
submission run concurrently after their independent tokens are available and
durably marked. Source does not await JOIN acknowledgement before delivering
the capsule. Publisher independently validates the capsule and opens its
Responder prefix before JOIN. Existing end-to-end Service authentication must
complete before Application data is exposed.
An Endpoint Connection admits each initial or recovery JOIN through one exact
Source acquisition. Its recipient check, HELLO presentation and final stream
transfer all refer to that acquisition; Source replacement or job loss refuses
a late completion rather than rebinding it. Failed completion joins any returned
stream and releases only the acquisition. Successful completion transfers both
the joined stream and acquisition to the Service transport until its joined
close. This changes no JOIN bytes, secrets, authority or recovery state, and the
Publisher continues to use its separately owned Responder prefix through an
exact lifecycle handle; retirement or replacement refuses a late JOIN instead
of rebinding it.
Introduction keys and slots live for 600 seconds, with refresh at 300 seconds.
The predecessor accepts already bounded capsules for at most 60 seconds after
a replacement, never past its original signed expiry. Each delivery nonce has
a replay entry until that expiry plus 60 seconds. Reject replay, wrong
publication/revision, malformed capsule or invalid role before Publisher dial.
Recovery after that overlap resolves the original Target and advances to the
current Introduction recipient only when its Descriptor is a monotonic revision
under the Connection's unchanged Publication and profile.

The current Service Connection wire records, ordered offsets, EOF,
acknowledgement and bounded continuity remain authoritative. The successor
changes only its context construction and Attachment composition. The Initiator
retains its local Isolation Context and destination authorization locally.
Compute initiator-binding as SHA-256(domain `ardents-initiator-binding-v3\0`,
fresh secret salt[32], existing local ConnectionContext[32]). The salt never
leaves that Endpoint. This per-Connection opaque commitment is not an identity
or authority granted by the Publisher; it prevents publishing a local context
identifier and binds recovery to the original local authorization.

Compute the shared immutable logical context as SHA-256 of the concatenation
of domain `ardents-service-context-v3\0`, Network[32], Target[32],
Instance-public-key[32], Instance-generation u64, publication-digest[32],
profile-digest[32], Connection-nonce[32], initiator-binding[32], and the three
u64 Work Safety bounds in the order above. Both endpoints obtain the Instance
and publication fields from independently verified publication facts. The
Publisher checks the capsule's Network/Target/publication and bounds against
those facts and its own live authorization before accepting; requester fields
cannot extend any local or public authority. Refuse incompatible bounds rather
than silently calculating a different context. Keep the complete accepted tuple
unchanged across recovery. A later capsule must match it and pass retained
continuity authentication; the nonce alone never locates authorized work.

For generation 3, coalesce initial Service authentication and continuity into
one authenticated request/response flight: after Service TLS, the client sends
InstanceChallenge followed by its initial Continuity; the Publisher verifies
the exact challenge/context and Continuity, then returns InstanceProof followed
by its Continuity. Client verifies both before exposing Application bytes.
The Publisher also enables Application work only after its receiving checks;
no early Application Data is introduced. Retain every existing signature, MAC,
role, offset, exporter and nonce check. The Connection owner returns an opaque
verified initial-state result to its stream lifecycle, never a caller-provided
established flag. The protected Endpoint calls the coalesced
`NewAuthenticatedStream`; the older sequential `NewStream` remains a shared
initializer but has no independent non-test production caller in this tree.
This generation-3 schedule changes no record encoding or cryptographic
primitive. The model's one Service-authentication RTT includes
this initial Continuity exchange. Later recovery keeps its retained continuity
authentication and original authority.

Separately compute the fresh Attachment context as SHA-256(domain
`ardents-attachment-context-v3\0`, logical-context[32],
SHA-256(capsule plaintext)[32], Attachment-generation u64). Use that context
for this Attachment's TLS exporter. Retain the logical context at the Service
Connection Interface and bind its authentication to the fresh exporter
commitment. The first accepted Attachment establishes the existing continuity
secret; later Attachment exporters cannot replace that secret or its original
work-safety authority. Recovery must authenticate under the retained continuity
contract before committing a replacement. Hashing a new join secret into the
immutable logical context would break recovery and is explicitly forbidden.
No Target or recovery secret is exposed in Carrier TLS metadata.

## State, diagnostics and failure

Persist only current owners' authority/conflict/withdrawal floors and the
necessary admission/replay journals. Keep channel keys, prefix contexts,
unused tokens, join secrets and Application contents volatile.
Introduction recipient keys do not derive from the Instance signing key.
A restart cannot resurrect a prior Connection or an expired publication.

Ordinary logs contain operation class, typed terminal reason and aggregate
counts only: no Name, Target, peer path, permission/token/nonce, capsule,
source address or unique Connection label. Keep local diagnostic counters
in memory for 24 hours, then discard; persistent floor/journal data has its
explicit purpose/expiry. Do not export it as telemetry or crash attachments.

The admission, publication and [qualification](../development/privacy-qualification.md)
owners supply exact lifetime and resource ceilings. A valid peer that withholds
work can force finite unavailability. No timeout detects all traffic-analysis
attacks, authorizes weaker protection or supplies a new endpoint identity.

The forwarding Node owns its retained Carrier readers through the same joined
lifecycle as accepted handlers. Cancellation interrupts outgoing reads, writes
and pending HELLOs before waiting for that tree. Only completed joining releases
the receiving spend root; a bounded Drain timeout reports failure while the
terminal owner retains the root. Physical-close and invalidation failures are
retained through repeated Drain. Closing a descriptor alone is not evidence
that its reader or final registry cleanup has completed.

Before an accepted outer Carrier enters framing, Receiver owns the physical
result of installing its deadlines. Joined Close retains that result alongside
any independent socket-close failure. Ordinary request refusals stay local to
their connection.

## Isolated S Route and Admission amendment

Route and Admission implement the ADR-0143 S edition together in the
development tree. Service ALPN is unchanged. The serving predecessor
remains pinned separately until adoption.

- Inner data JOIN TLS pins exactly `ardents-route-v3-data-join-3` before HELLO,
  presentation or spend on that side. The holder client offers only that
  single protocol; the Rendezvous server requires a client offer list of
  exactly that one protocol. Missing, empty, old, ordinary, mixed or
  incompatible selections are refused before role HELLO, token presentation
  or receiver spend. A later version-3 RESULT cannot protect bytes already
  spent. There is no downgrade or fallback to `-2`.
- The paid Forwarding parent replaces lane-zero kind 13 with kind 17 carrying
  exactly big-endian u32 `1,572,864`. Each side reserves its paid receive
  window before offering or echoing; the holder requires the matching echo
  before presenting Stock; the receiver checks the exchange before its
  `Admit` spend. Kind 13 remains valid only for an eligible child grant on a
  non-zero lane. Wrong kind, value, lane, role, direction or order is refused
  before effect and without spend. A direct restricted Bootstrap keeps HELLO
  plus its one-byte BOOTSTRAP exchange, receives no paid window or kind 17,
  and a BOOTSTRAP after a paid window exchange is refused.
- Every fresh Node Carrier, including Bootstrap, completes mutual TLS, outer
  HELLO and successful ACCEPT, then the dialer sends lane-zero kind 17 and the
  receiver echoes the same value before any OPEN. On this Carrier kind 17
  checks only the edition and grants zero credit. An early OPEN is refused
  before child allocation. Only after the echo may OPEN carry the bounded
  initial handshake in the same flight. Both sides charge the two 20-byte
  frames (40 bytes) to the Carrier setup reserve; that charge remains after
  ordinary `Admit`. Both waits use the existing original setup deadlines and
  stay within the two additional round trips of ADR-0121; no new deadline is
  invented and the HELLO deadline is restored afterward. Missing, wrong,
  reordered or unexpected forms are refused in both directions.
- Pool reuse is limited to the checked directed pair whose current original
  peer, duty, profile, selected Carrier and Epoch activation all match and
  whose current authority revalidates. Ordinary and restricted children may
  share that pool inside S without sharing Admission authority. On an
  authenticated Node Carrier only the 50-byte Node OPEN envelope is accepted;
  Endpoint-role OPEN stays exactly 49 bytes and rejects an injected
  restriction byte. The forwarding owner derives the last Node byte from the
  actual admission: 0 grants nothing, while 1 binds before TLS allocation and
  propagates only along the restricted path to the current Issuer or the
  pinned Authorization duty of the delegated profile. There is no private
  ADMIT, no relabel after issuance and no derived absence of the byte. A wrong
  Node, duty, digest, purpose or restricted destination is refused before
  dial, reuse of a ready Carrier or forwarding any bytes.
- the paid Control purposes are Issuer (1), reachability
  (3, covering Descriptor lookup and publish), Introduction submission (5)
  and Permission authorization (8). Each paid one-operation child limits
  each direction over the whole exchange to at most 32,768 ciphertext bytes
  and at most 64 Interior BYTES of at most 16,278 B each, including TLS
  handshake, admission, operation, reply, alerts and shutdown. CREDIT never
  resets either lifetime total. The originating output lane and the receiving
  input lane enforce the same count before output or received processing;
  an excess is refused before emission and retires the receiving session
  without spending further credit. Registration (4), JOIN, Forwarding and
  restricted Bootstrap retain their own bounds. Restricted Bootstrap is
  exempt on restricted Node Carrier children and on dedicated Bootstrap role
  sessions for both peers (`RestrictBootstrap`), including the ordinary
  Forwarding envelope price. A relay leg for an ordinary paid child keeps
  one-to-one opaque Interior bodies within 16,278 B; ordinary Forwarding and
  data JOIN keep 16,316 B and 16,278 B. The channel cases are
  `TestJoinLimitPaidOperationPurposes`,
  `TestJoinLimitPaidOperationWriterBoundaries`,
  `TestJoinLimitPaidOperationFragmentBoundaries`,
  `TestJoinLimitPaidOperationInputBoundaries` and
  `TestJoinLimitForwardingBoundaries` in `paid_operation_limits_test.go`
  and `join_relay_test.go`.
