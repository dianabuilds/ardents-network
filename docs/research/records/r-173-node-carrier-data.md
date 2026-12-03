---
id: R-173
title: Dedicated Node Carrier data path
status: decided
owner: Product Owner and Codex
started: 2026-12-01
reviewed: 2026-12-01
---

# R-173 — Dedicated Node Carrier data path

## Decision this unlocks

Determine whether to replace the shared Node Carrier data path for a paid
Forwarding child. The [protected Route protocol](../../technical/protected-route-protocol.md#flow-control-and-scheduling)
assigns each ordinary lane a 64 KiB window and returns credit as the receiving
lane drains. The [Network](../../technical/successor-network-state.md#contracts-for-subsequent-domain-replacements)
and [Route migration](../../development/route-migration-contract.md#r05-preserve-authority-bytes-and-failure-ordering)
contracts require fresh authority at admitted effects. [ADR-0135](../../adr/0135-continue-byte-transfers-across-admitted-connections.md)
keeps the healthy Service flow on its original authenticated path. This work
concerns hop-local scheduling below the role and Service TLS sessions.

## Hypothesis and criteria

Native backpressure can replace the added ARDP queue and CREDIT exchange on a
dedicated, bounded Node stream. Compare the maintained Node multiplexer with a
test Carrier that transports the same canonical BYTES records after admission.
The test checks the original signed State before each output and before
publishing each full input. Withhold the last byte of one record, remove clock
evidence, then complete the physical read. Refusal must precede delivery and
debit. Successful runs require exact length, SHA-256 and directional EOF.
Interpret normalized speed only when before/after direct controls and the
median controls across the two arms differ by at most 10%.

## Evidence

**Sourced fact.** QUIC gives each stream and its connection separate flow
limits. The libp2p connection specification uses native transport streams
when available and negotiates a multiplexer for other transports. These supply
transport precedents. Ardents retains its own role insulation and
authorization. Sources checked 2026-12-01.
[RFC 9000 §4](https://www.rfc-editor.org/rfc/rfc9000.html#section-4)
· [libp2p connection specification](https://github.com/libp2p/specs/blob/master/connections/README.md).

**Measurement.** The [experiment](../../../experiments/r-173-node-carrier-data/README.md)
compares one Node leg over real, mutually authenticated TCP/TLS and native
QUIC. Each mode has direct protected socket controls. Each Carrier runs A/B/B/A
with one immutable payload and a real retained signed State. The fixture
supplies the local lane admission. The paying Admission and Hosting owners
and the higher Route, role TLS and Service flows require an integrated proof.

| Environment | Carrier | Payload per arm | Multiplexer | Dedicated stream |
| --- | --- | ---: | ---: | ---: |
| macOS arm64, local sockets | TCP/TLS | 33 MiB | 35.33 MiB/s | 56.12 MiB/s |
| macOS arm64, local sockets | QUIC | 33 MiB | 30.64 MiB/s | 45.40 MiB/s |
| Physical Linux amd64, Docker loopback, 12 ms egress delay | TCP/TLS | 8 MiB | 1.97 MiB/s | 28.35 MiB/s |
| Physical Linux amd64, Docker loopback, 12 ms egress delay | QUIC | 8 MiB | 1.71 MiB/s | 2.38 MiB/s |

**Measurement.** The physical namespace used a 500 Mbit/s rate and netem
reported zero drops. Direct TCP/TLS ranged from 27.44 to 32.92 MiB/s. Three of
four TCP/TLS pairs exceeded the drift bound. The absolute TCP/TLS intervals
were 1.9476–1.9975 and 27.4285–29.2702 MiB/s. The stable QUIC direct controls
ranged from 2.3381 to 2.4342 MiB/s with the same fixed 64 KiB flow windows
as the two candidates. The dedicated stream used 515 BYTES, zero CREDIT
and 1,032 fresh observations per 8 MiB. The multiplexer used 667–684 BYTES,
154–170 CREDIT and 1,643–1,709 observations. The clock-loss refusal passed on
physical Linux and in six macOS race-detector repetitions. The native
verification snapshot was `621718850d914ea1c46db8fea449af82ef447642`,
with binary SHA-256 `12beb9188ca06162e1e5a04f140674a6e886d0b6d4fbc4cefc92a85f7c24d984`.

**Inference.** The added ordinary lane window and CREDIT round trips can
dominate TCP/TLS on a delayed Node hop. For QUIC, removing that second credit
exchange leaves the same native stream and connection window as the direct
control.

**Measurement.** The integrated TCP/TLS prototype gives one paid Forwarding
or JOIN child exclusive ownership of a Node Carrier. It retains signed State
observations, original role TLS, Admission spend and Hosting release. This
prototype passed the paired JOIN on physical Linux with TCP/TLS and the
existing QUIC path. Its original late-State refusal and joined resource return
also passed focused race tests. The verification snapshot was
`ae2782b7d2df227d230a8805537a9a5dcf695340`.

On the same pair of x86-64 Ubuntu QEMU guests, with 12 ms egress delay and a
500 Mbit/s rate limit per guest, the installed TCP/TLS file gave these results:

| 33 MiB installed file | Body | Direct TCP before / after | Share of direct TCP |
| --- | ---: | ---: | ---: |
| Maintained Node Carrier | 0.958 MiB/s | 21.78 / 22.66 MiB/s | 4.31% |
| Dedicated Node Carrier | 0.921 MiB/s | 21.54 / 22.51 MiB/s | 4.18% |
| Dedicated Node Carrier, interrupted | 0.944 MiB/s | 22.60 / 23.02 MiB/s | 4.14% |

All three arms verified 34,603,008 bytes, SHA-256, withdrawal and zero retained
Hosting reserve. Each healthy arm used two original JOIN admissions and four
same-channel refills. In the interrupted arm the fixture joined the original
Rendezvous and restarted the same duty after live traffic. The file completed
with two original and two replacement JOIN admissions, following a 3.335 s
pause after 16,613,376 delivered bytes. Node receiver processes shared the
reader guest in this fixture. The configured inter-guest delay applied
between the Endpoint hosts. The isolated, delayed Node hop and the installed
journey therefore exercise different topology. The installed experiment
measured TCP/TLS only.

## Recommendation

Replace nested forwarding of Service ciphertext across the complete Route.
Keep the original role connections for authenticated setup, refill and
terminal exchanges. Forward the Service TLS bytes through a bounded data
association on each authenticated adjacency. Each node joins its two
adjacent associations and charges its original admitted role for actual
wire bytes. The delivery and replay protocol stays at the Service endpoints.

The isolated Carrier change improved a delayed Node hop and failed to lift
the installed file rate. That result directs the redesign at the full
Route data path. Tor's circuit control provides a precedent for using
measured RTT and local queue pressure. The final route still needs measured
capacity bounds, synchronous refusal and release after joined retirement.
[The Tor congestion-control specification](https://spec.torproject.org/tor-spec/congestion-control.html),
checked 2026-12-01.

### Complete fixture data path

**Measurement.** A follow-up put one authenticated Service TLS and the
production record codecs, delivery receipts and replay ledger above five
relays and six independently authenticated adjacent links. The credited arm
used the current Node framing session on each link. The other arm used one
bounded, 32 KiB native data record with no relay CREDIT per link. Both arms
used full signed State observations at complete input and before output.
The first candidate reused the smaller ARDP frame and split an encrypted
Service TLS record at every hop. Allowing a full ciphertext record to pass
each relay reduced that repeat work.

On the physical Linux amd64 `lab-1` container, native TCP/TLS and QUIC used
unshaped loopback. Each arm delivered 33 MiB with matching SHA-256 and
authenticated Terminal receipts. The comparison used A/B/B/A per Carrier:

| Carrier | Credited path | Native flow | Relative change |
| --- | ---: | ---: | ---: |
| TCP/TLS | 24.12 MiB/s | 29.67 MiB/s | +23.0% |
| QUIC | 18.69 MiB/s | 27.52 MiB/s | +47.2% |

Each transfer had one-hop protected controls before and after. They ranged
from 362.47 to 693.53 MiB/s for TCP/TLS and 115.49 to 172.39 MiB/s for
QUIC. Six of eight brackets exceeded 10% drift. The comparison supports
the absolute measured five-relay results. It does not provide a stable
normalized comparison to a direct route. The new path produced about
19,000 data records rather than 26,000–27,000, no relay CREDIT rather than
5,577–5,749 and about 38,000 signed observations rather than 63,500–65,300.
Both QUIC arms and the direct protected control used the same fixed 64 KiB
native window limits.

**Measurement.** The recovery oracle closed the original physical TLS
socket or the whole QUIC connection at the third relay after 16 MiB of
application delivery. After joining the actors, the replacement used the
same pinned Service key, original continuity key and a fresh TLS exporter.
The real ledger accepted the peer's confirmed offset of 16,809,984 bytes.
The file completed with the exact 34,603,008 bytes and SHA-256 for both
Carriers. A separate TCP test removed real clock evidence after relay input
and before output. The relay published zero held bytes and joined the old
path. Two smaller macOS runs with the race detector passed the same oracles.
Verification archive `f6b7d34cce94571de864c166fbf472dce36cd898`.

**Inference.** The gain on both Carriers justifies testing this architecture
with genuine paid Route and Endpoint roles. Keep protected role TLS for
control. Bind each adjacent data stream to one finite, already admitted
local reservation before handing off bytes. Keep refill, joined retirement
and timely revocation independent of a blocked data write. A Node gets no
end-to-end offset or new path identity. The fixture supplies peer pins and
setup. It does not qualify real Admission or Hosting, installed Endpoint
authentication, the role separation claim, or a production wire format.

### Paid Route and installed Endpoint integration

The next prototype kept the original inner role TLS, Service TLS and delivery
ledger. A separate experimental ALPN negotiated 32 KiB frames on admitted
Forwarding and exclusive Node channels, with native backpressure on exclusive
Node channels for TCP/TLS and QUIC. Paired JOIN selected native backpressure
only when both peers held their original 256 KiB receive offers and frame
staging. Shared Forwarding kept its receive credit and separate control
capacity. The original admission, refills, effect-time State observations,
traffic accounting and physical retirement held the same authority and bounds.

**Measurement.** On the physical Linux amd64 `lab-1` container the exact
verification source `738c11a27a9d49ed094deb3994b6067dd1037f54` passed paid
encrypted JOIN and sibling survival after prefix close on both Carriers. This
verified actual Admission and Hosting in a Route scenario. The installed file
suite ran separately in two Ubuntu amd64 QEMU TCG guests with 12 ms and
500 Mbit/s on each inter-guest egress and Node processes on the Reader guest.
The whole installed series used Endpoint SHA-256
`9a9c58246fe709aab88612bcd7d3fc9713d55627cb5e02baa14a49784b476ad2`.

| Installed 33 MiB file | Useful body | Direct before / after, same Carrier | Useful share |
| --- | ---: | ---: | ---: |
| Prior maintained TCP/TLS | 0.958 MiB/s | 21.78 / 22.66 MiB/s | 4.31% |
| Experimental TCP/TLS | 1.075 MiB/s | 22.32 / 22.86 MiB/s | 4.76% |
| Experimental TCP/TLS, physical interruption | 1.026 MiB/s | 20.11 / 22.11 MiB/s | 4.86% |
| Experimental QUIC | 0.771 MiB/s | 12.683 / 13.475 MiB/s | 5.90% |
| Experimental QUIC, physical interruption | 0.774 MiB/s | 13.227 / 12.923 MiB/s | 5.92% |

Both healthy transfers had one paired JOIN, four refills, exact length and
SHA-256, authenticated completion, withdrawal and zero remaining JOIN reserve.
Both interruption arms closed and joined the original Rendezvous, restarted
the same duty, and opened one replacement pair. The bodies include gaps of
3.106 s for TCP and 3.516 s for QUIC after 16,662,528 useful bytes. Both files
remained exact and the JOIN reserve was zero after withdrawal. The candidate
recorded wide writes and confirmed native mode on the real paid JOINs. First
byte on the healthy path took 4.836 s for TCP and 5.896 s for QUIC. The matched
TCP before/after comparison gained 12.2% in absolute speed or 10.4% after
normalization. Direct TCP bracket means differed by 1.7% across the two boots.
The earlier installed QUIC build had an unstable direct bracket, so it
supplies no matched before value for this comparison. The native lease and
both QEMU guests were released after their suites ended.

**Inference.** Widening frames and removing redundant credits from the paid
segments leaves the installed protocol an order of magnitude away from direct
transport. At the observed inter-guest RTT of about 26.9 ms, the 80% TCP
target requires about 497 KiB in flight before relay work and ACK batching.
The current 256 KiB Service replay window cannot sustain that target on this
pair under a delivery-ACK clock. Increasing the cap alone previously failed
to accelerate the slower route. QUIC's fixed 64 KiB receive allowance can
also constrain a delayed hop. QUIC advertises both connection and stream flow
limits, which must have actual memory backing. [RFC 9000, flow control](https://www.rfc-editor.org/rfc/rfc9000.html#section-4).

The next candidate keeps the protected role channels for setup, admission,
refills and retirement. It binds the admitted data path to each adjacent
peer's exact live local reservation so only the ordered Service ciphertext
traverses it. Keep control progress independent of a blocked data writer.
Design both Carrier receive bounds and the Service delivery window for the
measured path, with bounded memory and exact joined return. The path change
needs a distinct negotiated profile and a role-field privacy oracle. Changing
the unit for repeated Network observations also needs an explicit design for
external state loss and stale trusted time, alongside the original local
revocation and physical join. The current RuntimeWitness supplies no accepting
authority for that change.

### Payload separated from role control on native links

The next prototype bound a separate one-MiB payload window to an admitted
adjacent lane. The receiver reserved its storage before acknowledging the
binding. Payload and its credit used the original role's byte allowance.
When the window filled, the writer waited outside the Carrier scheduler and
the original control channel progressed in both directions. A held physical
read retained its reservation across revocation and published no bytes.
Tests also verified that a write exceeding the original allowance emitted no
payload and caused no extra debit.

On an Apple M4 Pro host, three native links and two relays forwarded one
end-to-end TLS stream over loopback. Every arm transferred 33 MiB with
matching SHA-256 and a protected receipt. The comparison bracketed each
transfer with one-link protected controls using the same native Carrier.

| Carrier | Three-link body median | Median share of paired direct protected control |
| --- | ---: | ---: |
| TCP/TLS | 707.28 MiB/s | 60.56% |
| QUIC | 69.87 MiB/s | 59.93% |

Direct control drift stayed below 4%. The fixture supplied role admission and
adjacent relay selection. The result covers the payload mechanism, physical
Carriers and shutdown. Installed qualification still needs the original paid
Forwarding and JOIN owners, durable State checks and Service recovery.

### Binding on a paid Entry–Interior adjacency

The next experiment negotiated 64 KiB for each original Forwarding control
window before token presentation and spend. This made space for a separate
one-MiB payload window and its staging within the existing Prefix budget.
The receiving Interior borrowed the payload allowance from its exact paid
role. Component tests denied a foreign payer, exhausted allowance, an
unmatched relay, and delivery after revocation during physical input. The
paying role joined that input before returning its original reservations.

The first physical run bound three adjacencies in the two-Endpoint JOIN
fixture. The Publisher opens a Source Prefix as well as its Responder Prefix,
so early allocation reserved data on an unused path. The corrected prototype
requests the binding only when the Interior authorizes the JOIN opening.
Entry reserves the body window before acknowledging that request.

On Linux amd64 `lab-1`, verification archive
`e16995bd4deac4c1db72c57b70e37f52094baa17` observed exactly two bindings and
zero retained Hosting reservations after the original encrypted JOIN, for
both TCP/TLS and QUIC. The independent sibling survived prefix closure in
both cases. The fixture still sent its body through the installed role
stream. This result verifies genuine admission and the physical handoff to
the paid Entry–Interior adjacency. The separated data path still needs the
original Rendezvous pairing and the endpoint's Service attachment.

### Matched Rendezvous ownership

The next profile attached both protected Interior–Rendezvous data lanes
to the original matched JOIN pair before returning the pair result. Each
side used its own existing byte ledger, deadline and currentness check.
A held-reader race test required revocation to deny subsequent delivery
and retain the JOIN until its selected physical input returned. The
test also rejected a lower lane owned by another role and checked the
original JOIN debit and zero residual Carrier memory.

The Linux amd64 archive `ef0596920bc27bd8f2c0d62408ae20b722919d9c`
passed the encrypted paid JOIN and release on TCP/TLS. On QUIC, the
paid pair bound both sides and exchanged the fixture's protected payload.
One endpoint then received unexpected EOF during record-owner retirement.
Independent prefixes survived adjacent prefix closure on both Carriers.
The archive used the original role stream for its application body.

The retirement path stopped the entire native Carrier at the same point as
the JOIN payload seal. That can cut off original terminal bytes still in
reliable transport output. The follow-up makes the physical stop conditional
on an outstanding native input borrower. With no native input retained, the
JOIN still joins its selected writes while the original Carrier retains
responsibility for terminal delivery.

The complete prototype sends the Service TLS body through all six paid
adjacencies on a fresh paired route. The receiver side refuses body frames
on terminal control in this arm. The experiment has one native association
on each original Prefix. The product Prefix can retain multiple JOIN
acquisitions, so product adoption needs separate bounded association
ownership for each attachment and explicit compatibility.

### Complete paid protected body on physical Linux

The original protected terminal exchange passed on TCP/TLS and QUIC after
the exact native-reader retirement change. The full body scenario then
found that the explicit JOIN composition omitted its original Hosting
refill handler. The maintained composition now supplies it, with the same
reserve and release order as the installed Endpoint. The trial used three
genuine tokens per duty from one allowed 30-token batch. The 33 MiB body
can cross the existing 16 MiB low watermark twice.

On physical `lab-1` amd64 using container loopback, archive
`3f729ed821adbb640016d4851809acb262bbad20` transferred 34,603,008 bytes
with identical expected SHA-256 over the complete paid path on both
Carriers. TCP/TLS delivered 49.356 MiB/s, with direct protected controls
530.057 and 727.546 MiB/s. That TCP/TLS bracket exceeds the drift bound.
QUIC delivered 24.636 MiB/s, with controls 139.577 and 132.639 MiB/s
(18.1% of the direct mean). On both Carriers the second holder subsequently
reported unexpected EOF while waiting for JOIN retirement. The figures
measure the body and neither arm qualifies as completed installed delivery.

The next archive, `8ad32010629cf10390a66b30ff2537c26a6d21d2`, left
closing to the authenticated role control pumps. The forwarding role
joined its payload relay after control retirement. Both Carriers then
passed on `lab-1` with 33 MiB, the expected SHA-256, one original paired
JOIN, normal half-close and close, and zero retained Hosting reservations.

| Carrier | Paid protected body | Direct before / after (MiB/s) | Share of direct mean |
| --- | ---: | ---: | ---: |
| TCP/TLS | 60.927 MiB/s | 795.326 / 724.266 | 8.0% |
| QUIC | 26.262 MiB/s | 122.141 / 124.736 | 21.3% |

These are physical Linux container-loopback measurements of the paid
protected stream. The fixture authenticates the end-to-end TLS peers and
checks the digest. It does not exercise installed file publication or
logical Connection recovery. Direct controls use one protected transport.

On the Ubuntu x86-64 QEMU pair, the preceding full-path build negotiated
the paid bindings and opened the installed authenticated Service stream.
The Reader's connection record loop then waited for its first application
record. The CLI emitted zero file bytes during that wait. A diagnostic
interruption of the Reader captured this stack. The direct TCP run before
the transfer delivered 21.78 MiB/s. There is no paired after-control for
that arm. An instrumented run captured the sender from its own installed
Publisher journal. Publisher received the authenticated end of the empty
request and failed on the first 48 KiB Data record. The native stream had
advertised its 32 KiB hop-frame limit as the TLS write capacity. The original
JOIN already reserved a 64 KiB TLS batch, and the stream can split that batch
across adjacent frames.

Archive `c632db5dc6d7b03ccce6d9cb028ff39fa8682595` returns the original
TLS batch capacity and verifies the actual first 48 KiB Data record through
the production wire writer and TLS batching code before transferring the
33 MiB body. Both Carriers passed the entire sequence and the previous
closure and Hosting checks on `lab-1`. TCP/TLS reached 52.464 MiB/s with
direct controls 695.273 and 519.579 MiB/s, an unstable bracket. QUIC reached
28.122 MiB/s with stable controls 127.808 and 126.190 MiB/s, or 22.1% of
the direct mean.

With that batch fix, the installed TCP/TLS Endpoint on the Ubuntu QEMU
pair published and read the exact 34,603,008-byte file and verified
SHA-256. It used two original JOIN admissions and four live JOIN refills,
then withdrew, closed and released every Hosting reservation. The measured
body was 24.477 s, or 1.348 MiB/s. Its direct TCP controls were 23.48 and
23.59 MiB/s, for 5.72% of their mean. The earlier maintained Endpoint
delivered 0.958 MiB/s at 4.31% of its own paired direct control on the
same guest topology. These runs used separate boots and compare observed
body rate and normalized rate across those boots.

The experimental one-association recovery variant sealed the original
data-bearing Prefix on a failed attachment and left reacquisition with the
retained Source and Responder. The separate QEMU loss test delivered
16,662,528 bytes and restarted the same original Rendezvous duty after
closing it. Recovery stopped before a replacement paired JOIN formed.
Direct controls were 22.21 and 22.46 MiB/s. This run does not qualify for
resume or complete-file throughput. Both guest processes and ports closed.

The stage-instrumented repeat confirmed the first refusal on Reader.
Each of the three replacement proposals stopped while reopening the
Source Prefix because it had no remaining Forwarding token for that
original leg. None could reach a new paired JOIN. The new data path should
retire the failed JOIN's individual attachment and preserve the admitted
Forwarding Prefix for other uses and the next authenticated attachment.
Replacing the whole Prefix for each JOIN failure adds a dependency on
fresh Forwarding stock to recovery.

### Rebinding a JOIN on retained Forwarding

Experimental revision `4afd9925c69d182ac5fad4fb64a49984f84445ee` gives each
adjacent association a local identifier and an ordered retirement exchange.
The receiving owner returns the previous window after its readers and
writers join. A relay may retain one early proof for the next association,
and acknowledges it only after it owns both relay sides. The prototype
supports one active native association per original Prefix. Component race
tests exercised replacement on the same control lanes, delayed physical
input and a next proof arriving before the previous relay had completed.

The same installed binary ran both TCP/TLS cases on one Ubuntu x86-64 QEMU
pair with 12 ms egress delay in both directions. Both files contained
34,603,008 bytes with the expected SHA-256. Both completed authenticated
delivery, withdrawal and shutdown with no retained JOIN Hosting reserve.

| Case | Body duration | Useful rate | Direct TCP before / after | Share of direct mean | JOIN admissions |
| --- | ---: | ---: | ---: | ---: | ---: |
| Original channel throughout | 24.559 s | 1.344 MiB/s | 23.65 / 23.23 MiB/s | 5.73% | Two original |
| Rendezvous stopped and restarted | 25.313 s | 1.304 MiB/s | 22.12 / 21.40 MiB/s | 5.99% | Two original, two replacement |

The fault closed the actual original Rendezvous before restarting the same
duty. The longest delivery gap was 3.319 s, after 16,662,528 delivered bytes.
The replacement verified the original Service identity and the complete file
arrived through the original CLI invocation. The test counted terminal JOIN
admissions and did not independently count Forwarding Prefix openings. The
original source and responder paths still own recovery if a Forwarding
physical link itself fails. Installed endpoint SHA-256
`9a69115009c83a64bc5b261365e57e514b2bb3e4ef1e7e486c1fe652aa87ad05`.

### Same-host-pair comparison with the complete file

One Ubuntu QEMU boot used the same two guests, receiving roles, signed
Network, TCP/TLS Carrier, network delay and deterministic bytes. The
installed arm used the original Endpoint artifact. The comparison arm
used independent genuine Admission holders and sent the bytes through
mutually authenticated TLS over one paid JOIN pair. Both arms verified
34,603,008 bytes and the same SHA-256, two original JOIN admissions,
four refills and zero retained JOIN Hosting reservation. The individual
role selections could differ within the same fixture topology.

| 33 MiB arm | Body duration | Useful rate | Direct TCP before / after | Share of direct mean |
| --- | ---: | ---: | ---: | ---: |
| Installed file | 26.297 s | 1.25 MiB/s | 22.38 / 22.54 MiB/s | 5.58% |
| Paid protected JOIN | 6.776 s | 4.87 MiB/s | 22.79 / 23.03 MiB/s | 21.26% |

The protected-only body rate was 3.88 times the installed rate. The direct
means differed by 2.0%, and each bracket was stable. This comparison
places a substantial part of the elapsed difference above JOIN. It does
not attribute that difference to one particular Service Connection loop,
Publication or local adapter. The earlier installed stdin/file comparison
found nearly equal rates, and repeated State observations remain costly
even in the protected-only path.

Process-local counters in the controller recorded 41,883 Network State
observations and 8,846 native physical writes across file setup and body.
Their cumulative durations were 25.926 and 11.546 s. The protected body
recorded 26,378 and 5,357 with cumulative durations 43.898 and 5.037 s.
Counters include concurrent goroutines, exclude the installed Endpoint
subprocesses and cover different phase envelopes. Their sums cannot be
used as shares of elapsed time. The failure of the first comparison
occurred while opening an absent fixture holder root, after the complete
file and before the protected stream. The second run created the private
holder roots and both arms completed.

### Service replay capacity on the native Route

Both installed variants retained the same circular ledgers, Service record
grammar, 64 KiB acknowledgement threshold and experimental Route. The
only transfer change was the queue capacity from 256 KiB to 4 MiB. On
one Ubuntu QEMU boot, each variant passed the 34,603,008-byte SHA-256,
two original JOIN admissions, four refills and joined reservation checks.

| Replay and receive capacity | Body duration | Useful rate | Direct TCP before / after | Share of direct mean |
| --- | ---: | ---: | ---: | ---: |
| 256 KiB | 25.303 s | 1.30 MiB/s | 22.30 / 21.39 MiB/s | 5.97% |
| 4 MiB | 17.830 s | 1.85 MiB/s | 21.29 / 23.10 MiB/s | 8.33% |

The larger capacity increased the body rate by 42%, about 40% after
normalization against the paired direct controls. Publisher wait for
replay space fell from 19.159 to 8.624 s, and its record writer's idle
time fell from 13.731 to 0.744 s. Both sent 704 Data records and received
352 cumulative ACKs. The largest unacknowledged backlog grew from
245,760 to 4,177,920 bytes, within one Data record of their respective
bounds. The mean time from starting a record write to committing its
cumulative acknowledgement rose from 160 to 1,166 ms while more data
remained in flight. These process-local intervals overlap other work.
The greater capacity proves a bottleneck on this Route and exposes
the remaining processing cost. The 4 MiB setting is an experimental
parameter for both ledgers. Original cancellation, memory and recovery
limits remain part of any integrated change.

With this ledger, the same 256 KiB cap covers data accepted from the
Application, including bytes still awaiting the peer's receipt. The
two 12 ms egress delays alone cap this mechanism at about 10.4 MiB/s,
even with instantaneous Endpoint and relay processing. The 80% goal on
this pair requires about 18 MiB/s. The [V1 queue requirement](../../product/functional-map.md#accepted-requirements-registry)
caps locally queued data at 256 KiB per Connection and direction. A
design for the speed goal needs an explicit budget for replay of data
already sent, separate from admission of queued Application data, or a
revised product ceiling.
TCP models sent and acknowledged offsets independently. QUIC explains
the throughput consequence when available credit is smaller than the
bandwidth-delay product. [RFC 9293 §3.4](https://www.rfc-editor.org/rfc/rfc9293.html#section-3.4)
· [RFC 9000 §4.3](https://www.rfc-editor.org/rfc/rfc9000.html#section-4.3).

### Sender replay capacity with a fixed receive queue

One QEMU boot compared the readiness rewrite in both arms on the
same experimental Route. The only transfer change widened the continuous
sender from 256 KiB to 4 MiB. Both used 256 KiB receive queues, the same
record format and the same cumulative acknowledgement threshold.

| Send replay capacity | Body duration | Useful rate | Direct TCP before / after | Share of direct mean |
| --- | ---: | ---: | ---: | ---: |
| 256 KiB | 23.939 s | 1.38 MiB/s | 23.59 / 23.05 MiB/s | 5.91% |
| 4 MiB | 17.256 s | 1.91 MiB/s | 23.49 / 22.32 MiB/s | 8.35% |

Both arms completed the entire 34,603,008 bytes, verified the SHA-256,
withdrew the file, closed the two original JOIN admissions with four
refills, and retained zero Hosting reserve. The body rate gained 38.7%
and the paired control share gained 41.2%. Publisher replay-space wait
fell from 18.919 to 9.148 s and writer idle from 13.235 to 0.996 s.
Reader receive-capacity wait was zero in both arms. Publisher still wrote
704 Data records, and the cumulative time spent writing them increased
from 9.159 to 14.675 s. The sender reached 4,177,920 unconfirmed bytes
and mean write-to-acknowledgement rose from 156 to 1,121 ms. This arm
qualifies the sender as the source of the measured window effect.
The 4 MiB sender remains an experimental artifact. The local race test
also verified the fixed capacity, backpressure and exact authenticated
replay offset. Both QEMU guests exited and released their test ports.

Endpoint SHA-256
`6ea284fadf0bfc8f03a4d31e6d474d401abfdd1df3ba763a014f65e3ff8fc77a`.

### Separate application and replay bounds in the maintained Endpoint

The maintained sender now tracks first physical send separately from the
current Attachment cursor and the peer's acknowledged offset. It keeps
the 256 KiB unsent Application limit and acquires an expanded replay
reservation only at backpressure. The original Reader or Publication
owns the aggregate limit. Replacement retains the reservation and the
original byte history. Final joined retirement drops the buffers and
returns the capacity. Tests exercised wrapped replay, failed physical
completion, exact continuation, exhaustion and joined release.

The Endpoint built directly from the working tree used the maintained
TCP/TLS Route on Ubuntu QEMU. Both installed cases verified 34,603,008
bytes and SHA-256, one Reader invocation, withdrawal and zero retained
Hosting reserve.

| Case | Body duration | Useful rate | Direct TCP before / after | JOIN admissions |
| --- | ---: | ---: | ---: | ---: |
| Original channel throughout | 31.631 s | 1.04 MiB/s | 10.49 / 10.84 MiB/s | Two original |
| Rendezvous stopped and restarted | 32.908 s | 1.00 MiB/s | 10.79 / 10.77 MiB/s | Two original, two replacement |

The healthy stream used four in-place refills. The interruption caused a
3.306 s delivery gap after 16,613,376 bytes. Both guests and test ports
closed. The direct controls were stable within this boot and roughly half
of the earlier 21–23 MiB/s brackets. This result establishes maintained
functionality and one within-boot control ratio. It gives no causal
speed comparison with an earlier boot.

A separate repeat changed host CPU load while using the same QEMU pair,
direct TCP code, 33 MiB payload and verified digest. The four idle samples
were 22.72–23.17 MiB/s. Four loaded samples were 9.74–13.15 MiB/s.
Returning the host to idle restored the baseline. The slow installed boot
lacks matching CPU pressure samples. Direct TCP therefore brackets each
body test on its own boot.

The identical Endpoint binary on a separate Ubuntu QEMU boot used a
signed fixture selecting QUIC. Installed delivery took 42.241 s
(0.78 MiB/s). Direct QUIC transferred the same size in the same direction
at 12.249 and 13.043 MiB/s before and after, giving 6.18% of the direct
mean and a 6.48% bracket drift. Both direct controls verified their
payload digests. The installed file verified 34,603,008 bytes and SHA-256,
two original JOIN admissions, four refills, withdrawal and zero retained
Hosting reserve.

Endpoint SHA-256
`31f10678d2e64172b6f229c4845f775634f777c275b5e92e13a8b2ed8b1ab2e2`.

The same maintained Service changes on the experimental adjacent Route
retained the measured replay-window benefit. The healthy QEMU file took
17.839 s (1.85 MiB/s) at direct TCP 22.04 / 22.37 MiB/s. This was 8.33%
of direct, compared with the earlier artificial sender-window arm's 8.35%.
It verified the 33 MiB and SHA-256, the original pair, four refills and
zero retained Hosting. The Publisher retained up to 3,981,312 bytes
awaiting acknowledgement. Its single writer spent a cumulative 15.338 s
writing the 704 Data records and 0.816 s idle. That shifts the throughput
question to the write path below the Service writer.

The actual Rendezvous stop and restart on the same artifact also passed.
It retained one Reader invocation, delivered the complete digest-checked
file after a 3.380 s gap at 16,662,528 bytes and recorded two original
and two replacement JOIN admissions with zero retained Hosting. The body
took 18.926 s (1.74 MiB/s), with direct TCP 21.54 / 22.42 MiB/s.
The Publisher retained 3,194,880 bytes when Service entered recovery.
The writer exposed 706 Data records over both Attachments, and the Reader
accepted 704 Data records for the exact file. Both guests and all test
ports closed. Instrumented Endpoint SHA-256
`3e266e556b62541400224442b49c6b3b3665b8d3c9fafa0d8c6167c1847cc391`.

### Repeated JOIN observation at TLS write completion

An A/B on one Ubuntu QEMU boot used the same experimental Route and
maintained replay bounds. The changed arm relied on the original JOIN's
full observation after a complete TLS batch and still checked the exact
local JOIN fence and fresh Instance custody before returning. Reads and
failed writes used their usual observations.

| 33 MiB installed file | Body duration | Useful rate | Direct TCP before / after | Share of direct |
| --- | ---: | ---: | ---: | ---: |
| Repeated outer observation | 17.839 s | 1.850 MiB/s | 22.80 / 23.58 MiB/s | 7.98% |
| One full observation after physical write | 18.074 s | 1.826 MiB/s | 23.60 / 22.99 MiB/s | 7.84% |

Both runs verified 34,603,008 bytes and SHA-256, two original JOINs,
four in-place refills, withdrawal and zero retained reserve. Publisher
wrote 704 Data records in both arms and spent 15.094 and 15.496 s in
those writes. The changed arm also delivered the exact file through a
Rendezvous stop and restart, with a 3.327 s gap after 16,662,528 bytes,
two original and two replacement JOINs and zero retained reserve. It
delivered 1.732 MiB/s against direct TCP 22.95 / 23.55 MiB/s. Both
guest processes and test ports closed. The speed result leaves the
maintained Attachment's full observations in place.

### One native frame for a complete JOIN TLS batch

The experimental adjacent Route raised only its paid data frame bound
from 32 to 64 KiB, the original JOIN TLS batch limit. Each hop can receive
and forward a complete 48 KiB Service Data batch without splitting it
solely at its frame bound. The frame and relay staging buffers retain
their own charged capacity. The association's one-MiB flight limit,
fresh authority checks, wire debit and joined release use the same paths.
The variant has a distinct experimental ALPN. A focused race test verified
one physical charge for a full batch. The original full-window and
borrowed-input revocation tests also passed.

The same Ubuntu QEMU boot used the maintained replay bounds in both
installed variants. Both verified the 34,603,008-byte SHA-256, two original
JOINs, four live refills, withdrawal and zero retained Hosting reserve.

| Native frame bound | Body duration | Useful rate | Direct TCP before / after |
| --- | ---: | ---: | ---: |
| 32 KiB | 18.431 s | 1.790 MiB/s | 20.33 / 22.59 MiB/s |
| 64 KiB | 16.623 s | 1.985 MiB/s | 20.92 / 22.94 MiB/s |

The absolute body rate increased 10.9%, below the 15% experiment
threshold. The baseline's direct bracket differed by 11.1%, outside
the 10% limit. Publisher spent 15.720 and 11.824 s writing 704 Data
records in the two arms. Its writer-idle intervals rose from 1.022 to
3.057 s, so the body absorbed less gain than the sender's write time.
Time to first file byte remained about 4.88 s in both arms.
Instrumented Endpoint SHA-256
`56a34ef81604a974ba797cdf4e0da659a85b9b9854884d902e8f6e4b6f654a50`.

After the original Rendezvous was stopped and restarted, the 64 KiB
arm delivered the same 33 MiB and SHA-256 through the original Reader
invocation. The delivery gap was 3.226 s after 16,662,528 bytes. The
body reached 1.843 MiB/s against direct TCP 22.82 / 22.64 MiB/s, with
two original and two replacement JOINs and zero retained Hosting reserve.

On physical Linux `lab-1`, both arms ran in the same container on
loopback. The protected fixture wrote every Data record through TLS and
checked its offset, total 33 MiB, SHA-256, terminal close and joined
Hosting release. It exercised both Carriers over the same paid Route.

| Carrier | 32 KiB protected body | 64 KiB protected body | Direct protected controls, 32 KiB / 64 KiB arms |
| --- | ---: | ---: | --- |
| TCP/TLS | 46.603 MiB/s | 62.856 MiB/s | 741.395, 755.072 / 754.506, 679.346 MiB/s |
| QUIC | 28.257 MiB/s | 27.860 MiB/s | 131.116, 131.801 / 121.416, 88.459 MiB/s |

The changed physical arm exceeded the direct drift limit on both
Carriers. Its observed protected TCP/TLS rate was 34.9% higher. QUIC
remained in the same range. These are absolute protected body rates
from the container loopback fixture. Both artifacts and the stand lease
were verified and released.

### Independent associations on shared adjacent channels

The next experimental profile gives each registered offer separate credit,
staging, data scheduling and joined retirement on the same authenticated
adjacency. Its receiver verifies the exact association number before reading
the binding proof. The relay matches two adjacent offers under a single
local owner. Each number is scoped to its own lane. A mismatched pair fails
before the relay can borrow either stream. Admission and debit still belong
to the original lane and retained role.

In the component scenario, two live relays share the same two adjacent
Carriers. Each relay uses a different number at each end, and the orders on
the two links differ. Closing the first joins both of its directions. The
second still carries data in the reverse direction over the original
sockets. Separate cases verify cancellation before binding, refusal of an
old number, memory exhaustion and a cancellation while the sibling owns
the physical writer. Started frames keep their original physical bound.

An initial physical run exposed an early assertion in the fixture. The
relay had received the final DETACH while the distant writer was still
returning that write and publishing its own release. The revised test first
checks the relay's two joined reservations, then joins and checks the
distant owner separately. One hundred local race-detector runs passed.

The corrected relay scenario passed 20 repetitions on physical Linux
`lab-1`, with both TCP/TLS and QUIC sockets on container loopback. The
physical verification snapshot is
`ec85678bd036d2a0e8fd2728a63a1fcc2d28cdd2` and its test binary SHA-256 is
`8042ae7e98bf1621aaa564f3ad6e1193fdb47659a170f077b7cca6e35b04f2c3`.

This component proof uses a fixture-owned pairing. The next test moves the
pairing into the signed Prefix and JOIN setup.

### Paid offers in authenticated JOIN setup

In the experimental profile, the Endpoint requests a numbered offer on its
original paid Entry Forwarding lane. Entry prepares a corresponding offer on
its paid Interior lane and returns the Interior reference. The Endpoint
presents that reference inside the authenticated OPEN to Interior. Interior
consumes it once under the matching Forwarding owner and binds the accepted
terminal JOIN. Interior clears the reference before forwarding the canonical
terminal OPEN to Rendezvous. The two numbers are local to their adjacencies.
Data starts after the matching bindings are ready. Authority, origin lane
debit and joined reservation return stay with the existing owners.

The first physical run reached both offers, then failed at a second local OPEN
length check. The corrected code uses the frame validator for that check. The
corrected verification snapshot `b2b724f095edfb7fe7bde5bb54e79e0864853237`
ran on physical Linux `lab-1`. Its `route.test` binary SHA-256 was
`bac947bc99a90e267a5465e56266c82aab4024e1f8a73358164130dfd982f55f`.
On both Carriers two genuine JOIN pairs shared the same Source and Responder
Prefix. After the first closed, the second still delivered its reverse body
and completed a subsequent authenticated exchange on the same association.
Both tests observed four Interior bindings, two Rendezvous pairs and zero
remaining Hosting reservations. The short-body case printed invalid speed
figures because its log used the long-body count without a direct control.
The byte and lifecycle assertions used the actual short body.

The separate physical long-body case sent 34,603,008 bytes on each Carrier
with SHA-256 `dfe1bfa4481cb438a055586178f779050a74c1ffb34dc84f3e1cda04f4a4c768`.
It observed two Interior bindings, one Rendezvous pair and zero remaining
Hosting reservations. The Carriers ran on container loopback.

| Carrier | Paid protected body | Direct protected controls before and after |
| --- | ---: | ---: |
| TCP/TLS | 51.805 MiB/s | 770.051 / 680.096 MiB/s |
| QUIC | 26.537 MiB/s | 116.611 / 117.020 MiB/s |

The TCP/TLS controls exceeded the 10% drift limit. The QUIC protected body
ran at about 23% of its direct control. These figures isolate the protected
Route up to the joined body on physical loopback.

The same experimental profile was then run on two Ubuntu QEMU guests as
an installed file transfer. The healthy TCP/TLS arm verified all 34,603,008
bytes and the expected SHA-256, two initial JOIN admissions, four refills,
CLI completion and zero retained Hosting reserve. The file body took
17.324 s at 1.90 MiB/s against direct TCP at 21.21 and 22.38 MiB/s
(8.74% of the paired control). The Endpoint SHA-256 was
`49a4241083e3569094e95931a47ce6bd4afea3fd231f1c43487dd7926c25069c`.

On a separate boot of the same Ubuntu QEMU pair, the same Endpoint bytes
used a QUIC-only signed fixture. The healthy file body took 26.419 s at
1.25 MiB/s, or 9.45% of the mean of the direct QUIC controls (12.683 and
13.755 MiB/s). Both direct controls verified their 33 MiB digest. The
installed scenario verified its 34,603,008-byte digest, two initial JOIN
admissions, four refills, CLI completion and zero remaining reserve.
Both guests and local test ports closed. The first QUIC attempt failed
before Application work because executable permissions were missing on
the measurement tool and guest participant executable. The repeat kept
the same binary contents and explicitly set the executable modes.

The physical interruption arm stopped the original Rendezvous after a
successful in-place refill and restarted the same duty. The Reader received
16,662,528 bytes before ending at its recovery cutoff. Its first replacement
JOIN timed out; later attempts reported original Source failure. The retained
Publisher journal showed cancellation inside its own replacement JOIN. The
controller saw one additional Interior offer and no second matched pair. This
run established neither exact restored bytes nor zero JOIN reserve. The
guest processes and local test ports closed. Earlier successful recovery
receipts have a different Route and artifact identity.

Two diagnostic runs reproduced the failed offset. The Publisher accepted the
replacement capsule; it failed inside the new paid offer before opening the
terminal role. The retained Prefix, logical caller and setup contexts were
still live. The Reader had already sent its JOIN request and waited for the
second side. The experimental offer used the last data writer's deadline on
the shared Forwarding child. A regression using the same paid child reproduced
`i/o timeout` for the second offer after expiring the previous data deadline.
It passed under the race detector when the offer and its receipt used the
original Forwarding child bound and control output path. Ordinary data still
refused under the expired write deadline.

The corrected experimental Endpoint SHA-256 was
`389389c147c049eeebec1768279b52824ad62da3722c8756742f511fdf02e9d8`.
On Ubuntu QEMU, stopping and restarting Rendezvous after the first refill
caused a 3.240 s gap after 16,662,528 delivered bytes. The original CLI
completed in the same authenticated Connection with all 34,603,008 bytes
and the expected SHA-256. The fixture observed two original and two
replacement JOIN admissions and zero retained Hosting reserve. The body
took 17.831 s including the interruption, at 1.85 MiB/s against direct
TCP at 23.11 and 22.41 MiB/s.

On the same boot the corrected healthy TCP/TLS file completed with the
original two JOIN admissions, four refills, exact bytes and digest, and
zero retained reserve. The body took 16.712 s at 1.97 MiB/s against direct
TCP at 23.54 and 23.36 MiB/s, or 8.42% of the direct mean. The corrected
arm establishes recovery and healthy delivery. Its direct-normalized rate
stayed in the earlier experimental range.

The SSH connection grammar bounds traffic per named channel and acknowledges
channel closure on that channel. QUIC accounts a canceled direction's final
size against its connection window, with independent state for the other
direction. The pinned quic-go receiver records the reset's final offset before
returning consumed connection credit. These examples support keeping the
old association's accounting live through its retirement without tying a
replacement to every association on the Carrier. Ardents still needs its own
paid owner, effect fences and joined release. Sources inspected 2026-12-02.
[RFC 4254 §§5.1, 5.3](https://www.rfc-editor.org/rfc/rfc4254.html#section-5),
[RFC 9000 §§4.4–4.5](https://www.rfc-editor.org/rfc/rfc9000.html#section-4.4),
[quic-go receive stream](../../../third_party/quic-go/receive_stream.go).

### Directional readiness and local worker batches

The maintained Connection now wakes its workers according to the specific
readiness change. The host worker bridge uses its existing available credit
in one read, then preserves the original worker frames and credit receipts.
The installed experiment applied both changes above the same native Route
with the original 256 KiB Service window.

The healthy file completed in 25.254 s at 1.31 MiB/s with direct TCP
23.19 / 23.19 MiB/s. The earlier instrumented baseline on a separate boot
completed in 25.303 s at 1.30 MiB/s. The healthy rewrite retained all
33 MiB and the expected SHA-256, the original paired JOIN, four refills
and zero retained Hosting reservation. The recorded checks of logical
authority dropped from 3,230 to 2,824 on Publisher and from 4,450 to 3,528
on Reader. Publisher replay wait entries dropped from 751 to 345, while
their cumulative blocked time was 19.159 and 20.219 s. The rewrite cut
unnecessary work while body throughput stayed in the previous range.

The same candidate also completed the real Rendezvous stop and restart
case. It finished the exact file with the original logical transfer and
one replacement JOIN pair. The longest delivery gap was 3.384 s after
16,662,528 bytes. The body including recovery reached 1.28 MiB/s against
direct controls of 22.19 / 23.66 MiB/s. The test retained zero Hosting
reservation and reported normal withdrawal and participant completion.

### Batching Service record preparation

A separate Endpoint prepared up to four ready Data records under one logical
write ticket. Each record retained its own TLS and Route write checks, and a
pending acknowledgement could interrupt the batch between records. Both
writers used a 256 KiB Service window.

The QEMU healthy run verified the exact 33 MiB and SHA-256, completed the
original JOIN pair with four refills, and returned the Hosting reserve.
The body took 25.965 s (1.27 MiB/s), compared with 25.254 s (1.31 MiB/s)
for the readiness rewrite on the preceding boot. The direct TCP bracket
was 22.57 / 18.84 MiB/s, outside the 10% comparison threshold. Publisher
logical commits fell from 2,824 to 2,801 across 704 physical Data writes,
and its cumulative replay-space wait was 20.429 s. The batch is excluded
from the maintained writer.

Stopping and restarting the actual Rendezvous also passed with the batch
artifact. The original Reader CLI received 34,603,008 bytes and the
expected SHA-256, following a 3.775 s pause after 16,613,376 bytes. The
body including recovery achieved 1.29 MiB/s against 21.26 / 22.36 MiB/s
direct TCP. The two original and two replacement JOIN admissions
completed with zero retained Hosting reserve.

### Funded CREDIT returns on the installed file path

**Hypothesis.** On revision `0b2eeac6f221346fc03a2d0dcfd0214c920f67ec`, synchronous CREDIT on adjacent funded lanes might account for a large, recoverable part of complete file time. The [experimental sources and procedure](../../../experiments/r-173-node-carrier-data/file-path/README.md) compare the original 32 KiB return threshold with 64 KiB only where at least 128 KiB of receive capacity was already reserved. A file-rate gain of at least 15% after normalization was the criterion. Both variants retain per-frame write checks, receive allocations, JOIN lifetime and the existing wire format.

**Source inspection.** The installed Publisher stages the Snapshot and feeds its worker, which supplies blocks to the 48 KiB continuous Service Data writer. The Connection retains unsent and exposed data in its bounded send ledger. The paired JOIN pump reads and validates a complete incoming frame before writing to the opposite side. On a Forwarding hop, `Lane.RelayFrom` reads into its bounded staging buffer and writes to the next lane. A consuming `Lane.Read` that crosses the CREDIT threshold waits for its original control write before returning the bytes. The Reader observes the final CLI output and exit. Separate 256 KiB Application admission and expandable 4 MiB replay were present in both arms.

**Measurement, 2026-12-03 (Asia/Colombo).** Go 1.27.4 built the linux/amd64 artifacts. The reference Endpoint SHA-256 was `2f2f552ef8444f4ae8f08ebe542a884d53a60b23eb868ec62faf7aeca85d961e` and the larger-batch Endpoint was `cd2faa99f3d83e31ff57695efde23beb783262680b50ab8ee7aaa51576792db7`. The recovery repeat added a numeric observation at the committed replay handoff. Two dedicated Ubuntu 24.04.5 amd64 guests on one arm64 QEMU TCG host ran the same unpaced Publisher-to-Reader payload with 12 ms egress delay per guest. Receiving Nodes shared the Reader guest. Every successful arm checked 34,603,008 bytes against SHA-256 `7e60ce8ffa4d601d36a4105a2f5a472ba4efab328cee3f70eb2f8e4ca61fdce1`. The lower control established its own signed State, Admission stock, funded prefixes and mutually pinned TLS over the paid JOIN. It timed body input after the TLS handshake. The installed first-byte clock starts at the local receiver and includes setup. Each healthy arm opened two JOINs, refilled its original channels four times and returned all JOIN Hosting reserve.

| 500 Mbit/s egress cap | First byte | Body | MiB/s | Direct TCP before / after, MiB/s | Last byte to CLI exit |
| --- | ---: | ---: | ---: | ---: | ---: |
| Protected JOIN, reference | 0.058 s | 15.092 s | 2.19 | 30.59 / 29.57 | n/a |
| Installed file, reference | 5.291 s | 30.937 s | 1.07 | 24.09 / 26.35 | 0.204 s |
| Installed file, larger CREDIT batch | 5.272 s | 31.214 s | 1.06 | 28.14 / 29.49 | 0.142 s |
| Installed reference with Rendezvous loss | 5.312 s | 33.346 s | 0.99 | 16.91 / 29.63 | 0.125 s |

The healthy installed brackets drifted by 9.4% and 4.8%, but their means differed by 14.3%. The protected bracket drifted by 3.5%. Its mean exceeded the installed reference mean by 19.3%. These cross-arm comparisons are unstable. The interrupted bracket drifted by 75.3%. Nevertheless the installed Reader finished on its original invocation after a 3.142 s gap at byte 16,662,528. The original Rendezvous joined with zero reserve before restart. The complete journey recorded four distinct JOIN admissions, four refills and zero final reserve. Publisher and Reader Endpoint peak RSS grew by 16,532 and 15,448 KiB. The Publisher retained at most 638,976 bytes including unsent data. Its separate unsent peak was 245,760 bytes. These are ledger high-water marks.

The repeat reversed the candidate/reference order, reduced the inter-guest cap to 96 Mbit/s and counted synchronous funded CREDIT returns during the installed read. Direct throughput held at about 10.60 MiB/s.

| Healthy installed file at 96 Mbit/s | Reference | Larger CREDIT batch |
| --- | ---: | ---: |
| Direct before / after, MiB/s | 10.60 / 10.59 | 10.60 / 10.60 |
| Publication through accepting Link | 7.894 s | 8.060 s |
| Reader first byte / body / last byte to CLI exit | 5.251 / 31.634 / 0.136 s | 5.300 / 29.226 / 0.157 s |
| Useful body rate / share of paired direct | 1.04 MiB/s / 9.84% | 1.13 MiB/s / 10.64% |
| Reader operation / subsequent withdrawal | 37.204 / 0.543 s | 34.867 / 0.553 s |
| Funded CREDIT returns on controller | 1,767 | 1,072 |
| Bytes credited / cumulative return-call duration | 70,319,444 / 6.425 s | 70,254,592 / 3.161 s |
| Publisher Connection write / Reader Connection read, cumulative | 26.893 / 30.048 s | 24.916 / 27.649 s |
| Publisher / Reader Endpoint peak RSS growth, KiB | 19,048 / 16,004 | 19,056 / 19,088 |

The controller's 39.3% decrease in funded CREDIT calls coincided with an 8.2% increase in body rate and a 6.3% decrease in elapsed Reader operation time. Both direct brackets and their means agreed within 0.1%. Publisher send-ledger and unsent peaks were 638,976 and 245,760 bytes in both arms. Reader unread bytes peaked at 81,920. All three gauges returned to zero. The stage clocks cover concurrent owners and different intervals. Summing them does not partition wall time. One stable matched pair bounds the result to these artifacts and this workload. The larger batch missed the preset 15% threshold.

The reference paid JOIN at 96 Mbit/s delivered 2.145 MiB/s in 15.382 s against 10.60 / 10.60 MiB/s direct, with 0.01% drift. First body byte arrived 0.114 s after the receiver started reading the established TLS stream. Both directions saw TLS EOF and the holder paths joined. Controller output-admission waits totaled 3.375 s across 46,995 calls. The remote holder measured 0.328 s across 10,958. These stage measurements cover scheduling admission and exclude waiting for peer credit before entering the scheduler.

At 96 Mbit/s the interrupted reference passed. Direct controls were 10.61 / 10.60 MiB/s. The first byte arrived in 5.220 s, body delivery including replacement took 33.338 s (0.99 MiB/s), and CLI exit followed the last byte by 0.125 s. The longest gap was 3.124 s at byte 16,662,528. On the committed replacement the Publisher retained 288 KiB beyond the peer's receive position, including 48 KiB already completed by the old writer and 96 KiB exposed to that writer in total. The Reader's reverse range was empty. Four fresh JOIN admissions and four refills completed with zero final reserve.

The larger batch failed the equivalent installed recovery run. The original Rendezvous returned its reserve and restarted. At replacement, the Publisher retained 240 KiB beyond the peer position, with zero previously completed bytes and 48 KiB previously exposed. The Reader's reverse range was empty. Its stream command returned in 37.921 s. Publisher withdrawal then failed with `local Service Administration request failed`. The controller received fixture EOF and stopped before checking the final digest, taking the second direct control or asserting final JOIN accounting. The installed run failed. The evidence does not isolate the cause of the withdrawal failure.

**Inference.** With matching direct controls, the reference installed body took 16.252 s longer than the protected body. The protected control itself took about 12.27 s longer than direct TCP. This reproduces the direction of the earlier 4.87 versus 1.25 MiB/s result on a different Route artifact. The earlier dedicated-Carrier installed comparison moved from 0.958 to 0.921 MiB/s. Together these results favor measuring the complete installed operation before selecting either change. The control removes the Service record/ACK/replay loops, workers and local CLI delivery together. It cannot assign the difference to one of them. Reducing synchronous CREDIT traffic relieved a measured cost while leaving most of the full-path gap. Keep the maintained threshold. This comparison supplies no basis for a new ALPN or wire grammar or for removing any currentness check.

**Verification scope.** Both the reference and the isolated candidate verification snapshot `3658ecf5cfd383787125f53f9040d50d9dccda46` on Linux `lab-1` passed `TestRoutePairedJoinEncryptedTraffic` and `TestRouteSharedPeersSurviveOtherPrefixClose` under the race detector for both TCP/TLS and QUIC. The first offline reference runner lacked three pinned modules in the read-only cache and failed before tests. The subsequent online run used a writable module cache. The first protected-only probe also stopped before transfer when it tried to reopen the Issuer already owned by the receiving fixture. The completed probe submitted the real batch through the existing Issuer. Both funded variants passed focused queue, replay, memory-retirement and sibling checks. The 33 MiB installed measurements cover TCP/TLS only. The 60-second direction-specific p05, impaired-network profiles, multi-client resource gates and installed QUIC performance remain unmeasured here.

### Timing the original Service Connection between paid JOIN and CLI

**Question and admission.** On `a6ec8e0408284de07fe55c3c47e79a905bdd17a8`, does ordinary Connection delivery or the local Application path explain the additional 33 MiB file time? The earlier 96 Mbit/s results used another revision. All comparisons here use freshly built linux/amd64 artifacts of this one revision with the listed diagnostic overlays. The criterion chosen before comparing the intermediate and causal arms was a repeated full-file body goodput increase of at least 15% relative to the two direct controls. More than 10% drift within a pair or between pair means invalidates that comparison. The [reproduction procedure and observer scopes](../../../experiments/r-173-node-carrier-data/file-path/connection-body/README.md) identify the exact patches.

**Composition.** The source of the intermediate transfer is the actual staged Snapshot after verification by the original Publisher worker. The receiving sink drains the original Service stream at the Reader bridge. Each side holds a fixed 33 MiB experiment buffer and verifies its digest. The Reader then passes those actual bytes through the original local worker and CLI. The ordinary Endpoint still acquires the exact Instance, establishes the authenticated Connection and its accepted limits over genuine funded JOINs, verifies Terminal/EOF, withdraws and joins both managers. The spool changes local scheduling and adds diagnostic memory. The separately measured CLI drain in this arm is delivery from memory. Clocks from different processes are never subtracted.

| Arm, in run order | First byte, s | Body, s | Body MiB/s | Last byte to exit or join, s | Direct TCP before / after, MiB/s |
| --- | ---: | ---: | ---: | ---: | ---: |
| Installed file, unmodified | 5.163 | 34.996 | 0.94 | 0.207 | 10.60 / 10.60 |
| Paid JOIN | 0.057 | 16.712 | 1.97 | — | 10.61 / 10.60 |
| Connection with staged worker bytes | 3.259 | 28.217 | 1.17 | — | 10.60 / 10.60 |
| Installed file, counted | 5.015 | 31.861 | 1.04 | 0.213 | 10.60 / 10.60 |
| Aligned Data envelope | 4.958 | 31.269 | 1.05 | 0.151 | 10.60 / 10.60 |
| Reader borrow per record | 4.979 | 31.154 | 1.06 | 0.159 | 10.61 / 10.60 |
| Installed file, ACK ages | 4.959 | 31.721 | 1.04 | 0.139 | 10.60 / 10.60 |
| Reader borrow per record, repeat | 4.999 | 31.953 | 1.03 | 0.158 | 10.60 / 10.44 |
| ACK threshold 192 KiB | 4.770 | 31.229 | 1.06 | 0.167 | 10.60 / 10.60 |
| Paid JOIN, repeat | 0.054 | 16.139 | 2.04 | — | 10.61 / 10.60 |
| Paid JOIN, terminal clock | 0.054 | 18.602 | 1.77 | 0.086 | 10.61 / 10.61 |
| Installed, separate Publisher TLS writes | 5.020 | 37.897 | 0.87 | 0.166 | 10.61 / 10.59 |
| Connection, staged repeat | 3.733 | 27.288 | 1.21 | 2.970 | 10.60 / 10.61 |
| Installed file, lower writer clocks | 4.684 | 32.826 | 1.00 | 0.172 | 10.61 / 10.60 |
| Installed file, lower writer clocks, repeat | 5.019 | 32.496 | 1.02 | 0.144 | 10.60 / 10.60 |
| Installed, separate TLS writes, repeat | 5.107 | 38.061 | 0.87 | 0.161 | 10.61 / 10.59 |
| Wait for one funded JOIN frame | 5.005 | 32.080 | 1.03 | 0.164 | 10.59 / 10.59 |

**Where the time went.** In the fully streaming reference with ACK-age counters, Publisher spent 29.763 s across 704 physical Data writes. Its Application writer waited 23.894 s over 692 backpressure waits. The unsent bound refused 692 admissions, while the replay bound refused just once on the path that first expands it. All 704 exposed records were covered by advancing cumulative ACKs (mean 287 ms, maximum 1.663 s), with no uncovered record at retirement. Long ACK ages coexist with a largely unused expanded replay budget. Reader encountered an empty Application input 702 times (25.736 s). Its record actor recorded zero receive-queue waits. The Reader worker bridge measured 16 zero-slot waits (0.050 s) and 2,112 writes to its local port (1.181 s). Publisher served 2,113 Snapshot block requests in 0.982 s. Those local timers cover specific handoffs and omit other worker CPU, IPC and contention.

The Reader measured 27,954 Network State witness calls (25.139 s cumulatively) and Publisher 21,686 (9.933 s). These process-wide intervals nest within other calls and overlap across actors. The timed instance uses the maintained State implementation. No R-174 cache or combined-record prototype was applied.

**Causal controls on the complete file.** Shortening each outgoing Service Data payload by its envelope overhead reduced Reader TLS plaintext calls from 2,819 to 2,119 and full attachment checks from 6,349 to 4,951. Body time moved from 31.861 to 31.269 s. Retaining the Reader attachment around the entire decoded record reduced full checks from 6,350 (7.420 s) to 2,126 (3.067 s) and 2,123 (2.845 s) in the two candidate runs. Against the intervening 31.721 s reference, the two bodies took 31.154 and 31.953 s. Cumulative ACK at 192 KiB reduced Reader ACK writes from 354 to 178 and their cumulative duration from 5.836 to 2.871 s. The body took 31.229 s. Unsent-capacity refusals remained at 695. These controls explain work removed at their own boundary while the full-file rate stays close to the counted reference.

On the paid TLS control, offering the same 48 KiB useful blocks with each batch retained on the original JOIN gave 15.684 and 15.285 s. Sending its three TLS ciphertext records separately gave 17.015 and 17.480 s (A/B/B/A). The sender performed 704 versus 2,112 JOIN writes. In the first pair, splitting reduced zero-credit wait from 6.300 to 1.929 s, but increased lane frame writes from 1,136 to 2,474 and frame write time from 7.429 to 11.421 s. The second pair reproduced both directions. The paid shapes checked the same digest and both EOFs. The lower test has no Service ACK traffic or local file workflow.

The two genuine Connection bodies took 28.217 and 27.288 s. Publisher flushed its verified input in 28.171 and 27.218 s. The staged CLI received its first byte after 36.532 and 36.168 s and then drained in 2.690 and 2.679 s. Exit followed the final CLI byte by 0.113 and 0.248 s. In the second staged arm, original Reader Stream retirement was 2.970 s after the last byte at Connection. Those seconds include the local drain. In the extra original paid probe, TLS EOF arrived 3.617 ms and joined path cleanup completed 85.988 ms after the last payload byte. That repeat's 18.602 s body was slower than both earlier paid runs despite stable direct controls.

**Inside the physical writer.** In two instrumented full files with ordinary ciphertext grouping, 704 Service Data writes took 30.804 and 30.478 s on Publisher. Across all 707 original JOIN writes (including controls), lane output took 23.070 and 22.584 s. The lane encountered zero credit 725 and 681 times, totalling 15.533 and 15.117 s. Its 1,313 and 1,260 frame writes took 7.491 and 7.424 s. Original JOIN funding calls accounted for 3.877 and 4.066 s, compared with 0.534 and 0.511 s in the matched 48 KiB paid controls. In those controls, zero-credit waits took 6.300 and 5.561 s and the lane frame writes took 7.429 and 7.744 s. This locates a repeatable additional wait *inside the original JOIN write while serving Service Data*. Peer consumption, CREDIT scheduling and contention can all delay that wake. Their individual contributions remain open.

Splitting the Publisher's TLS writes on the complete installed file took 37.897 and 38.061 s, versus 32.826 and 32.496 s with the normal group. The comparisons bracketed two counted references in reverse order, with the second staged measurement between the first split and first reference. The normal write group delivered 15.4% and 17.1% higher direct-normalized file goodput. Both controls kept exactly 704 Service Data writes. Splitting grew the original JOIN write count from 707 to 2,819, frame writes from 1,260–1,313 to 3,410–3,448 and frame write duration from 7.42–7.49 to 11.91–11.95 s. JOIN currentness rose from 1.22–1.23 s to 3.98–4.10 s. Zero-credit waits fell to 13.21–13.24 s, but those savings did not cover the extra physical work. The faster grouping is already in the maintained build.

Finally, waiting for enough original credit for each complete funded JOIN frame reduced the full-file Publisher's 1,260–1,313 lane frame writes to 707 (5.899 s). Waiting for sufficient credit increased to 16.115 s. The file took 32.080 s, only 1.4–2.5% higher normalized goodput than the two lower-instrumented references. Keep ordinary partial-credit progress. Taken together, the controls identify the physical write/credit boundary as materially sensitive while providing no demonstrated improvement of 15% over its existing implementation.

**Boundary for a future design.** Investigate the handoff of one authenticated Service Data write to the original funded JOIN, including when the receiver drains that lane and returns CREDIT. The counted Publisher is almost continuously writing Data while its producer has unsent data and the Reader waits for the next accepted Data. Compare zero-credit waits, actual frame writes, funding and endpoint delivery on this same full path. A blocked physical writer records downstream backpressure as well as its own work. These counters cannot by themselves attribute that time to sender CPU, Receiver reobservation or delayed peer CREDIT.

If the design changes Connection scheduling, keep one logical owner in `connection.Stream` with its existing `transfer.State` for unsent/exposed/acknowledged positions, receive delivery, backpressure and authenticated Terminal. Its current attachment actors own the corresponding reader, single physical writer, tickets and joins. The physical handoff ends at the original Instance TLS / funded JOIN write. Route keeps lane credit, scheduling, Admission spends and physical retirement. Execution retains its work permit and actual Worker cleanup. A measured benefit over the maintained healthy file, original refusal ordering and preserved recovery would be required before changing that boundary. This evidence supports retaining the current Worker/IPC and Network State contracts.

**Scope.** The two Ubuntu amd64 systemd managers shared one arm64 QEMU TCG host. The Reader guest also hosted every receiving Node. The 96 Mbit/s cap held the direct controls near 10.60 MiB/s, while emulated CPU load, peer contention and probe overhead could still vary. All 21 runs completed. Maximum within-pair direct drift was 1.62% and maximum between-arm mean drift was 0.82%. Each arm checked the same 34,603,008 bytes (SHA-256 `7e60ce8ffa4d601d36a4105a2f5a472ba4efab328cee3f70eb2f8e4ca61fdce1`), two initial JOIN admissions, accepted refills on both original sides (four total), positive Hosting usage and zero retained JOIN reserve. Installed arms also checked withdrawal and joined both real managers. Evidence covers this healthy single-client TCP/TLS transfer. Recovery, multiple clients, physical hosts, other congestion or loss profiles and QUIC require separate measurement.

### Returning credit on the negotiated JOIN

The full installed experiment used `805b555fc5b07b85b0c3919ced5a294a146f6d94`, Go 1.27.4 and the same two Ubuntu amd64 QEMU guests with TCP/TLS, a 96 Mbit/s cap and 12 ms of egress delay per guest. The fixture checked the original 34,603,008 bytes and SHA-256 at the Reader CLI, withdrawal, admitted JOINs and zero retained Hosting reserve. The [patches and procedure](../../../experiments/r-173-node-carrier-data/file-path/join-credit/README.md) reproduce three controls. The adoption criterion was at least 15% higher direct-normalized body goodput, repeated in both run orders.

The original `Lane.Read` consumes buffered bytes and can then block until its CREDIT exits the physical writer. A deterministic test holds a started CREDIT for 40 ms while a second input batch is already queued. The original consumer stays blocked. A separate writer lets it keep reading and joins selected and waiting output in the tested close and deadline cases. The complete file took 56.849 and 73.279 s with that writer, while unmodified bodies ranged from 28.931 to 40.353 s. Promoting inherited control in lower Route scheduling while charging it as BYTES gave 31.983 s versus 32.919 s in the adjacent original run. Direct controls stayed near 10.61 MiB/s.

The bounded drain control keeps the existing writer. It can defer the half-window threshold when local input is still buffered and at least one frame of credit already granted remains unaccounted as received. It emits at the threshold when the input empties or the outstanding grant drops below one frame. A whole base-window batch always enters the existing output path. The causal test on the original code blocks at the one-frame boundary. The candidate passes that case and the immediate-grant cases for an empty queue and less than one frame remaining.

| Run order | Original body, s | Bounded-drain body, s | Direct-normalized gain |
| --- | ---: | ---: | ---: |
| Original then candidate | 36.964 | 28.122 | +31.45% |
| Candidate then original | 28.931 | 28.061 | +3.13% |
| Original then candidate | 35.402 | 29.500 | +20.00% |
| Candidate then original | 30.898 | 30.988 | -0.32% |

The direct brackets were stable while the original file body varied. Both large gains occurred when the original ran first. The two reverse comparisons miss the acceptance criterion. A separate interrupted run of the bounded-drain candidate stopped and joined the original Rendezvous after two paid refills, checked zero retained reserve, and restarted the same duty. It completed the same file with the expected digest, four genuine JOIN admissions, four refills, zero final reserve and a longest gap of 3.066 s. This is one recovery observation on the isolated pair.

The sampled original trace measures where local time passes. For 132 matched 256 KiB boundaries, Reader arrival to consumption had a median of 3.44 ms, p95 of 63.52 ms and a maximum of 1.814 s. The largest interval overlapped 1.846 s inside Forwarding replenishment. The Reader invoked that work before reading already queued input. Across 740 returned grants, selecting the Reader's output turn took 0.441 s cumulatively and its physical CREDIT writes took 3.893 s. The Rendezvous output lock accounted for 0.004 s, while forwarding those credits took 3.330 s. These times cover different and potentially overlapping work. The trace is a separate run and its 48.778 s body does not enter the paired comparisons.

The separate writer, inherited priority and bounded drain remain diagnostic patches. The next causal comparison should isolate synchronous Forwarding replenishment from the consumption of already received bytes while preserving the original paid allowance and joined retirement. The current trace attributes the longest measured local consumption stall to that call path. It does not attribute the sustained throughput gap to one owner. Focused race tests and the complete native TCP/TLS and QUIC `route-check` passed on the bounded-drain snapshot. The general `make check` reported the same `staticcheck` and Windows `deadcode` findings on that snapshot and on the exact source baseline. All installed timing here is single-client TCP/TLS on QEMU.

### Direct TCP limits and CREDIT after the Forwarding repair

On 2026-12-03 the same two Ubuntu amd64 QEMU guests kept 12 ms of egress
delay each while only the direct TCP rate setting changed in 500/96/96/500
Mbit/s order. The probe reused the fixture's `ExchangeJourneyBaseline` and
the 33 MiB seed-3 payload. Each of the four runs verified 34,603,008 bytes
and the same SHA-256 as the installed fixture. Direct payload rates were
28.161 and 28.012 MiB/s at 500 Mbit/s and 10.615 and 10.609 MiB/s at
96 Mbit/s. The 96 Mbit/s setting alone imposes an 11.44 MiB/s ceiling
before headers. Earlier 500 Mbit/s results and recent 96 Mbit/s results
therefore describe different profiles. Compare Ardents builds at the same
rate and delay, with direct TCP before and after each arm.

On `ca34d2c69d5f5659b7539155cfdb9674f0d8d6f4` a held physical CREDIT still
blocked the original funded reader for the 40 ms hold while another 32 KiB
of already accepted payload remained queued and the allowance was ready.
The causal control passed five times under the race detector. A diagnostic
variant kept one pending byte counter and used a bounded wake for one
joined CREDIT writer. With the first CREDIT held, the reader delivered
two additional paid batches and the variant later returned those bytes as
one 64 KiB grant. The causal test and the existing funding and CREDIT
regressions passed 20 repetitions under the race detector.

The same pair then ran `TestMeasuredPaidJoin` at 96 Mbit/s over TCP/TLS
with the original Go 1.27.4 toolchain, identical input and direct brackets.
Each arm verified the 33 MiB payload and joined both holders. This is the
protected JOIN control without Service publication and CLI delivery.

| Run order | Maintained body | Coalesced body | Direct-normalized change |
| --- | ---: | ---: | ---: |
| Maintained then coalesced | 17.300 s | 19.869 s | -12.93% |
| Coalesced then maintained, repeated | 17.942 s | 17.317 s | +3.67% |

The first reverse pair had 10.20% drift between the coalesced arm's direct
brackets and was repeated. The accepted comparisons missed the original
15% criterion. Coalescing remains a diagnostic variant. The controlled
read improvement and the paired body results show why a separate CREDIT
writer alone is an insufficient basis for changing the maintained path.

The 33 MiB installed comparison of `6bfafc09f` and `ca34d2c69` stopped
before file delivery. Two attempts with the byte-identical earlier control
binary reached 10.61 MiB/s on the first direct bracket and then failed
during publication. Diagnostic builds observed EOF in the Descriptor Store
exchange and, in a separate run, while opening Publication. The full-file
before/after speed estimate required a new paired run.

### Installed repeat and CREDIT writer timings

On 2026-12-03 two fresh Ubuntu amd64 QEMU guests ran the same installed
33 MiB file over TCP/TLS with 12 ms egress delay and a 96 Mbit/s cap per
guest. The first run used the exact control Endpoint from the earlier
publication failures, SHA-256
`64578284fb7f51ea50b9c863e0ae18a96522e0a8cd6240081f863fe0df7451ac`.
Before the warm pair, the repeated direct-only 500/96/96/500 control
with the same delay gave 29.631/10.617/10.619/28.951 MiB/s. The fixed
Endpoint artifact SHA-256 was
`137f16bf463982ea166b2926f0dc1c781442cbc514ba1b61e107b434057c0043`.
Both uninstrumented Endpoints used Go 1.27.4 and the same fixture.

| Installed file, in execution order | First byte | Body | Direct before / after, MiB/s | Largest CLI gap, bytes already delivered |
| --- | ---: | ---: | ---: | --- |
| Cold control `6bfafc09f` | 5.740 s | 42.041 s | 10.611 / 10.605 | 1.884 s at 32,784,384 |
| Warm fixed `ca34d2c69` | 5.394 s | 37.174 s | 10.616 / 10.610 | 1.885 s at 16,515,072 |
| Warm control `6bfafc09f` | 6.522 s | 37.007 s | 10.612 / 10.612 | 1.866 s at 32,784,384 |

All three verified the file size and SHA-256, withdrawal, two original JOIN
admissions, four refills and zero retained JOIN Hosting reserve. The warm
pair measured 8.36% and 8.40% of direct TCP for the fixed and control arm,
respectively, a 0.46% relative decrease. Treat this single warm comparison
as indistinguishable at the observed run-to-run variation. The initial
fixed attempt stopped at the fixture preflight requiring sixteen minutes
left in the original Admission hour. The successful warm control ran after
the direct-only load. The initiator of the earlier publication EOFs remains
unidentified. The separate Descriptor restart process test initially
failed in setup because the stand's module cache was read-only. It passed
twice under the race detector on TCP/TLS and QUIC with a writable cache.

Timed protected JOIN controls ran on the same guests. The Reader's grant
count and byte total matched across the measured stages within each build.
The intervals are disjoint within a grant. Physical output includes
nested TLS and all lower framing calls.

| Build | Grants | Reader held in CREDIT | Output turn | Pre-write observation | Write deadline | Physical output | Other |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `6bfafc09f` | 987 | 2.151 s | 0.065 s | 0.485 s | 0.023 s | 1.392 s | 0.185 s |
| `ca34d2c69` | 998 | 2.105 s | 0.060 s | 0.527 s | 0.012 s | 1.348 s | 0.158 s |

The holder reads already accepted JOIN bytes, then synchronously returns
the eligible CREDIT batch through the original writer. Lower framing
schedules the TLS record as BYTES. The original control classification
survives there for bounded physical retirement. The paid JOIN controls
put roughly 64% of local CREDIT return time inside physical output and
about 3% inside selection of the top output turn. These accumulated local
intervals can overlap the opposite holder's sender wait.

The instrumented installed runs also verified the complete file and joined
accounting. Across 132 sampled 256 KiB boundaries, Reader arrival to JOIN
consumption changed from 3.85 ms median, 55.02 ms p95 and 1.419 s maximum
in the control to 2.11 ms, 23.71 ms and 50 ms in the fixed trace. The
control's longest sample overlapped a 1.448 s Reader Forwarding refill.
The instrumented body times were 45.707 s and 38.915 s, respectively.
The causal timing comparison uses local observations from these traces.
The warm uninstrumented pair above supplies the whole-file speed comparison.

In the fixed trace, the longest sender gap between consecutive sampled JOIN
data offsets was 3.416 s near the middle of the file, with 0.080 s spent
inside JOIN frame writes in that span. The Publisher ran consecutive
Forwarding refills of 2.122 s and 0.113 s and a JOIN refill of 1.057 s in
the same local interval. Service Data write progress paused at the same
payload offset as the largest CLI pause, 16,515,072 bytes. `Joined.Write`
waits for funding before attempting the next frame. `TrafficReady` uses
one 16 MiB threshold per Entry, Interior and JOIN owner to decide whether
to fund. This couples the refill trigger with permission to start the next
frame. A separate progress bound for the next frame should account for
its actual cost at each layer and retain room for control and termination.

The fixed Publisher also waited 17.710 s in 670 zero-CREDIT waits over the
whole transfer. In the fixed Reader, the same 726 grants spent 5.408 s in
the synchronous return, including 3.205 s in physical output, 1.357 s in
pre-write observation and 0.420 s in selecting the writer. The largest
sampled matched Rendezvous grant totals had 0.005 s at its output lock
and 2.464 s in forwarding. These intervals overlap with other actors.
They locate the remaining cost across funded output and nested flow
control while keeping the underlying kernel write unmeasured on its own.

### Paid output while a refill is in flight

On 2026-12-03 the sender and Rendezvous were tested with the original refill
acknowledgement held. On `6bcd289b27a28879a594e6eaebeb952aa62b98f0`, the
holder test stalled before sending a frame covered by its paid balance, and
the receiving test stalled before forwarding such a frame to the peer. The
candidate advanced the exact frame, held the next one at the paid boundary
and resumed it on the required account's ACK. The nested TLS control verified
the lower wire debit and the retained control allowance. Refusal retained its
cause, and closing a side waited for its original refill worker.

The [paid JOIN probe](../../../experiments/r-173-node-carrier-data/file-path/README.md)
ran over TCP/TLS between two Ubuntu 24.04.5 amd64 QEMU TCG guests on one
arm64 host. Each guest applied 96 Mbit/s with 12 ms egress delay. Go 1.27.4
built both arms. The final source snapshot was
`a83f1b1fec8870652b351c1da0b5b7d90f46d84f`. Both disposable builds used the
same probe patch. Direct TCP preceded and followed each protected transfer.
The baseline and final probe binary SHA-256 digests were
`a92dd3993da4c1793132f264b830b22e8ebfe68e2f31f4093afb01e7196bdd99` and
`4ee20df18008e9bbb1ac8ca100f3b627bc61b2149561c8146e61ea3e73e70e5b`.

| Run order | Protected body | Protected MiB/s | Direct before / after, MiB/s | Share of direct mean |
| --- | ---: | ---: | ---: | ---: |
| Baseline | 15.606 s | 2.115 | 10.60 / 10.61 | 19.93% |
| Preliminary paid-writer build | 16.232 s | 2.033 | 10.61 / 10.61 | 19.15% |
| Final paid-writer snapshot | 15.156 s | 2.177 | 10.61 / 10.61 | 20.52% |
| Baseline repeat | 14.748 s | 2.237 | 10.60 / 10.61 | 21.09% |

Each protected transfer and its direct controls checked 34,603,008 bytes
against SHA-256
`7e60ce8ffa4d601d36a4105a2f5a472ba4efab328cee3f70eb2f8e4ca61fdce1`.
Each protected arm opened two original JOINs, observed four accepted refills
covering both original sides, retained positive Hosting usage and returned
the JOIN reserve to zero. Maximum direct drift within a bracket was 0.12%.
The final snapshot's protected body time fell within baseline variation.
These runs establish paid Route progress and accounting on this profile.

Two baseline attempts and one attempt on each paid-writer build exercised
the installed file fixture on the same guests. All stopped at
`publication-setup` before the file body. The final attempt's direct TCP run
delivered 10.61 MiB/s before setup. The fixture stopped before its trailing
direct control. The publication refusal's underlying cause remains unknown.
Installed body performance, the installed sender gap and QUIC throughput
remain unmeasured for this change.

The first Linux `route-check` passed the race-enabled package phase. Its
process phase failed the post-spend refill cancellation case on QUIC at
Prefix shutdown with `route child horizon invalid`. On the exact baseline tree
the same case returned the same shutdown failure on TCP/TLS during a
20-run repeat. The final snapshot passed 20 focused repeats across both
Carriers and the focused process scenarios for encrypted JOIN traffic,
sibling Prefix survival and post-spend cancellation. A repeat of the complete
race-enabled Route process phase and the architecture checks also passed.

### JOIN window and CREDIT feedback on native Linux

On 2026-12-03 a physical amd64 Linux stand ran two independent holder
processes over real paid TCP/TLS. Receiving Nodes ran with the Reader.
Namespace-local shaping applied 96 Mbit/s per direction and 12 ms of egress
delay only between the Publisher and the Reader-side namespace address.
Each run bracketed the protected transfer with direct TCP carrying the same
33 MiB, and checked the digest, four accepted JOIN refills on the two
original JOINs and zero retained JOIN reserve. Logs record the negotiated
offers and local cumulative write waits per layer. The instrumentation
does not combine clocks from different processes.

The control kept the original encoded credit frame and scheduling. A
diagnostic build could reserve an additional 768 KiB offer within the
original framing budget. It preferred that offer and otherwise used the
original offers. The adoption threshold was at least 15% higher
direct-normalized throughput in both run orders. Direct bracket drift
above 10% excluded an arm from that comparison.

| Paired order | 256 KiB protected | 768 KiB protected | 256 / 768 KiB as share of direct | Gain after normalization |
| --- | ---: | ---: | ---: | ---: |
| 768 then 256 | 6.473 MiB/s | 10.713 MiB/s | 57.81% / 95.86% | +65.8% |
| 256 then 768 | 5.878 MiB/s | 10.045 MiB/s | 52.47% / 89.74% | +71.0% |

The first valid comparison reduced the Publisher's cumulative waits for
JOIN send credit from 3.584 s to 1.438 s. Its lower writers reported zero
credit waits in both arms. A separate 256 KiB control at 0 ms and the same
rate reached 9.971 MiB/s (90.07% of direct). Two asymmetric direct brackets
drifted by 54.57% and 55.96% and are excluded from the table. A local Docker
fallback lacked the shaping tool. The Linux stand completed and released its
original lease after the measurement log was recovered from a disconnected
client.

These results identify the allowed in-flight window as an important limit
under the exercised delay. They support the funded offer selected by
[ADR-0139](../../adr/0139-expand-the-funded-data-join-receive-window.md).
They measure the protected paid JOIN without the installed Publication,
Service record, workers or CLI.

The first implementation of JOIN version 2 was measured on a second physical amd64
Linux stand using the same isolated shaping, workload and numeric observer.
The baseline included the paid writer snapshot
`c6c6707`. The version 2 source was `e494a60ecd7d2e078d2e1acaf92e6eee6b284e49`.
The implemented build offered 768 KiB under its production JOIN ALPN and
version, without the optional window override from the diagnostic control.
The baseline and version 2 probe binary SHA-256 digests were
`2b4bdcbf2286d0b559c5c63d0e7553a4d0286ca065e6b98c95a4fd67d6d703ea` and
`7b9a8952d1b7b7b75d4159dd58321e61b2e8cb40412c7110425d9f54f1ddf635`.

| Paired order | Baseline body | Version 2 body | Baseline / version 2 MiB/s | Gain after normalization |
| --- | ---: | ---: | ---: | ---: |
| Baseline then version 2 | 4.177 s | 3.008 s | 7.899 / 10.971 | +38.9% |
| Version 2 then baseline | 4.209 s | 3.009 s | 7.840 / 10.965 | +39.9% |

All eight direct brackets delivered 11.20 MiB/s to two decimal places.
Version 2 reached 97.9% of that direct rate in both orders. The Publisher's
JOIN credit waits fell from 3.048–3.075 s to 1.850–1.898 s. Both lower
layers still reported zero credit waits on the Publisher. Each arm verified
34,603,008 bytes against
`7e60ce8ffa4d601d36a4105a2f5a472ba4efab328cee3f70eb2f8e4ca61fdce1`.
Each arm opened two original JOINs and replenished both sides. The two
baseline arms accepted four refills each, and the two version 2 arms
accepted three each. Every arm returned the retained JOIN reserve to zero.

The real process test then exposed a queue boundary. A fully funded prefix
could advertise 768 KiB while leaving only 80 KiB free in its 4 MiB framing
budget. A maximum JOIN frame holds its queue charge while the enclosing
Entry and Interior writers admit their own frames. That simultaneous output
needs up to 98,352 bytes. Before data, the final offer has to leave that
room in the same budget. Version 2 adds a 704 KiB offer so a fully funded
prefix can keep the larger window and the full frame boundary together.

The final version 2 source `7776859b0c4a125104faec8f3e179b4af1efce5c` ran
against the same paid-writer baseline on one physical amd64 Linux stand.
The protected probe binary SHA-256 was
`77a875e641a08484f975a321362cdf99b644a1e2f19600c56c594f460d074bfc`.
Both final arms negotiated 704 KiB in each direction under the production
selection rule. All eight direct brackets delivered 11.20–11.21 MiB/s.
The largest within-arm direct drift was 0.05%.

| Paired order | Baseline body | Final body | Baseline / final MiB/s | Baseline / final as share of direct |
| --- | ---: | ---: | ---: | ---: |
| Baseline then final | 5.253 s | 3.019 s | 6.282 / 10.932 | 56.08% / 97.57% |
| Final then baseline | 5.105 s | 3.121 s | 6.464 / 10.574 | 57.71% / 94.40% |

The Publisher's cumulative JOIN credit waits fell from 3.65–3.84 s to
1.52–1.53 s. Its lower writers reported zero credit waits across all four
arms. Each arm verified the same 34,603,008 bytes and SHA-256 quoted above
for both the protected and direct streams, opened two original JOINs,
accepted four JOIN refills across both sides and ended with zero retained
JOIN reserve. The result applies to this single protected TCP/TLS transfer
and namespace-local link model. Installed file throughput and QUIC bulk
throughput remain unmeasured for the final version 2 source.

The corrected source passed the Linux `route-check` with the race detector
and the separate command scenarios for maximum JOIN frames, concurrent
Prefix survival, cancellation after admission and retained choices after
reopen on both TCP/TLS and QUIC. The first, uncorrected version 2 source
failed the maximum-frame scenario on both Carriers with `route output queue
exhausted`. The corrected source also passed five focused race runs and
`quick-check` on the macOS verification snapshot, and cross-compiled the
touched Route packages for Windows amd64.

## Disposition

The protected-only and installed comparisons locate costs in both the
paid Route and the Service Connection data path. One complete batch per
frame reduces time spent writing and leaves most of the direct-speed gap.
The paid-offer experiment implements a bounded association for each exact
JOIN under its retained Forwarding Prefix. Physical loopback evidence covers
concurrent JOIN pairs, different local association numbers and clean sibling
retirement. The experimental ALPN and OPEN changes require a coordinated
wire decision and matching refusal and recovery evidence before an accepted
Route can use them.

The maintained installed file passed on QEMU over TCP/TLS and QUIC,
including real Rendezvous loss over TCP/TLS. The experimental frame bounds
have installed TCP/TLS evidence on QEMU and protected TCP/TLS and QUIC
evidence on physical Linux loopback. Paid offers passed healthy installed
TCP/TLS and QUIC. Separating the offer deadline from the data writer's
deadline restored the installed file after real TCP/TLS Rendezvous loss.
Recovery with concurrent siblings, physical Forwarding loss, same-pair
protected-body comparisons and the installed speed objective remain open
for that experiment.
