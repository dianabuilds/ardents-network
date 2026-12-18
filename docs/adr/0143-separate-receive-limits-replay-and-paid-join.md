---
status: proposed
date: 2026-12-18
---

# ADR-0143 — Separate receive limits, replay and paid JOIN

**Proposal for Product Owner decision.** No amendment is in force.
The [reviewed baseline](https://github.com/dianabuilds/ardents-network/issues/1069#issuecomment-7851414030)
is `c9fafff195af58ef2daffaf06844b462c022e78f` (A). Keep A in service.
This document proposes one incompatible closed edition (S). It authorizes
no implementation, migration, qualification or release.

## Choice

* **D3.** Select a 256 KiB receive base with optional expansion to 4 MiB,
  independently per direction. Use a **1 MiB** outstanding full-frame
  ceiling each way on JOIN, renew at half, subject to the holds below.
  Keep 16 KiB protected for paid control and 1.5 MiB of Forwarding memory
  separate. Reject the prototype's flat sum, 4 MiB horizon and 2 MiB trigger
  as guarantees. One maximum frame costs 65,552 bytes on each JOIN account.
  Smaller frames and nested prices remain distinct. These are proposed
  design bounds. Require proof of the packing and control budgets before
  freezing this edition.
* **D7.** Adopt the amendments below together only if independently reviewed
  and explicitly approved. Review the [edition changes](#proposed-amendments-and-compatibility-boundary)
  and [rejection criteria](#what-would-disprove-the-proposal) together.
  If the price of changing Forwarding, the closed
  cutover or the residual observability is unacceptable, keep A. The smaller
  memory commitment alone does not establish a speed improvement.

The minimum change for memory alone is the new Connection report with
the existing paid JOIN. That retains a second receive queue and continuing
consumption feedback. Removing that queue also requires a bound on paid
work independent of Application delivery. An unmetered pipe lets one
sender exhaust the opposite account. A receive-only offer ignores the
sender's concurrent obligations. Hence the two local offers and one
intersection at the existing pair owner.

From either Application through the existing local interface and worker,
one logical Connection owns the only replay copy and the retained receive
prefix. Its one Service TLS stream traverses the local JOIN through Entry
and Interior, Rendezvous, then the opposite Interior, Entry and JOIN to the
peer's Service reader and local consumer. Reverse the path for the other
direction. Carrier congestion control stays hop-local. Keep the ordered
stream, finite Forwarding queues and two synchronous Rendezvous pumps.
Remove the dedicated JOIN receive ring, its consumption CREDIT and the
discardable Connection read-ahead range. Add no socket, Application
message, second stream, autonomous traffic or relay replay log.

## Connection — one absolute end per direction

For a single authenticated logical direction use exclusive Application byte
offsets. At the receiver let `D` be bytes handed off, `R` the end retained
across replacement, `W` the reserved ring capacity, `B` the immutable
directional bound and `L` the last exposed receive limit. Maintain

```text
0 <= D <= R <= L <= min(B, D + W)
unread + promised fresh = (R - D) + (L - R) <= W
```

Compute by checked differences, clipping at B before addition. Refuse
overflow, exhaustion of an identity or a counter wrap. Comparison history
uses only consumed slots, evicted oldest first. Refuse gaps, unverifiable
overlap or differing bytes before any write. Matching overlap has no second
delivery. A complete authenticated DATA record must fit L and any known
final offset before its fresh suffix is copied directly into the ring and
R advances. A short read, staged body or pending local handoff changes
neither D nor the advertised end.

1. Endpoint Reader and Publisher reserve before the initial authentication
   flight. Transfer the claim once from Attachment to Stream. Start with
   zero DATA authority. After mutual authentication and installation each
   receiver sends `L = D + min(W, B-D)`, initially D=R=0. Both readers run
   independently of local writes and Application space. A full ring can
   still parse a bounded next record and reject excess before admission.
2. Use one ordinary protected ACK shape for both absolute positions. In the
   new Service envelope kind 5, encode exactly three big-endian u64 values
   `AttachmentGeneration, R, L` (24 bytes). Direction is the opposite of
   the authenticated writer role on this exact Connection. Keep Terminal
   receipt and confirmation forms at 17 bytes with markers 1 and 2 and
   their own checks. Neither carries a grant. Bind the initial and repeat
   reports to the current TLS transcript and generation. No delta, optional
   field or implicit initial window. The replacement installation ACK uses
   the new ordinary shape with R exactly as committed in Continuity.
3. On successful consumption advance D under the original handoff fences.
   On expansion acquire the extra claim and finish moving the ring first.
   Schedule the latest pair on **either** R or L progress, even for one
   byte, independently of reverse DATA, an ACK threshold or writer demand.
   Coalesce pending progress in one slot. Alternate ready control and DATA,
   preserving installation and terminal ordering. Publish exposure under
   the Stream lock at writer admission, retain it on ambiguous I/O. L never
   decreases. Suppress further growth once the final end is known. Recheck
   pending progress on completion. An unchanged report elicits no reply.
4. At the sender validate the whole pair before changing either ledger.
   Require the current binding, `R <= exposedEnd` (including a started writer),
   `R <= L <= B`, and `L-R <= 4 MiB`. Equal or wholly dominated valid pairs
   grant nothing. Reject crossed regressions, wrong generations and foreign
   records. A detached old actor can only complete its old work. Only R
   advances replay base. Only L authorizes new exposure. A Terminal receipt
   can acknowledge the exact retained final end under the existing rules.
5. Admit local writes within the original unsent and replay bounds. At
   physical selection split even a queued 48 KiB record to fit the positive
   remainder up to L, the retained send end and the record cap. Never wait
   for a whole Application write to fit. Record exposure before releasing
   the writer fence. No ACK frees its private snapshot. Clear it after I/O.

**Why another field?** At R=256 KiB with no reads, W=256 KiB allows zero
more bytes, W=4 MiB allows 3,840 KiB more. The same current ACK also fits
D=256 KiB with the small ring. Neither ACK nor TLS, JOIN or local replay
space distinguishes these cases. A single fixed small window advanced by
consumption alone could be safe, at the cost of coupling replay retirement
to local reads and losing independent growth. Even encoding a window size
once fails when D changes with R fixed. With S, reading 8,191 bytes from
the full small ring publishes (262144,270335) and enables exactly 8,191
more bytes. An ACK advancing R to 270335 then frees replay and grants zero
further bytes. Reversing the two sizes changes no rule.

### Proposed Endpoint commitment

The [Service owner](../technical/endpoint-service-runtime.md#publication-and-connection-lifecycle)
covers A's 256 KiB send, 256 KiB receive, two 4,144 KiB deferred allocations
and 256 KiB record reserve. An independently expanded sender can exploit
the full 4 MiB replay window. Reducing A by local policy would break that
promise. In S even the last byte of the largest legal record already has a
slot. Retain record scratch, prefetch and the one writer snapshot for
authenticated validation and concurrent ACK. No second payload range grows.

| Buffer commitments per Endpoint | A | Proposed S |
|---|---:|---:|
| Base per continuous Stream | 9,056 KiB | 768 KiB |
| 320 bases (same 64 outbound and 256 incoming ceilings) | 2,830 MiB | 240 MiB |
| Optional send / receive expansion partitions | 16 / 0 MiB | 16 / 16 MiB |
| Total maximum | 2,846 MiB | 272 MiB |

Keep the original base during growth. Charge a full extra 4 MiB per
expanded ring until retirement, even after copying. Each partition admits
four grants process-wide. Use the original rotation across Reader and
Publication owners, FIFO within an owner, independently for each partition.
Request receive growth on the first read from a full base, send growth
on replay pressure. Grant or enqueue atomically, recheck before handoff and
pass on unused or cancelled grants. Never wait for growth to process base
work. A fifth stream keeps both bases. Long holders can deny expansion
until retirement. No live window shrinks. This is arithmetic for continuous
streams, assuming the same record reserve still suffices. Include any fixed
qualification stream in the same bound by using the same limit rule and
its smaller record cap. Verify actual scratch and allocator costs separately.
Route, TLS internals, IPC, worker memory, garbage and RSS are outside this sum.

### Loss and completion

Retain D, R, comparison history, the unconsumed grant backing, send suffix,
final positions and the original claim. Seal old admission, interrupt and
join both record actors and every outstanding buffer user before reuse.
Authenticate the same Target, Instance, Publication, profile and logical
context on a fresh Attachment under the original recovery episode. Check
both directions before mutation, again at installation. Peer ReceiveNext
lies between local send base and exposed end. Peer SendBase <= R <= peer
SendEnd <= B. Any fixed peer final must equal its SendEnd, even if some
bytes were never confirmed. Do not require queued unsent bytes to fit L.

Commit both ledgers and generation together. Rewind exposure to the
authenticated peer ReceiveNext. Preserve Reader-first installation ACK and
Publisher confirmation before ordinary traffic. Reissue the backed absolute
end, at least the old L, with no double reservation. Gate the missing suffix
on this generation's report and fresh Route payment. Failed proposals cannot
advance the old base. No old grant, ACCEPT, timer or actor installs anything.
Keep the three-proposal, 15 s episode and all earlier bounds.

Terminal follows sent data. Check its exact end against R and the retained
final before changing either ledger. Receipt requires a current Terminal and
all preceding bytes retained. Confirm it separately. Expose EOF once only
after delivery through that end. Preserve the opposite half and outstanding
control tail. No transport EOF, local write, payment or timeout substitutes
for the authenticated outcome.

## JOIN — two funded directions on four local ledgers

For each local side, Endpoint and Rendezvous keep independent views of
**one** paid account, shared by ingress and egress. They never pool the
other side's right. For each direction start a fresh cumulative counter C
at zero on activation. Count **only** complete lane-1 BYTES frames toward
this counter, `f = 16 + n`, 1 <= n <= 65,536. Include all Service ciphertext,
even handshake, ACK, replacement and Terminal bytes. Every other frame
still costs its entire header and body on its own account outside C.
At Rendezvous charge the same validated frame once on ingress to one side
and once on egress to the other. Never charge a sum of both sides to one
token. Forwarding independently counts its own enclosing frames.

For each paid account at every decision maintain

```text
charged + selected but uncharged + outstanding promises + protected work
    <= installed allowance
```

Amounts are disjoint. Check and take all local holds together in fixed
JOIN → Interior → Entry order, or take none. Include both directions,
siblings, lower work in flight and grants queued for output. Each role
serializes its own accounting. No foreign lock across an observation, I/O,
funding or wait. A promise moves to selected and then to charged, never
subtracted twice. Physical admission exposes a grant. A proven unstarted
write returns its selection to its original promise or free balance. Never
roll back a started debit. Retain partial effects and retire on ambiguity.

| Owner | Before effect | Shortage and release |
|---|---|---|
| Source and Responder holders, separately | Hold **both** proposed ends locally, including the two original paid parents, before offer. Recheck full cost, actual credit and original authority on every output. Validate and debit complete input before delivery. | Keep old ends usable. Wait outside the physical writer. Retain incoming coverage through use or joined retirement. |
| Rendezvous, separately on each side | Before either success RESULT reserve both directions under the pair lock on both accounts. Match exact side, secret, context, edition and opposite role. Validate length, lane, state and remaining grant before body effect. Convert ingress and keep egress covered through the serialized write. | Publish only the intersection backed at all four views. Never block a pump holding a frame for a future purchase. Seal both sides on contradiction or failed output. |
| Each Interior and Entry holder and receiving Forwarder | Enforce the original joint channel balance on actual local ARDP input and output. Preserve memory CREDIT, child, queue and authority gates. The holder accounts for all possible inbound work before committing competing output. The Forwarder sees only its local lane and independently refuses excess. | Reserve concurrent demands against the same parent once. No sibling can consume assigned money or borrow a window twice. Retain capacity through physical join. |
| Admission and Hosting at each receiver | Verify the bound right, reserve required physical work and termination, spend durably, reobserve and install before success. | No refund. Only the original owner returns capacity under the existing proof and join rules. |

Holders keep the original 128 KiB frame/TLS staging plus charged headers
and output queue space. One verified input frame drains into Service while
the next waits under Forwarding backpressure. Rendezvous keeps two maximum
frames per side (131,104 bytes), one pump each way, no new data queue.
Keep the 4 MiB Prefix and 64 MiB Node ceilings, distinct control queues,
rate limits and round-robin turns. Refuse before the affected reservation
promise if they do not fit. A frame slot cannot hold an unconsumed
Application write. The Service reader drains independently through the
entire legal flight, including a fragmented last record.

### A price that survives fragmentation

Four MiB of ciphertext in one-byte bodies costs **68 MiB** at JOIN alone.
Even four MiB measured in complete frames cannot be copied as the parent
price. Two concurrent spenders can each pass a snapshot test and use the
same remainder. An unbounded number of short lower writes per record
invalidates a projection based on ideal packing.

Propose this additional restriction on [Forwarding](../technical/protected-route-protocol.md#flow-control-and-scheduling)
in both directions. Each sender writes one complete JOIN frame as one
bounded Route TLS write, split only at the projected maximum. A non-final
piece carries exactly 16,256 JOIN plaintext bytes. The resulting TLS
record occupies at most 16,278 bytes in the Interior body. With its
16-byte header the whole frame fits one lower TLS write of 16,294 bytes
and one Entry body of 16,316 bytes, below 16,384. Reserve frame space
at both levels before sending. Relay one authenticated opaque
BYTES body to one output body, without coalescing or splitting. Accumulate
short transport reads only to the known frame boundary in existing charged
staging. Wait for enough downstream credit **before** taking a writer.
Apply the same depth-specific caps at both ends, including Rendezvous.
This changes today's immediate short-read forwarding. Never parse Service
TLS, mark a path or depend on packet boundaries. Reject an unsupported
packing contract before opening paid work.

With the retained 22-byte Route TLS overhead, each piece adds 38 bytes
per enclosing level. For a frame f and projected plaintext cap P, the
two prices are `f + 38 ceil(f/P)` and `f + 76 ceil(f/P)`. Here P = 16,256
and all f >= 17, so the piece count is at most floor(f/17), even with
a one-byte final piece. For a future full-frame amount x reserve

| Account | Safe hold | For x = 1 MiB |
|---|---:|---:|
| JOIN | x | 1,048,576 B |
| Interior | ceil(55x/17) | 3,392,452 B |
| Entry | ceil(93x/17) | 5,736,328 B |

In particular 17 costs 17, 55 and 93. With five pieces 65,552 costs
65,552, 65,742 and 65,932. The conservative hold for two 4 MiB ends
is 45,890,622 B at Entry. Even 246,723 one-byte bodies each way cost
45,890,478 B there, beyond one 32 MiB right. Two proposed ends need
at most 11,472,656 B there before other work. H is the largest power
of two keeping both worst-case holds below the 16 MiB preparation
threshold. It leaves over 5 MiB at that threshold for other liabilities
on an otherwise idle parent. It does not guarantee an admission.

In particular three independent pairs sharing one fresh Entry account
would need 34,417,968 B for these holds alone, above 32 MiB. Refuse
the third before its promise. Holds cannot trigger an early refill.
Thus 2+1 and 4+1 on independent funded parents test the Endpoint
calculation. Requiring the same on one fresh shared parent would
**disprove this H**. Five pairs at 256 KiB each would instead hold
14,340,820 B there, at four times the update frequency again. Verify
the actual parent topology before choosing the larger horizon.

Use exact integer arithmetic. As lower charges
arrive, transfer them from the held envelope, retaining the unresolved
part through complete frame validation. Release only proven packing slack
after all associated lower debits are known. No partial input advances C.

These numbers cover BYTES only. Price each intervening control at its
own depth, including the CREDITs generated by those envelopes. For an
ordinary level with t newly covered body bytes per direction allow at
most `1 + ceil(t/32768)` new 20-byte CREDITs plus already selected work,
including a prior partial batch. Project those controls again into the
outer level before counting its returns. Reserve pending OPEN, handshake,
refill, offer, grant, renewal, EOF and CLOSE work separately, with their
actual allowed multiplicities and nesting. Keep at least the 16 KiB paid
control floor per account, increasing coverage when this sum requires it.
Queue space is separate. Count an outstanding parent window's possible
traffic once, including pre-existing in-flight frames. For unrelated
lanes cover even one-byte bodies (17 times outstanding body credit at
that level) or a tighter proved bound. Deny a competing promise first.
A parent that cannot bound an independent producer cannot offer S.
Require a complete worst-case control inventory and real queue proof
before adoption. The 1.5 MiB allocation alone proves neither.

For example, bounding body bytes conservatively by the prices above
gives 105 Interior returns per direction for H. Each can cost 58 at
Entry, whose own return count is then at most
`1 + ceil((5736328 + 105*58)/32768) = 177` per direction.
Even that conservative CREDIT provision alone is
`2*(105*58 + 177*20) = 19,260` Entry bytes. A blanket 16 KiB allowance
does not establish coverage. This is an upper budget, not an observed
debit. Keep the floor for other control and termination intact.

### Protected offers and progress

Use existing big-endian ARDP framing and local lane identities. On the
dedicated role TLS lane 1 replace the JOIN request's version and credit
tail with `3:u8, sendEnd:u64, receiveEnd:u64`, both initially H = 1,048,576.
Keep operation 5, fixed 4,096-byte body and zero padding. RESULT keeps its
16,384-byte body, local nonce and status, then version 3 and the two
accepted ends in that same local order, zero padded. Exact echo on success,
both zero on refusal. No payload before both sides are funded and paired
and the local success barrier passes. Failure after a prior valid ADMIT
does not undo it.

Hold initial memory, paid parent envelopes and control before presenting
the JOIN token. Verify the known initial denomination less all setup and
both H holds before receiving spend on each side. Recheck installed
balances before issuing the offer and both RESULTS. Refuse a shortfall
without a smaller implicit profile.

* Holder → Rendezvous kind 14, two u64 absolute offered ends in local order.
  Rendezvous → holder kind 15, one u64 absolute **send** grant. No CREDIT
  on this lane. No other use, flags, padding, extra bytes or direction.
  One pending maximum per component. A holder can receive through its own
  offered receive end. Rendezvous authorizes X to send only up to the
  minimum of X's send offer, Y's receive offer and both locally covered
  ends for X → Y. Reverse independently. Do not forward the other holder's
  message, nonce, balance or identifier.
* Each view checks the new end against its corresponding accounted position
  plus H and the applicable offer. For a sender this position includes
  frames entering output. For a receiver use only complete validated input.
  Exact repeats and dominated reports have no effect. Reject inconsistent
  vectors, wrong direction, arithmetic overflow, excess, unknown form and
  stale channel input. Ordered delivery on that side puts prior writes
  before their offer. Retired callbacks cannot reach the new channel.
* When remaining cover falls to H/2 or less, advance the offered end
  toward C+H after reserving it. Coalesce while blocked. The two components
  can advance separately. Recompute on either offer, actual charge,
  released hold or corresponding ACCEPT even with no new incoming BYTES.
  Rendezvous emits any resulting increase independently of its pumps.
  Never echo unchanged state. Do not issue an increase on a timer. Normal
  increases restore H. Allow smaller extensions only on actual blocked
  demand. Include the next offer, grant, demand and refusal in the hold
  before extending. Rate-limit duplicates and retain one pending request
  per direction. Never fund an unbounded sequence of control responses.
* Before a write choose at most `min(65536, grant-C-16)` ciphertext bytes
  if grant-C >= 17. Otherwise retain the pending write outside the role
  serializer. For example a remainder of 65,551 permits 65,535 body bytes.
  A grant with 16 bytes left cannot start a frame. A full 48 KiB DATA
  record can span several separately paid frames. Its partial arrival
  supplies no Connection ACK. A Connection limit alone promises storage,
  never a funded delivery of all possible encodings.

For example eight maximum frames advance C to 524,416. Both holders can
now offer 1,572,992 for this direction. If one is waiting for an Entry
ACCEPT, the old 1,048,576 end leaves 524,160 bytes usable. The matching
ACCEPT can complete that offer without another frame. A repeated grant
of 1,572,992 adds nothing. Half-window advance leaves several maximum
frames for feedback but cannot hide arbitrary latency. Compared with
the prototype, expect roughly four times as many threshold crossings.

**Funding.** Keep [ADR-0141](0141-carry-forward-paid-bytes.md) on each
original channel. Prepare on actual work at 16 MiB low water. Serialize
one lane-zero attempt per account, fund outer parents first, never wait
for an upper frame to release a lower control turn. Durably mark before
emitting the 371-byte ADMIT charged to the old account. At that position
require a positive remainder at most 32 MiB. Reserve the full increment
where configured, spend and add exactly 32 MiB once, at most 64 MiB.
Preserve intervening debits and holds. Charge the 21-byte ACCEPT once on
that same side. Only a matching live success installs the increment at
the holder. No effect on another account, lease, memory limit or ACK.
An exact sequenced renewal replay buys nothing. Ambiguous presentation,
missing required ACCEPT or unsolicited response retires the channel.

A definitive local shortage before presentation is retained without retry.
Use existing covered work and any smaller provably affordable extension.
Do not fail an idle direction merely for missing the preferred horizon.
To distinguish actual blocked demand from idle, allow empty lane-1 kind 16
from a sender with pending ciphertext and less than 17 bytes left.
The ordered ingress fixes C without a shared identifier. Rendezvous
regenerates the request after forwarding through C only if the opposite
receive offer binds. A crossing increase satisfies a stale request
without new work. If the sender's offer binds it must also wake its own
funding directly. On demand, recheck all limiting accounts,
join existing funding or send the affordable update. If even the next
frame and necessary controls cannot be covered and no funding remains,
return the original shortage locally and charged CLOSE(exhausted) to the
peer where possible. Rendezvous applies the same refusal if its own
account binds with no remaining authorized replenishment. Preserve the
coarse outcome without exposing the limiting role or granting free work.

## What makes progress possible

Assume fair execution, current authority, an admitted load with working
funding and eventual physical reads and writes within the original bounds.
Track the following schedules in each direction and with roles exchanged.

| Stop | Enabled transition or defined outcome |
|---|---|
| Both Applications stop reading and both writers have queued DATA | Drain through L into the retained rings. Readers continue parsing reports and terminals. Select no DATA ticket beyond L. Both writers may remain backpressured. One local read alone enables a standalone report, a split DATA write and a new ACK. No waiting for the second Application. |
| Both JOIN grants run out mid-Service write | The blocked Service writer holds no Route turn. Already started frames have paid outputs through both sides. Both pumps drain to active readers. Threshold offers or the bounded demand use role control, outside Service and C. A partially read Service record waits for its suffix while the underlying role reader processes control. |
| Both directions, parents and sides need money, rings full | No rights are inferred from space. The original funding workers run independently of Application reads and Service writes. Reserved lower control permits Entry, then Interior, then each JOIN ADMIT/ACCEPT. Each success wakes that ledger. With no new DATA, the last required success admits the retained offer and grant. The blocked Service write resumes. A full ring still needs actual consumption for fresh exposure. |
| Only one account refills, or an offer races debit | Missing coverage keeps its old end. A sibling cannot use held funds. A failed hold releases all tentative claims. Recheck and subscribe atomically to the limiting account, including grant progress during subscription. A definite shortage on demand refuses, uncertain spend retires, expiry interrupts. No reciprocal reservation wait. |
| Physical write never drains, loss during ACK, or late ACCEPT after seal | A single ordered stream cannot bypass a stuck physical frame. Original deadline or cancellation interrupts both directions. Reconcile only authenticated retained bytes on eligible recovery. A late completion settles only its original attempt. No promise of progress through permanent blockage. |

In particular a whole projected Forwarding body fits within 16 KiB.
With even 64 KiB of credit, too little credit for the next body means
over 48 KiB is outstanding. Draining it crosses the 32 KiB return
threshold, or a return is already pending. Each finite downstream chain
ends in supplied storage and an active reader. Return control bypasses
unselected payload and needs no new payload credit on its own lane.
Nested control still needs lower turns, whose readers and charged return
capacity remain available. Preserve one active reader during setup,
installation and the terminal tail. A TLS or authentication phase requiring
both peers to complete an arbitrarily long write before reading would
invalidate this argument. Verify the bounded initial flights independently.

JOIN EOF ends one direction after preceding bytes. Preserve already
accepted readable bytes and the existing explicit CLOSE requirement.
Seal new offers and funding on retirement. Cancel unstarted work, interrupt
dependent I/O and join readers, writers, selected refills, pumps, callbacks
and physical closes before releasing their original reservations once.
Preserve independent failures and the existing bounded selected-ACCEPT
tail. A wait timeout never proves join. Under
[ADR-0142](0142-bind-managed-hosting-periods.md) keep reply-eliciting EOF
in work, the protected terminal phase and single-use replacement refusal.
No exposed Hosting return follows from a grant or an ACK.

## Proposed amendments and compatibility boundary

| Decision | Exact change proposed for the coordinated edition |
|---|---|
| [0117](0117-reset-closed-service-formats-to-v3.md) and [0134](0134-use-one-application-byte-stream.md) | Replace the Connection record prefix, numeric version and fixed profile v3 with v4. Change the logical and Attachment context, nonce, continuity key/MAC/commitment, exporter domains and label from v3 to v4 together. Use the ACK grammar above for all streams. Keep one Application byte stream, AAI4, Credential, Target, Link, Descriptor, Publication and persisted roots unchanged. |
| [0135](0135-continue-byte-transfers-across-admitted-connections.md) | Gate exposure on the reported absolute end and replace discardable read-ahead with backed retention. Keep cumulative replay ACK, same-Instance recovery, Terminal markers, one healthy channel and original lane-zero replenishment. |
| [0081](0081-select-closed-protected-service-contract.md), [0083](0083-activate-joined-rendezvous-data-lane.md), [0139](0139-expand-the-funded-data-join-receive-window.md) | Replace only the affected closed framing, dedicated JOIN offer, RESULT, CREDIT, ring and edition rules above. Preserve admission order, opposite-side pairing, fixed outer sizes and lane separation. |
| [0137](0137-reserve-forwarding-credit-before-admission.md) | Require bounded one-to-one opaque relay packing and the protected pre-admission check below. Preserve advance window reservation, Forwarding CREDIT and maximum JOIN body. |
| [0141](0141-carry-forward-paid-bytes.md) | Add the non-overlapping prospective holds and their conversion rules. Preserve joint actual debits, denomination, low water, local shortage, original ACCEPT and Hosting settlement. A grant never purchases work. |

Keep the signed `ardents-route-v3`, Carrier identities, public ALPN and
ordinary role ALPN unchanged. Require a protected Forwarding reservation
offer and echo on lane zero using kind 17 in place of kind 13, same exact
u32 window, before **that parent's** presentation and receiving spend.
Retain kind 13 for the existing child window. Both relay endpoints must
support the packing rule, including Node relays. Require the same kind 17
offer and echo on authenticated Node Carriers after HELLO acceptance and
before OPEN, as an edition check only, with no window increase. This
costs a round trip on a fresh Carrier and precludes pipelining that
first OPEN across the check. Charge
the exchange to the original setup bound. Never reuse an unchecked pool.
Pin only `ardents-route-v3-data-join-3` at inner data JOIN TLS on both
Carriers before HELLO, presentation and spend. Refuse old, missing or
ambiguous selection. RESULT alone would be too late. No extra Service
ALPN is needed. The JOIN edition requires the v4 endpoint and the protected
v4 transcript verifies it before Application effects.

**Limit of that proof.** An upstream token can already be spent before a
later hop is contacted. The Instance TLS handshake itself runs on paid
JOIN. No later negotiation proves whole-chain compatibility before the
first spend. Require a closed, isolated deployment with a verified common
edition across both Endpoint builds and every eligible role and relay
before enabling any S admission. Bind release artifact digests, eligible
duty generations and activation interval to independently authenticated
deployment evidence, rechecked on change and recovery. No peer boolean,
unsigned inventory, mixed pool or Target-to-path directory. Missing evidence
keeps S disabled. This is a new deployment prerequisite, with no current
proof of enforcement. A participant violating its advertised edition can
still cause paid failure. Prior valid spends stand.

Keep [setup](0121-bound-installed-connection-setup.md),
[renewal](0140-renew-admission-on-live-connections.md), [both Carriers](0136-return-quic-from-patched-official-source.md)
and [migration isolation](../development/route-migration-contract.md) intact.
No changed quota, selection, fallback, time floor or retry. Recheck original
Network, Execution, Publication, caller and Work Safety before effects,
after I/O and at handoff. Roll back by sealing new S starts, draining or
closing and joining all its generations, then revalidating a complete
permitted A deployment against current floors. No in-place switch, downgrade
on failure, reset of spent rights or root conversion. If A is ineligible,
remain unavailable.

## What would disprove the proposal

* Under [0077](0077-evolve-one-common-protection-baseline.md) and
  [0078](0078-select-common-split-circuit-privacy.md), with intact TLS,
  endpoint isolation and authentication, keep Target, payload, positions,
  memory limits and logical identity from ordinary Route roles. Rendezvous
  knows the pair, local paid boundaries and demand. Forwarders observe
  local sizes and timing. Preserving boundaries may aid active correlation.
  Compare complete role views, retained state and allowed diagnostics across
  two admissions, recovery and interference, including colluding observers.
  Reject a new identifying field, cross-hop tag, clear traffic signal or
  confinement failure. No anonymity or timing-resistance claim.
* Independently check canonical bytes, both incompatible directions before
  each affected spend, both window sizes, one-byte consumption and framing,
  exact cap ±1, overflow, split headers, repeated and crossed updates,
  concurrent sibling spending, simultaneous stalls, late funding without
  DATA, cold setup and failed control reservation. Falsify with one legal
  frame that cannot be charged, one lost wakeup with resources available,
  or one unbounded wait cycle. Repeat loss at 0, 8,191 and 16,384 bytes,
  crossed EOF, truncated final, cancellation, withdrawal and replay. Require
  exact digests, no duplicate delivery, one outcome and joined zero holds.
* The [comparison](https://github.com/dianabuilds/ardents-network/issues/497#issuecomment-7782176918)
  measured a different prototype. A faster TCP/TLS minimum came with a
  reverse pause regression. QUIC gains were within baseline spread.
  S adds report traffic, earlier holds, stricter packing and possible
  sibling refusal. Recheck 2+1 and 4+1, slow readers, CPU per useful MiB,
  peak RSS and reservations. Require installed 33 MiB each way on both
  Carriers in both orders, paired direct TCP drift at most 10%, slower
  direction gain beyond baseline spread without significant reverse,
  pause or cost regression. Retain the unexplained 585.8 s exit tail and
  first replacement failure as open qualification blockers.
