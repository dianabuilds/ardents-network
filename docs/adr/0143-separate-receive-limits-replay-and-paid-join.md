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
  independently per direction. Use a **256 KiB** outstanding full-frame
  ceiling each way on JOIN. Renew at half under the [admission budget](#complete-proposed-admission-budget).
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

| Account | Safe hold per direction | H = 256 KiB | Rejected 1 MiB example |
|---|---:|---:|---:|
| JOIN | x | 262,144 B | 1,048,576 B |
| Interior | I(x) = ceil(55x/17) | 848,113 B | 3,392,452 B |
| Entry | E(x) = ceil(93x/17) | 1,434,082 B | 5,736,328 B |

17 costs 17, 55 and 93. Five pieces cost 65,552, 65,742 and 65,932
for a maximum frame. Four such frames exceed 256 KiB by 64 bytes.
Use checked integers. Round up **per direction per side** before summing.
On growth take the difference between rounded total holds for the new
and old outstanding ranges. Convert holds to actual lower debits as they
occur, retaining unresolved coverage until complete validation. A legal
frame costs no more than the released share even at a rounding boundary
(the actual integer price is at most the floor of the linear bound).
Return only proven packing slack. Partial input never advances C.

### Which sides actually share a balance

Count local JOIN sides on the **same physical paid parent generation**.
Node identity, installation, a shared Carrier pool or the same selected
leg cannot establish this. Check Entry and Interior separately.

* Each [Reader operation](../../internal/domain/endpoint/reader/source_unix.go)
  opens its own physical Source. Its JOIN uses that Source. Separate
  Readers sharing selection do not sum their JOIN holds on one Entry.
  The interactive [Publisher](../../internal/domain/endpoint/publisher/byte_stream_unix.go)
  serves one stream then withdraws.
* A [file Publisher](../../internal/domain/endpoint/publisher/opening_unix.go)
  loops after handing off a stream. Its [worker](../../internal/application/filetransfer/publisher_connections.go)
  permits 256 open and 64 active streams. Separate accepted deliveries
  can acquire handles on the same live [Responder](../../internal/domain/route/prefix/responder_scope.go).
  Each handle transfers once. [OpenChannel](../../internal/domain/route/prefix/borrowing.go)
  selects that Responder for side 2. Thus two or more children can contend
  on **both** its parents. The retained Source also supplies issuance
  and lifetime checks. Do not bill the same payload on that Source.
* A replacement cannot use a retired account. Count any overlapping
  physical liabilities until joined, even for one logical stream.
  The [16 MiB live check](../../internal/domain/route/prefix/join_channel.go)
  is distinct from the retained Responder's 17 MiB preparation check
  on acquisition. Preserve both checks and the recheck under the funding
  turn. Acquisition need not run again while those streams remain active.

These are caller and resource constraints. In A, two 1,536 KiB windows,
three 16 KiB control queues and the first normal 704 + 128 KiB
[reservation](../../internal/domain/route/channel/join_credit.go) leave
144 KiB even before output headroom. Another minimum 64 + 128 KiB
reservation cannot fit then. Smaller initial offers can change this
test. S removes the ring. The schedules below concern S.
The Endpoint-only 2+1 and 4+1 checks do not establish shared-parent load.

### Why the first horizon fails

The [arithmetic review](https://github.com/dianabuilds/ardents-network/issues/1069#issuecomment-7852462192)
found two distinct failures of a fresh-balance-only test at H = 1 MiB.

* Six full holds cost 34,417,968 B at Entry, **863,536 B over** one
  32 MiB right before control. Even 61,680 one-byte bodies each way
  on three children cost 34,417,440 B. A correct gate refuses the third.
* Four holds fit initially. Three idle ones cost 17,208,984 B, already
  **431,768 B above** 16 MiB. Exact zero use need not persist through
  Service authentication. Even allowing 16 KiB spent from each idle
  promise leaves at least 16,940,094 B of these conservative holds.
  An initial direction can also regain H on an update. In a schedule
  with one stalled child and one sending mostly one way, let only the
  fourth direction spend, with sparse return traffic. For instance at a
  gross remainder of 17,208,984 B plus protected control, four offers
  with three still full and the fourth drained leave zero for the next
  93 B Entry hold. Without selected output even spending the control
  remainder cannot cross low water. No new
  acquisition, reverse DATA or consumption need follow. This is a legal
  resource counterexample under those offers, conditional on the other
  gates admitting them. It does not require three simultaneous transfers
  or claim that a particular installed workload reaches those exact offsets.

### Complete proposed admission budget

Use a **maximum simultaneous liability** M at every account. Price all
admitted ends restored to H together, even when currently drained. This
is an admission test. The live ledger still holds only real commitments
and charges only real work. Maintain disjoint coverage for the following
items at each original owner. The caps below are proposed admission
conditions, not measurements or permission to generate traffic.

1. Keep a 16,384 B paid floor per account for protected control and
   termination. Additionally budget K = 65,536 B per local JOIN side on
   each traversed account for non-CREDIT controls, at that account's
   **fully nested** price. Budget 24 KiB for initial role admission and
   pairing, 8 KiB for offers, grants and demands, 8 KiB for one refill
   per level and closing frames, and 24 KiB for outstanding prior controls,
   renewal and other control obligations. For example HELLO, ADMIT,
   ACCEPT, JOIN and RESULT cost 225+371+21+4112+16400 = 21,129 B on
   JOIN and at most 21,585 B at Entry (six pieces). One kind 14, 15
   and 16 together cost at most 108+100+92 B there. One ADMIT/ACCEPT at each
   of three depths costs 392+468+544 B at Entry. Include both directions,
   queued responses, cancellation and any required peer replies. A
   control cannot displace an already required reply. An 8 KiB slot
   can cover 27 such 300 B sets, never an unlimited series of tiny
   extensions. Restore its slot
   against remaining money before allowing another triggering effect.
   Check the full set that can arrive under existing authority, not just
   locally queued frames. If the valid burst cannot be bounded within
   these caps, refuse the profile before exposure.
2. Additionally cover Forwarding CREDIT. For each direction allow 48
   previous 32 KiB batches (a full 1.5 MiB window), one partial batch
   and one selected return at each level. A 20-byte Interior return
   costs 58 at Entry. Charge a shared lane's prior backlog only once
   in actuality. For the bound overestimate it per side. Conservatively
   count all K against each direction's body bytes. Use the following
   ceilings with no fractional carry between sides.

```text
rI = 50 + ceil((I(H) + K) / 32768)
rE = 50 + ceil((E(H) + K + 58*rI) / 32768)
mJ = 2*H    + K
mI = 2*I(H) + K + 2*20*rI
mE = 2*E(H) + K + 2*(58*rI + 20*rE)
```

3. On each parent reserve a further **2 MiB aggregate admission allowance**
   U for other obligations including parent setup, OPEN and handshake,
   shared controls, issuance, Authorization, permitted exact retries,
   overlapping siblings outside this count and their nested CREDIT,
   selected and in-flight work. Apply the same test on the actual Source
   used to obtain Stock. Reserve the entire necessary funding path before
   admitting a dependent flight, including when later Stock is missing.
   For each unclassified body grant of b bytes allow 17b at that level
   for one-byte fragmentation, then project the permitted outer packing
   and control returns. For example a 64 KiB unrelated grant can cost
   1,114,112 B at that level. Two such unbounded-fragmentation grants
   already exceed U. Use tighter bounds only with proof. Include every
   independent producer. Do not assume that all valid control exchanges
   fit U. An unknown or larger maximum fails admission. No idle U is a
   debit, a new token, or a second control queue.

For n sides on one parent use `M = 16384 + U + n*m` with mI or mE.
For each dedicated side use `M = 16384 + mJ` without U. At 256 KiB,
rI=78, rE=96 and mJ/mI/mE are 589,824 / 1,764,882 / 2,946,588 B.
Thus the dedicated account requires 606,208 B. Three sides require
7,408,182 B at Interior and 10,953,300 B at Entry. These are separate
tests. The earlier 19,260 B example at 1 MiB covered only a subset of
CREDIT. Never use it as total control provision.

| H | Entry M for one side | Two | Three | Five | Regular update interval in charged bytes |
|---|---:|---:|---:|---:|---:|
| 1 MiB | 13,678,944 | 25,244,352 | 36,809,760 | 59,940,576 | 524,288 |
| 512 KiB | 7,933,064 | 13,752,592 | 19,572,120 | 31,211,176 | 262,144 |
| 256 KiB | 5,060,124 | 8,006,712 | 10,953,300 | 16,846,476 | 131,072 |

**Memory is another gate.** On one [Prefix](../../internal/domain/route/prefix/prefix.go)
require two 1.5 MiB windows, two 16 KiB control queues and two 16,400 B
input staging slots. For each side allow 128 KiB staging plus 16 B header,
16 KiB control, 65,552 B JOIN output, two 16,400 B enclosing outputs
and 64 KiB sibling receive space even for the one eligible for a larger
loan. This gives `3,211,296 + 311,360*n + other <= 4,194,304` bytes.
Three leave 48,928 B for all other simultaneous queue claims. Four and
five already fail that conservative test. Include other control children,
setup copies, any extra staging and pending retirement before deciding.
Enforce each 16 KiB queue separately, with the existing reserved child
slots, per-Node frame, channel and 64 MiB aggregate gates. Verify real
peaks and ownership before adopting these envelopes.

**Recommendation.** Use a single 256 KiB H for the shared case and
independent parents alike. It is the largest of these three choices
allowing a third side under both illustrative gates. First prove the
remaining control and queue demands fit. Five on one Prefix fail even
though their bare Entry holds of 14,340,820 B fit. The full Entry test
misses by 69,260 B. Require independent funded parents for a five-stream
positive control, and check pre-promise refusal on the overloaded parent
separately. Never count refusal as successful 4+1. If five on one Prefix
is required, reject this design. Reducing H alone cannot fix that memory
deficit. If one side alone is the target, 1 MiB reduces regular feedback
about fourfold but still needs the same gates. No per-peer downgrade.

### Refill threshold and admission order

Let G be installed allowance less actual cumulative debits and Pout the
already selected, uncharged physical work including nested output holds.
Compare **G − Pout < 16 MiB** for live preparation, matching
[HasRemaining](../../internal/domain/route/channel/session_retirement.go)
and [availableLocked](../../internal/domain/route/channel/paid_output.go).
Equality still passes. Exclude prospective promises and headroom from
this trigger. Keep them in the solvency test. Using free balance after
promises instead could request a purchase on idle grants, even above
the legal gross refill ceiling. No purchase without actual live work.
Recheck on every debit, hold change and admission. At 16,777,216 B
available there is no live trigger. One byte less triggers preparation
on work. Recheck the gross denomination and positive remainder at the
ADMIT boundary independently. A purchase blocked by the denomination
ceiling cannot block use of the existing money.

* Before opening the dependent child or presenting its JOIN right,
  serialize admission against every original local account. Require
  **M <= 16 MiB and M <= G** including the candidate, plus all memory,
  authority and provider checks. Cover setup from its own component.
  Repeat at spend, offer, paired success, extension and any competing
  use. Once admitted, include the full restorable maximum in every
  subsequent admission test. Transfer charged portions out of live holds.
  Count Pout within M. Attribute each started or queued item to its
  outstanding range or control slot until its debit. Any uncovered
  overlap needs separate U capacity before advancing a range. Keep
  the original admission claim through physical join.
* Above or at the trigger, G >= 16 MiB >= M. Therefore restoring even
  the last direction cannot require another direction to spend first.
  In particular no third idle hold can strand a fourth writer. Refuse
  new load that would violate this invariant **before** promising it.
  If a caller finds a deficit above threshold, recheck actual overlapping
  selections and pending releases once under the owner lock. A persistent
  deficit for admitted demand disproves the envelope. Stop new effects,
  retain existing coverage and fail explicitly under the original deadline.
  No early purchase, invented debit, redraw or recall.
* Below threshold, start or join the one authorized funding attempt.
  Continue existing paid traffic while it runs. M is a high-water
  admission bound, never a requirement to revoke existing ends when G
  falls. For a full new commitment require coverage again. Otherwise
  hold back the extension, release the output turn and arm notification
  under the same lock as the check. A matching ACCEPT on each account,
  a debit conversion or a proven release rechecks pending demand without
  another DATA, including an ACCEPT racing subscription. A late result
  after seal cannot fund the successor. If funding is unavailable, keep
  all old grants, use any affordable smaller extension on real demand
  after covering all outstanding promises and mandatory control, or
  return the retained shortage as specified below. No retry for a
  definitive local shortage, no indefinite wait on idle siblings.

### Protected offers and progress

Use existing big-endian ARDP framing and local lane identities. On the
dedicated role TLS lane 1 replace the JOIN request's version and credit
tail with `3:u8, sendEnd:u64, receiveEnd:u64`, both initially H = 262,144.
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

For example two maximum frames advance C to 131,104. Both holders can
now offer 393,248 for this direction. If one is waiting for an Entry
ACCEPT, the old 262,144 end leaves 131,040 bytes usable. The matching
ACCEPT can complete that offer without another frame. A repeated grant
of 393,248 adds nothing. This leaves one more maximum frame and
a smaller tail for feedback. Latency can exhaust that margin.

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
