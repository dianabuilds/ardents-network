# Private Target reachability

Status: **current generation-3 private Descriptor and receiving-Store contract
under ADR-0081; installed qualification remains pending.** Node Resolution
calls `Store.PublishPrivate` and `LookupPrivate` on the selected protected
Route. ADR-0091 retired the unwired generation-2 OHTTP Relay/Gateway/Client
adapter. ADR-0117 makes the private stored-record envelope and root v3:
older bytes refuse the whole root without decoding or mutation. The short
generation-2 note below records provenance without defining a second live
lookup route. ADR-0036 and ADR-0037
record its accepted origin.

The current [protected protocol](protected-route-protocol.md#terminal-payloads-and-private-reachability)
preserves proof/currentness and conflict floors with a generation-3 private
Descriptor. The retired generation-2 evidence below does not define the
current transport or exposed join fields.

## New-domain composition and ownership

The isolated new composition uses `internal/successor/publication` for public
Credential/Publication verification and `internal/successor/reachability` for
Descriptor verification, receiving Store and separate context-private lookup
History. Route `selection` derives the sole eligible resolution duty from the
current authenticated Network observation. Prefix and Receiver own the fresh
purpose-3 role channel and its physical termination; Admission retains Control
presentation/spend, and Hosting retains the physical reservation. The exact
imports and real callers are registered in the
[package map](../development/package-map.md).

`ardents-next admission holder` carries externally supplied untrusted public
signed input with `descriptor-publish` and an independently selected Target
with `descriptor-lookup`. The receiving `route receive` composition opens its
own `descriptor_root`, independent of Network, receiving-spend and Hosting
roots. Store acknowledgement follows record and directory synchronization.
Lookup History completion follows physical channel join under the original
Source opening; original caller, retained duty and signed Descriptor expiry
are checked again before the proof is returned. History stores monotonic facts,
never proof bytes, and survives worker loss until its exact context retires.

Source's `DescriptorAcknowledgedFailure` retains the original failure after
decoding a matching successful publish RESULT on that authenticated exchange.
It preserves every final-currentness, role/lower termination and physical Close
cause, including the Prefix checks that follow the joined exchange and the
Source handle's own final original-source check. Each failure of that
operation carries the mark once; a later cause stays beside it. This diagnostic
fact grants neither joined cleanup nor current authority or Publisher readiness.
The private response-termination responsibility remains inside Prefix; lookup,
refusal and a RESULT that was never decoded do not create an acknowledged
publish result.

Proof verification, conflict rules, History and the Prefix exchange are
portable. Store lease and durable publication use explicit Unix-family
(shared `linux || darwin` flock) and Windows adapters; unsupported native
targets refuse before filesystem effects. The
current receiving command composition requires its native Linux owners. This
boundary establishes neither installed Windows support nor a live Publisher,
registered slot, qualified Execution Job or Instance-authenticated Connection.
It connects only new owners and does not adopt predecessor runtime roots.
The Endpoint producer/readiness and Connection obligations described below
remain distinct; signed-input Store acceptance cannot stand in for them.

### Stopped installed Store inspection

`OpenStoreInspection` is a separate Linux root observation for an exact
numeric Node principal and network. Its original read-only exclusive lease,
root/record/marker/lock/file and ancestor custody remain retained through every
reader and physical Close. It authenticates complete stored signed floors without
exporting proofs or changing bytes. Missing or uncertain staging refuses; no
creation, stage repair/promotion, prune or synchronization occurs. A failed
original identity/access/byte observation remains failed even if paths are
restored. Close seals new checks, joins original readers and releases the lease
last. Copies share the retained result.

Installation consumes only Check/Close while independently proving complete
predecessor retirement and fresh Release/native admission. No runtime Store,
lookup currentness, Node duty, Store ACK or replacement permission follows from
this read-only history. The live receiving owner and stopped inspector share
closed floor decoding and physical readback as source, never a live owner/lease.

## Private Descriptor recipient

The generation-3 codec binds the complete existing Publication to the current
State profile digest, a positive revision, one Introduction Node, random slot,
independent recipient HPKE public key and a whole-second validity interval of
at most 600 seconds within the Credential. Its Instance signature is the exact
transcript in the [protected protocol](protected-route-protocol.md#terminal-payloads-and-private-reachability).
The proof contains no data Rendezvous, reusable join or origin address.
`VerifyPrivate` requires the independently selected Target, Network and current
profile; the legacy `Verify` cannot accept this format without those checks.

The State-selected resolution Node receives publication and lookup through a
State-authorized Node Carrier and a fresh confidential terminal role channel.
It requires an actual class-1 admission before one operation, verifies the
Introduction assignment against current State, and invokes the real Store.
Every RESULT occupies 16,384 bytes. Descriptor commit does not prove that its
claimed slot is registered or that a Publisher is ready; registration,
publication acknowledgement and readiness must still be joined by the owning
Endpoint lifecycle.

The Endpoint Administration context owns a separate Introduction-domain Entry/
Interior prefix alongside its Source prefix. Its real issuer client supplies
class-2 forwarding tokens and the class-3 registration token; neither the worker
nor the Introduction Node selects these recipients. Registration owns a fresh
random slot, explicit revision and bounded expiry. WITHDRAW joins the terminal
result and channel cleanup; context loss cancels and joins registration, pending
withdrawal and both prefixes. A failed exact issuance batch remains retryable
without new blinding or allocation; a foreign pending batch cannot be replaced.
The same context now consumes the accepted non-exporting Instance binding and
real REGISTER receipt to commit the existing public Publication proof. Its
Instance root creates an independent volatile X25519 recipient only after the
Instance is durably consumed. Revisions strictly increase in that live Instance;
a restart cannot revive its signer or reset the floor into another live key.
The context signs the exact private Descriptor and sends it through its Source
prefix with real Control issuance and journal admission. The resolution Node
commits its actual Store before acknowledgement. An exact retry retains the
same signed bytes and key; explicit replacement uses a new registration,
recipient and higher revision within the same Publication generation.
Registration completion erases its recipient and joins that erasure on Close.
Context loss additionally withdraws its local Publication and Instance after
joining work. Cleanup ownership precedes a cancellable publication handover;
failed withdrawal retains the binding and original error and closes admission.
Another context cannot take over the selected Instance.
The context schedules refresh from the original registration creation time,
retains a fresh slot/key and strictly higher revision, and switches accepting
readiness only after the exact Descriptor receives a verified acknowledgement.
While publication waits on the network, the context reserves its Instance
without holding the Endpoint publication mutex. Legacy publication operations
cannot take that reservation. The prior published registration remains usable
until that switch, bounded by its original signed expiry. Publication commits
the switch under the exact replacement registration's retirement and withdrawal
barrier. If that registration ends first, including before its first Receipt,
Publication joins its cleanup and rechecks the prior live pair and shared
authority. A clean join and successful recheck preserve the prior cutoff.
Cancellation of the individual Refresh is reported to its caller. The
Publisher uses its own lifetime to recheck the retained pair after the join.
The replacement revision stays spent and no further REGISTER is attempted.
Failed physical cleanup or loss of shared Publication authority stops the Publisher.
The scheduler's Refresh has no explicit caller: the failure that stopped the
Publisher, or that made the scheduler stop it, is retained for the terminal
Close result beside independent cleanup failures. A stop by another owner
keeps the cancellation it caused out of that result.
The registration retains the time of its first verified publication acknowledgement;
an exact retry cannot replace this local transition receipt. The switch shortens
its remaining acceptance to at most 60 seconds; an exact retry cannot extend
the cutoff. A live Connection recovery resolves the same Target again and can
replace only its retained Introduction recipient with a monotonic revision
bound to the same Publication and profile; this changes no logical Connection
authority or work deadline. Unacknowledged replacements cannot accept capsules. Withdrawal and
context loss cancel and join the scheduler, registrations and recipient erasure.

These paths have real Node-network coverage on both Carriers, including old
capsule delivery while a replacement acknowledgement is delayed and refusal of
a new capsule until that acknowledgement. Accelerated scheduling does not prove
elapsed 300-second refresh or 60-second overlap trials. The complete installed
command/readiness transaction and system qualification remain required;
Descriptor acknowledgement alone is not Service Connection readiness.

The Endpoint text context can fetch a Descriptor through its retained admitted
source prefix. It derives the sole resolution recipient from live State, obtains
a real receiver-bound Control token through the issuer, records its attempt in
the context's journal and uses a fresh terminal TLS channel. The returned proof
is checked against the independently selected Target, Network and current
profile. Cancellation joins the operation before context shutdown completes.
Before returning a proof, the live context retains its publication generation,
publication digest, terminal Credential expiry, Descriptor revision and exact
Descriptor hash. It rejects lower generations/revisions and retains separate
publication and revision conflicts. A higher revision can repair only a revision
conflict; a new generation must not overlap any observed conflicting Credential.
The context stores at most 128 Target floors, without eviction or shared private
history. A full context refuses a new Target before issuance or admission;
existing Targets may still advance. Worker loss retains the floors; context
retirement clears them. Expiry never revives a predecessor. No Descriptor bytes
are cached for offline use, and these volatile context facts do not replace the
Store's durable floors or prove restart/migration qualification. The complete
command's protected read remains required; a lookup is not completed Connection
admission. The lookup-only network tests use explicit Publication and
Introduction-slot fixtures.
`PublishPrivate` and `LookupPrivate` retain the existing publication-generation,
no-overlap and same-generation Publication-conflict rules. Within one exact
Publication a higher revision replaces the current revision, including when its
expiry is shorter; a differing proof at the same revision persists as
unavailable. Only a strictly higher revision can repair that revision conflict.
For conflicting Publications at one generation, the Store retains the complete
signed Descriptor whose Credential has the latest observed `NotAfter`, together
with the terminal publication-conflict flag. Further valid conflicts can extend
this expiry floor even after lookup becomes unavailable; a shorter conflict
cannot reduce it. Reopening reconstructs the same signed floor, and a higher
generation must start at or after that expiry. This preserves the existing
current v3 record format; previously discarded observations cannot be reconstructed from
an older root and still require explicit adoption evidence.
Expired records retain their floors, never exposing a predecessor. The Store
retains at most 128 Targets, refuses additional Targets before writing, and
continues to permit updates of existing Targets without evicting their floors.

Private stored records use version 3 with separate publication/revision
conflict flags. Any other envelope version is never adopted or decoded: it
refuses the whole root with a format error (ADR-0117). Before acknowledgement,
the Store syncs the record and containing directory. Initialization also
syncs directory links and creates the marker only after the records directory
is durable. A marked root with missing records, or an unmarked root with
retained records, refuses reopening. A marker left empty or partial by an
interrupted first initialization is refused by every opening and is never
completed in place, whether or not the root holds records: the first
initialization starts over on a new vacant root. Any failed record persistence makes the
current owner unavailable until closed and reopened; it retains its exclusive
lease in the meantime. Both live opening paths validate the retained floors
and sync the original records directory under their exclusive lease before
returning a Store. This confirms an earlier rename before an exact replay can
return `AlreadyCurrent`. Bounded stage repair also syncs that directory under
its lease when staging is already absent, so a retry confirms the original
unlink before State can remove the producer. Durability is bounded by the
filesystem's sync guarantees.
If restoring retained records fails during `OpenStore`, the returned error
includes both the restore failure and any failure to release the exclusive
lease. No Store handle is returned on that path.
Normal Store Close serializes through physical lease release and retains its
first release result for every repeated or concurrent caller. Accepted durable
floors and conflicts remain unchanged by closure.

The receiving Store retains its original root and records directory handles,
marker and lock identities, committed record identities and exact bytes, plus
the original native directory-sync descriptor. Initialization, restoration and
publication use the retained directory handles. `Store.Check` independently
reobserves native custody; definite loss, replacement, changed record bytes or
uncertain persistence permanently denies that original owner. Restoring paths
cannot revive it. Only a fresh explicit `OpenStore` after physical closure may
validate the retained records as an independent owner; this grants no rollback,
floor reset, automatic adoption or stalled-filesystem qualification.

Publication retains one original operation and serializes complete transitions
through a publication gate, separately from its short state mutex. Foreign
current-duty/profile/caller/Introduction checks occur outside Store state and
native custody mutexes, before effects and after actual persistence. Each
transition uses the latest retained floor after acquiring the publication gate.
An authority refusal after commit keeps that floor and forbids an accepting ACK.
`Check` observes custody without calling foreign policy, so it may be consumed
by the original role's guard without observer recursion. A supplied observation
must not invoke another publication or wait for Store Close.

`Store.Deny` stops new borrows synchronously and retains original caller denial
separately from the first actual native owner failure. A real in-flight write,
sync or custody failure cannot be hidden by an earlier caller retirement notice.
The native failure is latched before releasing its physical gate and remains
available independently of request errors and the first release result.
`Store.OperationalFailure` reads that original retained native cause without I/O,
borrow or proof authority, including after joined Close. Node consumes it after
physical Store join so a late native failure cannot disappear behind caller
denial or a successful lease release.
Invalid proof, conflict, capacity, missing Target and a refused request
do not retire a healthy Store. `Close` denies new work, joins original publish,
lookup and custody observers (including publication waiters), then closes native
custody and releases the lease exactly once. It retains the first physical
release result separately from the operational cause; Node owns its original
operational outcome. No state mutex is held across foreign I/O, callbacks or
join. Receiver checks the real Store before operation/result/ACK handoff; this
is Store availability, not Publisher readiness or Instance authentication.


## Recipient-only capsule composition

The reader context now consumes its actual lookup and retained conflict floors
to prepare a capsule for one current qualified job. It selects the data-join
duty from authenticated State through its admitted Source prefix; neither the
Descriptor nor Application supplies a Rendezvous address. The selected Node,
key and known family must differ from the local adjacent peers, resolution,
Introduction and issuer duties. Join secret,
handshake context and delivery nonce are independently generated. The selected
HPKE suite seals the exact fixed plaintext, and its hash supplies the existing
Attachment exporter context.

Before any Publisher dial, the Administration context checks its channel-owned
registration, current private Descriptor and Publication, and opens the capsule
through the Instance's current non-exporting recipient. It independently checks
Target, publication, revision, profile, data-join duty, local job and Work Safety
bounds before constructing the same logical Service context. It rechecks caller,
job and the original capsule expiry after binding, before accepting the nonce.
Reader preparation inherits the job lifetime, interrupts its network flights on
retirement, and joins caller cancellation before handing over capsule bytes.
Opening attempts are limited to four in any second; accepted delivery nonces remain until the
original registration expiry plus 60 seconds, bounded to 2,640 entries per
context. Worker loss does not erase those entries; context retirement does.
The Source submits the capsule over a fresh class-1 Introduction Control channel.
Introduction generates a channel-local request nonce and sends the unchanged
sealed capsule through the Publisher's actual class-3 registration. That owner
bounds queued and active deliveries to 16, limits starts to four per second,
and reserves operation/RESULT/CLOSE plus withdrawal against the registration's
original allowance. The receiver currently implements 8 MiB; the
[admission contract](private-admission.md#resource-classes-and-admission)
retains 1 MiB and records the unresolved discrepancy. This composition is not
evidence that the larger allowance was accepted.
Publisher acknowledges after independent capsule acceptance and joins the
terminal child CLOSE before handing over the binding. Both Endpoint exchanges
are job-scoped operations that context retirement joins; failed Source cleanup
is retained and disables new local admission.

Withdrawal disables the receiving slot and closes its completion signal; it
retains the inactive entry to prevent slot reuse. That entry includes the
registration request, rate and byte accounting, and the closed connection
object. Expired entries are reaped when a later registration is reserved, or
released when the receiver itself is discarded. Withdrawal alone is therefore
not a claim of immediate metadata or connection-object erasure. Receiver-state
observations must include these inactive entries as well as pending deliveries.
The fixed format, network submission/delivery and this composition are tested
with real issuer tokens, both Carriers, Instance HPKE and Service TLS. Data
JOIN and the complete installed command
remain required integration. Delivery acknowledgement is not a joined
Attachment or Service readiness.

## Retired generation-2 Store evidence

[ADR-0036](https://github.com/dianabuilds/ardents-network/blob/c58268d72f1eaeae173144e76d32d50986de2a77/docs/archive/adr/0036-target-private-reachability-v1.md) and
[ADR-0037](https://github.com/dianabuilds/ardents-network/blob/c58268d72f1eaeae173144e76d32d50986de2a77/docs/archive/adr/0037-private-reachability-entry-carrier.md) record the
former OHTTP lookup and Descriptor authority. [ADR-0091](https://github.com/dianabuilds/ardents-network/blob/c58268d72f1eaeae173144e76d32d50986de2a77/docs/archive/adr/0091-retire-uncomposed-legacy-artifacts.md)
retired its unwired Client/Relay/Gateway adapter and GatewayProfile codec.
The former Endpoint-to-Initiator-to-Gateway operation is not a maintained C0
lookup route; its detailed implementation remains in Git history.

ADR-0105 retired the uncalled legacy `Issue`, `Store.Publish`, and
`Store.Lookup` generation-2 writers; [ADR-0109](https://github.com/dianabuilds/ardents-network/blob/c58268d72f1eaeae173144e76d32d50986de2a77/docs/archive/adr/0109-refuse-legacy-reachability-records.md)
(F-32) then deleted the retained v1/v2 decoder and the legacy branches of the
floor comparison. Under ADR-0117, a root holding an old envelope refuses
to open as a whole with a format error; the historical bytes
stay on disk untouched and unread, and a fresh Target requires a new root.
Consistent with the no-backward-compatibility policy, no adoption or
migration path exists, and neither historical bytes authorize a second
runtime version. The historical finding text remains in the
[architecture finding](https://github.com/dianabuilds/ardents-network/blob/c58268d72f1eaeae173144e76d32d50986de2a77/docs/archive/development/repository-reconstruction-findings.md#f-32-legacy-descriptor-issuance-and-persisted-decoding-have-different-fates).

## Non-claims

This is not Namespace resolution, DNS, a public directory, an ordinary
descriptor server, a Publisher-origin hiding guarantee against colluding Node
operators, protection against timing/volume correlation, or a guarantee that
the resolved Service stays available. It does not add browser isolation,
content safety, application authorization, replication, offline delivery, or
generic Internet proxying.
