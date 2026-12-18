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
   pairing, 8 KiB for offers, grants and demands, 8 KiB for serial refills
   and closing frames, and 24 KiB for outstanding prior controls,
   renewal and other control obligations. For example HELLO, ADMIT,
   ACCEPT, JOIN and RESULT cost 225+371+21+4112+16400 = 21,129 B on
   JOIN and at most 21,585 B at Entry (six pieces). One kind 14, 15
   and 16 together cost at most 108+100+92 B there. One ADMIT/ACCEPT at each
   of three depths costs 392+468+544 B at Entry.

   Apply these **simultaneous** limits, including work made possible
   before the next reservation, in both directions together.

   * In 8 KiB allow 12 sets of 14/15/16 per direction, 7,200 B total.
     Charge a combined 14 to both for this test. Require H/2 progress
     per ordinary increase of a component after restoring H. With no
     further use of reports, only H can pass under the last usable end.
     Thus at most two further ordinary offers per component can arise,
     plus a boundary report. Each grant increase needs an advance of a
     binding end. Count both inputs (up to six ordinary advances), one
     selected and one pending update. Reserve the other four sets for a
     crossing request, its reply and the next blocked frontier including
     a return to full cover. For [one blocked position](#one-demand-until-a-frame-fits)
     allow one request on each affected leg and one partial answer
     per deficient component. Retain the answer slot through any
     change of minimum below C+17. Rechecking a different limiter
     uses the same demand. Only consumption of another complete frame
     permits a new round in this direction. No train of sub-frame grants,
     repeat replies, speculative partial increases or unsolicited retries.
     Reuse requires causal consumption or proven retirement of prior
     obligations, including reports in transit. For example, passing
     the old end witnesses a usable increase, and the next ordered
     offer can subsume an earlier one at the receiver. A local Write
     return alone says nothing about peer consumption.
   * In the next 8 KiB allow the selected and adjacent refill exchanges
     (2 × 1,404 B), plus cancellation, EOF and CLOSE in both directions
     at all three depths (at most 12 frames at 93 B each). Even two
     such terminal sets fit. Include TLS shutdown in the setup and
     teardown allowance below. Reserve 8 KiB each of the final 24 KiB
     for prior debt, authenticated lease renewal and its exact replay,
     including replies. Credential traffic inside Service uses C.
     Require an independently checked maximum for the actual renewal
     codec and retry schedule. A time renewal is not a 392 B assumption.
   * Protect replies before every triggering effect. Count pending,
     selected, unobserved and possible peer traffic together. Restore
     the affected slot from remaining money before reuse. Require a
     finite bound on legal repeats even if they change no end. A rate
     alone gives no burst bound without a time bound. If the ordered
     writers, peer rules or actual timing admit more than these counts,
     reject S before first admission. Never drop a required response to
     make the accounting pass.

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

3. Reserve **U = 2 MiB per parent** for the following concurrent work.
   Protect three 640 KiB Stock preparations, four 24 KiB setup and
   shutdown allowances (parent pair together and up to three JOIN TLS
   children) and 32 KiB of shared control. For larger n add 24 KiB per
   additional side. Even simultaneous cancellation must fit. Add every
   independent excess before admission. There is no general-purpose unpriced lane in U.

For n sides on one parent use `M = 16384 + U + n*m + extras` with mI or mE.
The table gives the base test with zero extras. Failing it suffices to refuse.
For each dedicated side use `M = 16384 + mJ` without U. At 256 KiB,
rI=78, rE=96 and mJ/mI/mE are 589,824 / 1,764,882 / 2,946,588 B.
Thus the dedicated account requires 606,208 B. Three sides require
7,408,182 B at Interior and 10,953,300 B at Entry. These are separate
tests. The earlier 19,260 B example at 1 MiB covered only a subset of
CREDIT. Never use it as total control provision.

| H | Entry M for one side | Two | Three | Five before extras | Regular update interval in charged bytes |
|---|---:|---:|---:|---:|---:|
| 1 MiB | 13,678,944 | 25,244,352 | 36,809,760 | 59,940,576 | 524,288 |
| 512 KiB | 7,933,064 | 13,752,592 | 19,572,120 | 31,211,176 | 262,144 |
| 256 KiB | 5,060,124 | 8,006,712 | 10,953,300 | 16,846,476 | 131,072 |

### What can travel under U

**Reject an unclassified child before OPEN or implicit credit.** A 64 KiB
Interior body grant spent one byte at a time allows 65,536 × 17 =
1,114,112 B at Interior and 65,536 × (17 + 38) = **3,604,480 B** at
Entry under one outer piece per frame. This exceeds U by 1,507,328 B
before CREDIT, even one way. A free-standing Entry grant costs 17b for
b body bytes. A 1.5 MiB loan magnifies either risk. Memory CREDIT can
recur, so pricing the first window alone cannot bound a continuing
exchange. Require a separate finite lifetime or replenishable envelope
on every producer behind a shared lane, including the Interior that
borrows Entry. Unknown packing, free fragmentation of other traffic or
an additional ordinary window cannot silently consume JOIN coverage.

**Proposed restriction for S.** For a paid one-operation child require
both authenticated ends and relays to enforce the following limits for
the entire exchange, including failure, before admitting its profile.
The existing 64 KiB memory credit and pending 4,096 B handshake limit
still apply. Credit cannot enlarge the operation. No new path label.
Check local ciphertext counts at the originating and receiving lane,
preserve each opaque body in transit and verify the outer packing at
its writer. Entry need not infer a terminal purpose. A participant
unable to guarantee these limits rules out this edition before spend.

* Per direction allow at most 32,768 ciphertext bytes in at most 64
  Interior BYTES, each at most 16,278 B. Count TLS handshake, padding,
  admission, operation, reply, alerts and shutdown. This permits short
  fragments within the count. Issuer uses two 16,400 B frames in opposite
  directions. [Authorization](../technical/protected-route-protocol.md#permission-exchange)
  uses 4,112 and 16,400 B. Even 16,400 plus the entire 617 B admission
  leaves 15,751 B for TLS and other ciphertext in that direction.
  That margin requires proof for each selected build and Carrier.
* On each parent reserve **80 KiB per exchange**. Interior needs at most
  2 × (32,768 + 64 × 16) = 67,584 B and Entry at most
  2 × (32,768 + 64 × 54) = 72,448 B before controls. Allow another
  4,096 B at nested price for OPEN, setup responses, EOF, cancellation
  and CLOSE, up to 16 frames of at most 128 B each plus 2,048 B of
  prior debt. Count the fresh lane's one possible 32 KiB CREDIT each
  way and conservatively 50 prior plus two new Entry returns each way
  (36,224 + 4,096 + 58 < 65,536). Even at Entry this totals
  72,448 + 4,096 + 2 × (58 + 52 × 20) = **78,740 B**. Include older
  unsettled returns until discharged. No fresh-lane assumption on reuse.
* For each 24 KiB setup allowance require at most 8 KiB of additional
  ciphertext each way in at most 32 such pieces per direction, plus
  4 KiB fully nested controls including OPEN, window changes, failed
  setup and both shutdowns. This costs at most 23,936 B. Include the
  two parents' own admission here. JOIN role admission is already in K.
  Split shared control into 6 KiB prior debt, 8 KiB ordinary refill
  and termination, 8 KiB renewal including replay and 10 KiB CREDIT.
  The four allowances plus shared control total 128 KiB. Even assigning
  all of it to one direction gives four new 32 KiB batches in aggregate.
  Allow up to four more for separate rounding on the parent and
  children and one more at Entry for enclosing returns. Together with
  50 prior batches on the shared lane, 60 returns at each level each
  way cost 2 × 60 × (58 + 20) = 9,360 B. Child backlogs already
  belong to their own envelopes. Count any further lane, outstanding
  fraction, keepalive or required reply before admission.
  Unknown simultaneous debt or unsupported renewal precludes admission.

**Stock dependency.** Use the [actual Source](../../internal/domain/endpoint/funding/source.go)
for missing rights. A Reader may be replenishing that very Prefix.
A [Publisher](../../internal/domain/endpoint/publisher/opening_unix.go)
uses its retained Source separately from its Responder and Introduction.
Never charge an Issuer flight to the Responder just because it needs
a right. Reserve the ability to obtain Stock on the Source even with
no current shortage. Check every applicable account before admitting
dependent work, including on replacement.

One [preparation](../../internal/domain/endpoint/funding/preparation.go)
allows up to eight paid exchanges. Count one original pending Issuer
retry, up to two status checks and one activation, one Permission and
one exact retry under the [activation owner](../../internal/domain/endpoint/activation_session_linux.go),
one replacement Control batch and one requested batch. Thus 8 × 80 =
640 KiB. This overcounts mutually exclusive cases. It authorizes no
extra attempt. Check actual available Controls, quotas and validity.
[Restricted Bootstrap](../../internal/domain/route/prefix/bootstrap_prefix.go)
has its own 128 KiB lane and 256 KiB queue limits, duties, time and
batch ceilings. It supplies no paid capacity here. Refuse an unsupported
cold path independently. Issuer Control cannot issue itself.

Protect one preparation for the Source's own Entry, one for its own
Interior and one for a dependent demand. Serialize Stock operations through
physical join, including any permitted retry. Keep separate money through debit
even when queue space is reused. A simultaneous shortage on both parents
has prepaid transport for both requests. Service the Source parents
first, then dependent demands fairly, rechecking before **each** further
preparation. Do not hold the presentation turn while waiting for another
preparation, a parent refill or a DATA writer. The already paid Issuer
presentation bypasses this turn. No recursive purchase. If a debit
crosses low water during a preparation, finish the covered operation
and wake the parent owner. Do not reuse a spent slot until restored.
Successful parent replenishment adds 32 MiB, enough to restore the
admitted maximum on that account. Do not treat a dependency
as a new trigger for a purchase on an idle channel. Require the Source
to have an authorized preparation path under its own live work rules.
If authorization or resources fail, keep covered work and apply the
retained failure rules below.

Price a simultaneous Descriptor exchange separately at another 80 KiB
per parent with the same limits. A Source with no JOIN and one such
exchange needs 2,195,456 B per parent. A Reader with one JOIN and that
overlap needs 5,142,044 B at Entry. Reserve required Publication work
before admitting competing work. A persistent Introduction registration,
delivery, submission or other sibling cannot use a one-operation estimate
without proof. Check its original separate Prefix and all shared owners.
If a required overlap has no bound, refuse the proposed load before
promising it, including if this leaves no viable S profile.

### Queue ownership independent of payment

Count simultaneous [Prefix](../../internal/domain/route/prefix/prefix.go)
claims through joined retirement. Count each [role input](../../internal/domain/route/transport/tls/role_input.go)
conservatively as well. These are proposed queue reservations, not RSS.

| Owner | Simultaneous bytes |
|---|---:|
| Entry and Interior | Two 1.5 MiB windows, two 16 KiB control queues, two 16,400 B frame inputs, two 16 KiB TLS inputs and one 16,400 B Entry output for separate Interior control = 3,260,464 |
| Each JOIN | 128 KiB staging plus 16 B header, 16 KiB control, 16 KiB TLS input, 65,552 B output, two 16,400 B enclosing outputs and 64 KiB base receive = 327,744 |
| Each ordinary terminal | 64 KiB receive, 16 KiB control, 16 KiB TLS input and two 16,400 B enclosing outputs = 131,104 before copies |
| [Stock copies](../../internal/domain/route/prefix/issuer_exchange.go) | Issuer 16,400 + 32 × 256 = 24,592 or Authorization 4 × 16,400 + 32 × 256 = 73,792. Protect the larger with its terminal = 204,896 |
| [Descriptor copies](../../internal/domain/route/prefix/descriptor_exchange.go) | 6 × 16,400 = 98,400 plus its terminal = 229,504 |

Require one protected Stock terminal slot on each issuing Source. A
serialized preparation reuses it only after all copy, read, output and
retirement claims join. Charge overlap independently. Initial JOIN
operation and RESULT must use the side's staging before Service starts.
A 16,400 B frame exceeds a 16 KiB control queue. Use the dedicated
synchronous role buffers above and bounded enclosing BYTES, never that
queue. Keep one enclosing output per active writer per level. A
waiting control must have reserved space and a turn independent of
unselected data. If more outputs can coexist, charge them separately.

| Prefix case | Required B | Free B within 4 MiB |
|---|---:|---:|
| Publisher Source, Stock and one Descriptor | 3,694,864 | 499,440 |
| Reader Source, one JOIN and Stock | 3,793,104 | 401,200 |
| Same with one Descriptor | 4,022,608 | 171,696 |
| Responder, two JOINs | 3,915,952 | 278,352 |
| Responder, three with three base allocations | 4,243,696 | −49,392 |
| Responder, three with one proven loan | 4,178,160 | 16,144 |
| Responder, four or five with one loan | 4,505,904 / 4,833,648 | −311,600 / −639,344 |

Subtract 65,536 B **once** only if an exact JOIN child owns Interior's
[loan](../../internal/domain/route/channel/forwarding_credit.go) instead
of a base allocation throughout that overlap. Recheck on turnover.
Retain the old claim during a pending read or copy. A future loan cannot
admit the third. The former 48,928 B margin already failed an extra
64 KiB by 16,608 B. Even with the proven loan another such queue now
fails by 49,392 B. Never strand funding by fitting payload first.

The 16,144 B margin cannot absorb even one uncounted 16,400 B buffer
(256 B short). Require a peak bound through cancellation and transfer.
Under the [window rules](../technical/protected-route-protocol.md#flow-control-and-scheduling)
keep the old borrower attached through physical reads and remaining
consumers. Discard unread bytes only after join with no consumer.
Returning the window releases no other old JOIN claim. Transfer bytes
in order and count both allocations until the old base is released.
Prove the lower simultaneous total under the queue lock before another
admission. Two complete remaining sides leave 278,352 B without a loan.
Four overlapping sets fail even if one is retiring. Until the loan and
all scratch lifetimes are proved, refuse any third side relying on them.

On each channel reserve its own 16 KiB for control. Require the complete
simultaneous output set including prepared frames and replies to fit.
Partition 4 KiB for CREDIT, child and terminal controls,
4 KiB for funding and feedback and 8 KiB for renewal. Four children
each with two sets of OPEN, window, CREDIT, EOF and CLOSE cost at most
8 × (66 + 20 + 20 + 16 + 17) = 1,112 B. Two refill exchanges plus
two prepared feedback sets per direction cost 2 × 392 + 4 × 72 =
1,072 B. Coalesce before preparation, retain one selected and one pending
per component and precharge every independent response. Paid in-flight
debt is distinct from locally queued output. Verify each actual peak,
including refusal and late writers, rate admission, the two reserved
[child slots](../../internal/domain/route/channel/child_capacity.go),
per-session and whole-Node 64 MiB limits, relay frames, copies and
shared Carrier users. No capacity transfer between owners. Keep a
reader and the protected output turn available through waiting Stock,
including CREDIT for the lower lane carrying an upper reply. A fresh
Stock flight uses at most half the 64 KiB base each way. It needs no
credit return from its own consumer to finish. The shared outer lane
still needs the independent reader and batched returns described below. A missing
bound fails the profile before its first dependent promise.

**Recommendation.** Keep H = 256 KiB. Of the three choices it alone
permits a third shared side under the paid gate. Require the loan proof
for that queue case, otherwise refuse the third before OPEN. Five fail
the base Entry test by 69,260 B even before extra setup costs. With
five simultaneous setup allowances add 49,152 B, giving 16,895,628 B
and a deficit of 118,412 B. Reducing H alone cannot repair the queue.
Use independent funded parents for a five-stream positive control.
Refusal cannot count as 4+1. If five on one Prefix or unclassified
fragmentation is required, reject S and retain A. For one side alone
1 MiB cuts regular feedback roughly fourfold. No per-peer downgrade.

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

Use three distinct tests under the same local admission locks. At each
account let A_live include Pout, unselected promises, unresolved work,
all still required controls, protected funding and termination, once
each, at their full remaining price. Keep A_live <= G at every effect.

1. **New load or full restoration.** Before opening a dependent child,
   implicit credit, presentation, spend, offer and paired success require
   **M <= 16 MiB and M <= G** including the candidate. Repeat for every
   full extension and competing admission. Check memory, original
   authority and provider capacity too. Count Pout within its originating
   envelope. Add uncovered overlap separately. Retain the maximum for
   subsequent admission tests through physical join.
2. **Using existing cover.** Even with G < M, convert
   covered work from promise to selection to debit. Require A_live <= G
   before and after, with the same debit leaving both sides. No new
   M <= G test for these conversions, required replies or already
   protected funding. This includes opening and spending for a Stock
   exchange already reserved under U, even on the parent being refilled.
   Recheck authority, denomination, capacity and the remaining prepaid
   sequence at each step. No automatic restoration of a consumed slot.
3. **Final local shortage before presentation.** Only for real blocked
   demand on an existing side, after a definitive shortage and no
   applicable funding pending, allow a smaller increase with G < M.
   Keep the admitted maximum M <= 16 MiB. On **every** affected account
   require A_live + delta <= G. Delta includes the difference of rounded
   holds on the actual outstanding range, any extra CREDIT batches,
   both directions' additional feedback, refusal and cleanup still
   needed, excluding only provably covered items. Recheck applicable
   offers and the intersection at each view. Never infer a peer's
   funds. Select the largest covered increase below full restoration
   that allows at least one complete frame at the limiting end. For
   example from zero remainder, with controls and CREDIT already held,
   17 additional bytes require 17 / 55 / 93 B. Exactly those free sums
   suffice even below M. With 92 B free at Entry no frame fits. If
   another control is needed, add its exact cost first. Preserve the
   retained refusal on failure. This exception cannot open a child,
   bypass the initial H or spend a protected reserve on payload.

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
  all old grants and apply test 3 or return the retained shortage.
  No retry for a definitive local shortage, no indefinite wait on idle
  siblings.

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
  Rendezvous coalesces increases independently of its pumps. At grant
  selection require a strict increase and at least 17 bytes beyond
  the current validated ingress C. Keep smaller advances in the local
  minimum. An already exposed grant can still cross later BYTES.
  Never echo unchanged state. Do not issue an increase on a timer. Normal
  increases restore H. Allow smaller extensions only under test 3 on actual blocked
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
Use existing covered work and any smaller extension allowed by test 3.
Do not fail an idle direction merely for missing the preferred horizon.

### One demand until a frame fits

For X → Y fix C at the last complete frame before the blocked write.
The target is T = C+17, computed with checked arithmetic. An impossible
target terminates with the original bound. Keep one pending demand for
this direction and physical generation. Growth by 1 through 16 from C
cannot satisfy it. The reverse direction has its own state.

1. X has pending ciphertext and less than 17 bytes of usable grant.
   Record demand before releasing the lock. Wake X's own funding if
   its offer is below T. Regardless of which offer binds, send **one**
   empty lane-1 kind 16 to Rendezvous after all frames through C. If a usable 15
   crosses it, cancel a provably unstarted request or finish the
   started one before later BYTES. The ordered stream fixes C at the
   reader without transmitting a position or identifier.
2. Rendezvous retains that demand. Recompute the minimum of both
   offers and both local covered ends. Check **every** component below
   T, including ties and a side above today's minimum. Wake both local
   accounts as needed. If Y's receive offer is below T, regenerate
   one empty 16 to Y after forwarding through C, before any subsequent
   BYTES. Recheck on forwarding completion. Cancel an unstarted relay
   request if Y already covers T. Y infers C in order and
   wakes its own funding. Neither side waits for the other to extend.
   An offer already covering T needs no new response. Keep a sent flag
   per leg until the round ends. A change of limiter cannot reset it.
3. On either offer, grant, debit, proven release, forwarding completion
   or funding outcome, recheck under the owning lock and arm the next
   wait atomically. Each deficient owner restores full cover under
   test 1, starts or joins authorized funding, or uses test 3 after a
   definitive shortage to cover at least T. Count only the new
   rounded difference. With an unchanged deficit and a pending event,
   sleep outside the writer. No polling, timeout refresh, duplicate
   presentation, second demand at C or dependency on reverse traffic.
4. Rendezvous answers when the covered minimum reaches T. If a usable
   grant is already queued or in flight, retain that output instead of
   sending a duplicate. Keep the response covered through physical
   admission and settlement. X resumes only on a validated current
   grant at least T. Until then keep the demand with its current owner,
   including during the handoff to a committed reply. A smaller crossing
   15 retains demand and reply coverage even if the end advances. An already
   satisfied crossing 16 creates no new work. Debit each actual control
   once. Only a new frame can change the blocked position.

If any required component cannot reach T with necessary control and no
funding remains, return the retained shortage locally and charged
CLOSE(exhausted) where possible. This also applies at Rendezvous.
Preserve the coarse outcome. Expiry, cancellation, ambiguity, write
failure or seal ends the wait under the original retirement rules.
Late events settle only their own generation. No release on a timeout.

**Why a positive increase is insufficient.** Assume controls and CREDIT
are covered, both Entry accounts bind under test 3 and other funds suffice.

1. At C₀ let X offer C₀+51 and Y offer C₀+52. Send one 51 B frame.
   Now C = C₀+51. X has zero left and Y has one byte.
2. E(51) = 279, E(52) = 285 and E(1) = 6. Each Entry debits 51+76 =
   127 B. After settlement X frees 279−127 = 152 B and Y frees
   285−127−6 = 152 B. This is released slack, never a refund.
3. X can now offer C+27 for E(27) = 148 B. The old Y offer makes
   the minimum C+1. Clearing demand here would strand X. If X's 14
   precedes its 16, retain the increased minimum and process the 16.
   If 16 arrives first, Y already needs a request even while X is
   lower. X's later 14 changes the limiter without a second request.
4. Y can offer C+28 for E(28)−E(1) = 154−6 = 148 B. Either order
   yields C+27, sufficient for a frame. If Y's update arrives before
   X's, the minimum stays C until X advances. If an update crosses a
   request, reuse its coverage. Withhold new DATA throughout the wait.

Check residual grants 0, 1 and 16 (still pending), 17 (one body byte)
and 18 (two). Exchange roles, delay the last ACCEPT past subscription,
repeat unchanged offers, exhaust one required account and seal before
reply. Require one transition to usable credit or a terminal outcome, no
second grant for the same end and no discarded or duplicated hold.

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
