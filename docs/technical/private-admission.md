# Private admission in the closed successor

[ADR-0140](../adr/0140-renew-admission-on-live-connections.md) selects authenticated renewal of Admission, same-Instance authority and live Connection leases for continuous file transfer. Installed evidence applies to the exercised artifact.

Status: **closed-network design contract** for the
[selected workload](../product/protected-service-workload.md).
Public entitlement and autonomous issuer eligibility remain R-149.
Use the [common architecture](common-privacy-architecture.md) and
[protected forwarding contract](protected-route-protocol.md).

## Delegation for short Permissions

Offline Custody can certify a distinct Ed25519 signer for one Network,
Issuer and duty generation using `delegate-admission-signer`. The operator
approves the SHA-256 of the exact public scope through an independent channel.
The command emits a public certificate. An Issuer must verify it against the
current State's offline authority and independently pinned signer and duty
before accepting short Permissions.

The delegated closed profile (`ARDCPR04`) binds a single authorization
destination (rendezvous subrole 7), distinct from the Issuer (subrole 6).
Both Node records must match the signed Epoch, with distinct families and
Node keys. The State signature covers the offline delegation certificate,
its Permission key, a separate schedule key and an initial ordered
30-minute inventory. The verifier reconstructs the delegation scope from
the Network, actual Issuer assignment and independent signer pin. Profile
preparation uses `ardents-delegated-profile-plan-v1` with the additional
hex fields `permission_signer_key`, `schedule_signer_key` and
`permission_delegation`. Each cohort carries one distinct public key for
each of the three classes. The ordinary hourly Admission projection
refuses this profile.

For a delegated profile the installed Endpoint plan binds a private
`activation_root`. First preparation generates independent Reader and Publisher
inputs there. The operator registers only the selected public registration of
each role. A cold Source opening consumes an unopened local input before
submitting its activation over the restricted Bootstrap path. The signed
receipt identifies the staged successor and volatile session. On restart a
staged successor authenticates a status request before the Endpoint can use
it again. Stock verifies the grant against the original holder, certified
signer, Network and Issuer duty before starting blind issuance. A signed
Permission gates issuance. Already issued tokens have their own redemption
interval and durable presentation history.

At the signer, consuming an input also commits the hashes of the consumed key
and the retired session to the enrollment checkpoint. Rotation checks this
private index before accepting a replacement. The two live slots retain their
latest recovery receipts. Reopening a root with an unknown rotation history
refuses activation. Normal grant issuance leaves the index unchanged. Revoking
one registration commits its withdrawn state under the same exclusive lease;
the other registration keeps its balance and eligibility. Each restricted
Bootstrap reserves the provider-counted work for the full 128 KiB lane plus
its separate termination allowance before the authorization role can sign.

A delegated Permission encodes `ARDSPM01`, one Bootstrap batch limit
(0 or 2), then the hourly document's fields in their original order. Its
Ed25519 signature uses the purpose `ardents-short-permission-v1` followed by
a zero byte and the complete unsigned document. Its second-resolution interval
lasts at most 120 seconds. Its class maxima are bounded by 32, 32 and 2.
The `ARDIBR02` holder proof uses `ardents-short-permission-batch-v1` and a
zero byte, then the SHA-256 of the entire signed Permission and SHA-256 of
the exact cohort SPKI before the original batch transcript fields.

The Issuer creates three independent RSA blind-signing keys per half-hour
cohort. Its retained result store releases signatures only against the
debit confirmation for the exact short grant and key. Reopening verifies the
stored signatures before replay. The initial key inventory belongs to the
selected State profile and duty.

A fresh Issuer quota root can pin the delegated signer, offline certificate
and complete half-hour key inventory. Debit checks both signatures and the
intersection of the grant and cohort issue intervals. The Permission ID
and class share one remaining allowance across all eligible cohort keys.
The journal retains the signed grant commitment, its interval and Bootstrap
limit. A repeat after reopen returns the original charge within validity.
A grant expiring during a durable debit consumes capacity. The independent
rolling-hour duty ceiling applies to every charge.

## Actual authority and provisioned inputs

The existing independently pinned closed Network identity, State authority and
time-witness verification remain in force. The operator provisions one current
issuer duty, a finite set of receiving duties and offline issuance permissions.
The issuer never possesses State, Name, Service Authority or Release keys.
A Source distributes evidence; it does not grant permission or accept State.

During initial preparation, the Endpoint owner can create the protected
one-use inputs for cold Admission. Signed State supplies the Network and
Issuer duty binding. Each role has two independently generated Ed25519
public keys for registration and a separate owner-only seed for each key.
The seeds stay in a dedicated Endpoint directory. Only the public
registration goes to the authorization role. File transfer and presentation
journals do not read this directory. See the [preparation command](../reference/commands.md#protected-endpoint-platform-delivery).

The closed State authenticates a profile digest and the exact issuer Node,
issuer Ed25519 duty key, common token keys, duty generation, time window and
receiver/resource classes. There is no client-selected issuer URL or trust root.
State, enrollment and time verification retain their existing byte formats and
root/freshness/conflict checks. State verifies the
[closed profile](protected-route-protocol.md#authenticated-closed-profile);
the Admission token and issuer owners consume its authenticated admission projection.
The signature authority and complete profile grammar are defined there.
Runtime admission and recipient projections require the State owner's live
verified time observation and retained time floor, including when profile
bytes were accepted offline. Loss of that observation, automatic-refresh
failure or resource-owner failure makes both projections unavailable before
new Permission or network work. Persisted signatures alone do not establish
time confidence.

An offline permission has a fresh random 32-byte permission ID, Network,
issuer-duty generation, a separate holder Ed25519 public key, a UTC hourly
window and a u32 count for each resource class. The operator signs its
canonical bytes using the separately authenticated closed admission authority.
The holder key is issuer-facing only, never a User/Persona/transport identity.
The permission and key stay with the Endpoint owner; no Application obtains
them. Each belongs to exactly one Isolation Context or Publisher role and one
hour. Generate independent permission IDs and holder keys for every such pair;
never reuse a holder across contexts or send an installation identifier to the
issuer. Provisioning is an explicit closed-network operation, not public signup.

A User installation receives at most 4,096 token reservations per hour in
total across its context-scoped permissions; a Publisher receives at most
16,384 across its publication roles. The [Admission allocation owner](../../internal/domain/admission/allocation/doc.go)
decides these finite maxima before signing; Custody records its decision durably
and refuses overlapping allocations that exceed them. Its private provisioning
record can associate its own recipients: blindness does not hide that record
from this authority. It is not transmitted to issuers or receivers. The current
provisioning ledger applies these bounds conservatively across each Authority
record's role allocations; it does not encode independent per-installation
counters.
The retained issuer duty permits at most 65,536 token reservations in
`(t − 60 minutes, t]` across all permissions for its original binding.
Listeners share the same counters and atomic debits. The ledger measures
aging from the accepted Network observation after durable debit. Issuance
right is the closed admission basis.
No amount of issued tokens grants voting weight or public network influence.

## Provisioning and key lifecycle

The [current Issuer](successor-token-issuance.md) consumes opaque confirmations
from the independent Admission ledger before private RSA use and retains exact
ARDIOR01 results. Existing Network authority supplies live duty and time
observations. Route owns admitted lanes.

The independent offline key-material consumer is documented in
[successor issuer key material](successor-issuer-key-material.md). Its fresh
root retains dedicated hourly RSA keys and exports an unsigned local inventory.
Inspection verifies local identity, including future or expired intervals. The
inventory cannot replace the Node-signed ARDCIP01 profile or authenticated State
and grants no issuer duty. Legacy initialization refuses complete and partial
successor roots before acquiring its file-creating lease.

Use the existing closed-control, Custody, Instance and issuer command owners;
add bounded commands there, not a general signer or a new provisioning daemon.
The offline operator first supplies the independently authorized current Epoch,
Node Records and public issuer keys. The closed State signing boundary signs
only the exact verified profile for that Network/Epoch. If its required signing
authority is unavailable, provisioning is unavailable; generating another key
cannot match or replace the enrollment pin.

Custody owns a separate closed-admission authority record and signs only a
sealed permission-allocation request prepared through Admission's grammar. This is
an explicit new purpose under its existing encrypted, owner-controlled authority
boundary, distinct from State, Name, Service and Release records. Bind the
purpose, Network and authority public key in the protected record. The request
fixes the issuer/duty, holder, interval and class maxima; Custody exposes no
generic raw-signing API or private key. Extend its package/import ownership
only with the implementing architecture change and boundary tests.

Endpoint generates the holder key and exports only its public permission
request plus a fresh request digest for explicit offline approval. Keep holder
private keys and local context associations volatile. Worker loss does not
erase the surviving Endpoint's context; Endpoint loss does. After that loss,
a new context needs a fresh permission within the operator's remaining hourly
allocation. Neither that crash nor an unused permission refunds a signed
allocation or an issuer debit.

The [token owner](../../internal/domain/admission/token/doc.go) owns canonical batches,
volatile holder blind state and cryptographic token verification. The
[receiving owner](../../internal/domain/admission/receiving/doc.go) selects the exact
current receiver/key/hour and owns both initial and refill redemption. Hosting
and channel reservations precede durable spend; acceptance checks the deadline
again after persistence. Failed admission releases acquired reservations and
retains cleanup failures, while an already spent token remains spent. Route
owns framing, TLS binding and the transferred physical channel lifetime. The
[issuer owner](../../internal/domain/admission/issuer/doc.go) owns live private keys,
serialized durable reservations, exact retries and bounded issuance serving.
Node supplies authenticated State and Hosting admission and joins children
before closing the issuer root. Direct and installed Node listeners hold the issuing
owner for their invocation. Opening it verifies the full saved history once;
each new request checks live custody and authority before issuing. An initialized root with a missing lease refuses
reopening. A live issuer that observes loss or replacement of its lease/root
identity latches failure; restoring the path cannot revive that owner. Its final
close retains the observed failure. Reopening a retained issuer journal flushes
its validated binding, journal and containing directory before admitting a
usable owner: readable commit bytes after an uncertain write are not enough
to authorize an exact retry. A failed durability barrier keeps issuance
unavailable and does not refund existing reservations. These checks do not protect against an
adversary controlling the operating system or arbitrary concurrent filesystem
modification inside the private root.

Closed issuer initialization generates dedicated class/window RSA keys in its
fresh, exclusive owner-only issuer root and exports only exact public
SPKI/profile inputs. The legacy Transit issuer initialization schema is
recognized only for a pre-effect retirement refusal and cannot read an identity
key or create/reopen a root; `issuer serve` likewise admits only the closed
issuer reservation. The old Node-side Transit signer, listener, State-duty
projection, issuer Handler, and mutable root ledger are absent. Existing old
root bytes are not opened, converted, or erased. The signed Transit profile
decoder and one-use client remain for the separately owned Endpoint acquisition
path; they confer no receiving authority. The closed issuer receives no
admission-authority private key. Preserve its durable
reservation and receiving ledgers with atomic write/flush/reopen before
acknowledgement. Provision successor hourly keys before use; never replace
bytes under an already signed key/window or reuse a key across cohorts.
No password, private key or secret permission appears in arguments, environment,
logs, clipboard-style diagnostics or a public output. Use the established
interactive Custody unlock and owner-only private input/output paths.
Operator actions are explicit, finite closed-network provisioning, not public
signup, a test-only validity callback or an administrative naming mechanism.

The public issuer-key profile is `ARDCIP01`[8], Network[32], issuer Node[32],
not-before u64, not-after u64, key-count u16, then sorted window-start u64,
class u8, SPKI-length u16 and exact RSA-PSS SPKI bytes, followed by a Node
Ed25519 signature under `ardents-closed-issuer-keys-v1\0`. It contains every
class 1–3 for every hour in its one-to-six-hour interval. Its owner-only root
retains corresponding PKCS#1 RSA private keys under an immutable root marker;
reopening requires the exact Network, Node, signer and interval. State still
accepts token keys only through the subsequently State-signed `ARDCPR03`
profile, never by trusting this profile as a replacement State authority.

For offline preparation, `ardents-next issuance inspect-public-profile`
checks the raw signed public profile with explicit Node key, Network and
issuer pins. It uses `issuerprofile` without opening private issuer roots.
The report contains the signed public inventory and its validity interval.
State acceptance separately validates currentness and authority.

The holder [Admission stock owner](../../internal/domain/admission/stock/doc.go) consumes the participant's opened State owner
and the retained local context established by a verified worker launch. The
worker's Connection Grant does not confer its parent's Publisher authority.
One context retains one holder and exact public request per aligned hour;
repeating the request returns a copy, while changed allocation or State facts
cannot replace that holder within its hour. Import matches the approved request
digest, every requested Permission field and the current authority signature.
Worker retirement preserves this local owner; context revocation and joined
Endpoint shutdown erase its private holder. Expiry requires a fresh holder,
never a refund or revival of the preceding allocation. These local ownership
checks do not themselves authorize a network lane or establish Time Confidence.

The Linux [Admission permission-file adapter](../../internal/domain/admission/permissionfile/doc.go) exports that exact public request
and returns its commitment separately. It accepts only a canonical absolute
path in an existing directory owned by the Endpoint account with mode 0700;
regular request/response files require mode 0600, matching ownership and one
link. Reads reject symlinks, special files, replacement, changed size/mtime and
oversize input before importing through the same live permission owner.
An exact export retry preserves bytes and completes file/directory sync before
returning; cancellation, changed profile/hour or revoked context refuses. The
response is the existing 228-byte Custody format, never a replacement holder
or a restored context. File paths are trusted composition inputs and are not
accepted by Application transports. This adapter has local Linux/Custody
behavior evidence; the ordinary command's provisioning lifecycle is not yet
connected by its presence.
The context admits at most one live issuance operation under its existing
Source-operation reservation and derives the source selection before handing
off. One private concrete issuance owner then retains the attempt context,
transport callback, cancellation and terminal completion through join. Context
revocation cancels and joins that owner without completing its fields itself;
a late issuer result therefore cannot install usable stock after permission
erasure. Ordinary caller cancellation retains the exact pending blind batch
for an explicit same-process retry. Cancellation of a completed logical
recovery instead discards only its pending batch while retaining the consumed
reservation and batch allowance; neither path refunds authority.

The issuance operation derives its source selection inside the context. The
installation Entry owner commits both ordered alternatives under an exclusive
root lease before returning either member. Its retained floor survives pointer
repair and prevents a failed dial or missing member from drawing a replacement.
The context separately retains its Interior pair through worker retirement;
revocation clears that pair along with the holder, pending blind batch and stock.
An outstanding batch pins its original challenge, count and source selection.
The pending batch retains an ordered challenge for every token. A batch may
use different receiving Nodes under the same authenticated class/window key:
the recipient binding stays inside each blinded token input, and ARDIBR01
still carries no recipient list. A cold source prefix requests its missing
Entry and Interior class-2 tokens in one such batch, leaving the second
bootstrap batch available for Control stock. Changing the receiver order or
any challenge on a same-process retry is refused. One context reservation spans
stock preparation, issuance and prefix opening, so concurrent opens cannot
debit duplicate bootstrap batches from an obsolete stock observation.
The reservation also excludes unrelated issuance between its bootstrap
exchanges. One private concrete opening handle owns that exact reservation and
its terminal completion identity. Issuance and stock preparation ask the handle
to validate admission instead of comparing the context's opening pointer. An
obsolete completion joins and cleans only its own result; it cannot clear a
replacement reservation, publish its prefix, or change the replacement's
stock. The second batch can fund the selected issuer's class-1 stock.
Ordinary issuance opens a fresh terminal TLS child under the same admitted
prefix; its presenter checks the actual issuer HELLO and durably marks the
Control token before returning its bytes. A separately signed Permission for the next current
hour has its own existing allowance. A live retained Source without a current
issuer Control token may use one of that Permission's Bootstrap batches for
its initial Control token. The restricted prefix uses the retained Source leg,
is joined separately and supplies no private admission. The original admitted
Source and any live JOIN keep their deadlines, reservations and accumulated
accounting. Earlier permissions and tokens cannot fund new work. Each pending batch retains its
bootstrap or exact admitted-prefix binding and reserves its whole class count
once. A pending internal stock refill is resumed as the same batch before the
original requested work continues. Neither a retry nor a refill creates another
permission, refunds its allocation, or converts a bootstrap child into an
ordinary child. Refill is driven only by current requested work.
When cold Source preparation joins its Bootstrap Prefix, it discards any
remaining pending batch for that exact opening. The consumed class allocation
and bootstrap batch allowance stay consumed. Current stock from completed
batches remains usable within its original bounds.
Finalization verifies the
whole result before grouping tokens into the corresponding private stocks.
Each attempt rechecks the opened State projections and local duty conflicts;
neither imported permission bytes nor the worker can supply these facts.
The closed Entry root has its own marker and refuses a legacy Invite root;
that refusal is not a migration procedure. ADR-0106 removed every Invite
writer and every migration path: a legacy Invite root stays on disk
byte-for-byte with no reader, converter, or deleter.

## Canonical signed permission

All integers are unsigned big-endian. The signing input is the ASCII domain
`ardents-issuance-permission-v1\0`, followed by Network[32],
issuer-Node[32], duty-generation u64, permission-ID[32], holder-key[32],
not-before u64, not-after u64 and three u32 maxima in class order 1,2,3.
The signature is Ed25519[64]. The complete permission is 228 bytes, excluding the constant signing domain.
Its interval is exactly one aligned UTC hour and lies inside the duty's
authenticated validity. Reject unknown classes, zero identities, overflow,
noncanonical size, wrong Network/duty or unsupported public key.

The Endpoint prepares the sealed public allocation request as `ARDPAR01`[8],
admission-authority-key[32], Network[32], issuer-Node[32], duty-generation
u64, permission-ID[32], holder-key[32], not-before u64, not-after u64, three
u32 maxima, local allocation role u8 (`User=1`, `Publisher=2`) and holder
Ed25519[64]. The holder signs the ASCII domain
`ardents-admission-allocation-v1\0` followed by every preceding field. The
complete request is exactly 269 bytes. Custody accepts only the current aligned
UTC hour, independently confirms its SHA-256 before unlock, verifies this
holder proof and returns a permission only from its separate encrypted
admission root. One atomically replaced encrypted allocation-ledger envelope
holds the current authority successor and exact request digests; its monotonic
floor is flushed only after the envelope is verified. This retains the complete
allowed hourly reservation set without turning the vault's bounded record count
into a smaller quota. An interrupted replacement is recovered only when it is
the exact next floor, including after earlier completed allocations; a restored
older envelope or a skipped successor is refused. An identical retry
returns the same permission, while a changed body for that permission ID fails.
This is a fixed allocation operation, never a raw-signing interface.

This is a separately scoped permission signature, not a signature on a token.
The authority key is independently identified in the signed closed issuer
profile. Its compromise invalidates admission scarcity; honest receivers'
local budgets still apply. It cannot authorize State, custody or naming.

## Selected cryptographic use

Use CIRCL v1.6.5 `blindsign/blindrsa`,
`SHA384PSSDeterministic`: RFC 9474 blind RSA with the RFC 9578 type-2
token construction. A token has 354 bytes; an individual blinded request has
259 bytes; its blinded signature has 256 bytes. This is the binary construction
inside Ardents's authenticated framing, not implementation of the RFC's HTTP
challenge/discovery endpoints. HTTP headers and public DNS are not required.

RSA keys are 2,048-bit, two-prime keys with exponent 65,537, generated by
Go's `crypto/rsa.GenerateKey` and checked with `Validate` by the operator.
They are dedicated to this use. Reject nil, nonpositive/even/incorrect-size
moduli, wrong exponent, wrong algorithm parameters or malformed DER before
calling the library. Require each blinded input integer and returned signature
to be strictly between zero and the modulus, with exactly 256 bytes.

The key ID is SHA-256 of the exact admitted RFC 9578 RSA-PSS SPKI bytes.
The Ardents canonical encoding uses SHA-384 and MGF1/SHA-384 identifiers with NULL hash parameters,
explicit 48-byte salt and omitted default trailer field. The selected DER
encoding has 346 bytes for these keys and is pinned byte-for-byte in State.
A generic `x509.MarshalPKIXPublicKey` RSA encoding uses a different algorithm
identifier and MUST NOT supply this key ID. Parse and re-encode against the
selected grammar; do not accept alternative DER representations as the same
admitted key. This exact encoding is Ardents's choice: the RFC's example omits
the hash NULL parameters and consequently has a different encoded length.
Independent RFC-vector parsing must preserve the vector's original SPKI/key ID;
never normalize an already signed token into Ardents's key identifier.

The RFC challenge uses token type 2. Its issuer name is
`i-` + unpadded lowercase base32(SHA-256(issuer Node ID)) + `.invalid`.
Its single origin name uses `n-` and the receiving Node ID by the same rule.
These are public role labels inside the challenge, never DNS/SNI destinations.
Its 32-byte redemption context is SHA-256 over the domain
`ardents-admission-context-v1\0`, Network[32], profile-digest[32],
receiver-Node[32], receiver-duty-generation u64, class u8 and window-start u64.
The client constructs this exact shared challenge from authenticated facts;
the receiver accepts no personalized challenge. Each token uses a new
32-byte CSPRNG nonce. No Target, Name, join secret or local context ID appears.

Each hourly class has one common RSA key for all holders and receivers.
The full key ID and window in Ardents framing disambiguate the RFC request's
truncated key ID. There is no probing of alternative keys after failure.
The current and next hourly configurations may be published together;
acceptance is confined to the exact token window and receiver duty.

## Resource classes and admission

| Class | Permission conferred by one token | Receiver-local restrictions |
|---|---|---|
| 1 Control | One confidential role operation, at most 64 KiB of framed request/response bytes and 30 seconds | No Application Data or arbitrary forwarding destination |
| 2 Forward | One authenticated forwarding channel or data-join terminal lane, 32 MiB per right of receiver-accounted ingress plus egress and 1,800 seconds | A forwarding channel permits 256 concurrent work lanes plus two reserved control lanes; all child work remains charged to the same parent reserve |
| 3 Publication | One Introduction registration for at most 600 seconds and 1 MiB of capsule/control traffic | One slot, at most 16 pending capsules, delivery rate at most 4/s |

The [new Admission class owner](../../internal/successor/admission/class.go)
enforces the selected 1 MiB Registration allowance and unchanged 600-second
maximum. Receiving returns this allowance after genuine verification and
durable spend; Route consumes it without implementing another quota.
The preserved [predecessor class owner](../../internal/domain/admission/class.go) still
returns 8 MiB, as recorded by the
[predecessor Introduction receiver description](network-route-node.md#closed-introduction-registration-receiver).
That increase is not an accepted policy, and the predecessor is not switched or
rewritten by the isolated migration. The
[Route boundary analysis](../development/domain-map.md)
records the workload limitation and proposed policy investigation; it does not
authorize increasing the new allowance or promise 256 deliveries per slot.

These are work maxima, not bytes the implementation should generate.
Under [ADR-0141](../adr/0141-carry-forward-paid-bytes.md) and
[ADR-0135](../adr/0135-continue-byte-transfers-across-admitted-connections.md), a
fresh class-2 token replenishes its forwarding parent or its side of an active
dedicated JOIN on lane zero before exhaustion. The original expiry and all
aggregate parent limits and any [configured provider quota](../adr/0138-make-relay-provider-quotas-optional.md) apply. After charging ADMIT, require a positive remainder of at most 32 MiB.
Add exactly 32 MiB there, up to 64 MiB. This cannot refund earlier debits,
resurrect a closed lane, extend time or change its peer. Only actual work can
request replenishment.

The token's hourly window bounds redemption, not an extension of a live lease.
At successful redemption fix the lease end to the earliest of admission plus
the class lifetime, the caller's deadline and current duty/profile/work-safety
terminal bounds. Later byte replenishment cannot extend that end. A token
presented outside its window is rejected even if a previously admitted lane is
still live. This separates spend-ledger expiry from the lifetime of already
authorized work. The longer class-2 lease allows a complete ten-minute network
workload after setup; the text Application's own job deadline remains 600 s.

A copied admitted handle shares one private claim: exactly one forwarding or
JOIN owner may take its channel and optional host reservation, and every stale
copy becomes unable to release that live owner. A receiving duty has at most
1,024 live role channels and 1,024 child lanes,
64 MiB queued ciphertext and
65,536 spent-token entries per hour. Control and pre-admission work use separate
smaller counters so an Application stream cannot consume termination capacity.
Rate-limit signature verification to 128/s per duty and 4 concurrent checks;
excess gets a bounded refusal before crypto. Any stricter host allowance wins.
These finite design maxima allow the retained 256-Connection Publisher workload
and its paired Rendezvous sides; they do not prove useful Node capacity.
Allocate buffers on demand under aggregate limits, never one full queue per
declared maximum. Qualification must demonstrate the required workload.
A compromised issuer may sign arbitrarily many tokens. These receiver limits
bound honest local work; they do not guarantee fair availability or detect
overissuance. Token holders can still exhaust permitted shared capacity.

## Issuance, ambiguity and spending

One issuance operation carries the permission, a fresh 32-byte request ID,
class/window, 1 through 32 exact blinded requests and a holder signature.
The holder signs the domain `ardents-issuance-request-v1\0`,
permission-ID[32], request-ID[32], class u8, window-start u64,
count u16 and SHA-256(concatenated blinded requests).
A maximum of 32 means a count of tokens, not 32 unbounded nested requests.

The canonical batch is `ARDIBR01`[8], the canonical Permission[228],
request-ID[32], class u8, window-start u64, exact selected RSA-PSS SPKI[346],
count u16, then count RFC 9578 TokenRequest values[259] and the holder
Ed25519 signature[64]. Each TokenRequest is type 2, the least-significant
byte of SHA-256(SPKI), and one 256-byte blinded element. The issuer obtains
the full class/window/key binding only from this fixed framing and verifies
the complete SPKI against its authenticated State projection before doing
private-key work. The batch is at most 8,977 bytes; the encrypted response
retains the separate fixed 16 KiB shape.

The issuer first validates the permission, signature, exact body and current
duty. Under one exclusive durable ledger transaction, it either returns an
existing byte-identical committed result for the same ID/digest, or reserves
the complete batch against both permission and duty counters. A changed digest
for that ID is unavailable. Invalid requests occupy no permanent ledger slot.
A crash after reservation completes only that reservation on restart.
No partial success/refund creates additional quota.

The issuer reservation journal is ARDILG02: its owner binding is Network,
issuer Node and profile digest, and each committed reservation retains request
ID/digest, permission ID, hour, class, issuance kind and whole-batch count.
Both kinds debit the same permission and hourly duty quotas; only bootstrap
reservations consume the two-batch bootstrap allowance. An exact retry must
retain its original kind. The former ARDILG01 journal is promoted under the
exclusive issuer lease, preserving every old debit as bootstrap. The complete
verified successor is flushed before atomic replacement. A separate retained
binding makes a missing journal unavailable; removing either retained file is
not recovery. Failed or ambiguous append stops that open owner. The static
binding does not detect replacement by an older complete journal of the same
duty; restart/migration acceptance still requires retained monotonic authority
floors. It is not rollback qualification.

### Retained issuer journal recovery

This describes the retained predecessor implementation, not a requirement to
transfer it to new Admission. [ADR-0124](../adr/0124-start-new-installations-without-legacy-data-transfer.md)
selects independent new installations without predecessor obligations. Retire
this reader with its last actual old consumer; the new installation's own
quota, key, result and spend recovery remains mandatory.

The owner reconciles only its original Network/Node/profile binding under its
exclusive issuer lease. The journal is authoritative; a staging file is never
an alternative source of committed reservations.

| Retained state | Owning-reader outcome |
|---|---|
| Complete ARDILG01 without a binding | Validate every retained record, retain the ARDILG02 binding, then promote all debits as bootstrap |
| Complete ARDILG01 with its matching binding and absent, empty, partial or complete regular staging file | Rebuild the successor from the validated journal; never adopt staging bytes as missing history |
| Complete ARDILG02 with its matching binding | Resynchronize the retained files and directory before exposing the owner; discard only the known regular uncommitted stage |
| Partial/conflicting binding, missing bound journal, missing ARDILG02 binding, malformed committed record or non-regular stage | Refuse and retain evidence; do not delete the binding, reconstruct an empty journal or regenerate key material |

A failed binding/stage write or pre-replacement failure leaves the original
complete journal authoritative. After an actual replacement, the whole promoted
journal remains authoritative even if directory flush or the final reopen
barrier reports failure. No failed opening returns usable issuance authority.
A healthy later open must preserve exact responses, issuance kind and exhausted
permission/bootstrap quotas, while retaining the same private material and
exclusive ownership. A damaged binding can remain repair-required; a later
attempt is not permission to remove it.

Tests use independent historical bytes, real temporary files, per-open storage
boundary failures and the actual public Issuer opener/terminal operation.
These controls establish observed failure/reopen behavior, not power-loss or
whole-root rollback qualification. ARDILG01-to-02 recovery is local to this
owner; it supplies no transfer into the distinct successor quota/result roots.

An ordinary issuer child requires a genuine class-1 ADMIT before ACCEPT and
one fixed OPERATION/RESULT exchange. The receiver burns the token in its
separate spend root and binds the sealed admission to the actual inner TLS
exporter before extending the pending child lifetime. Its lease is capped at
30 seconds and 64 KiB including admission frames. A bootstrap-restricted child
continues only the bootstrap exchange and cannot use this admission path.

After successful admission, the issuer returns the reservation to its Node
child owner even when the operation fails. That owner retains it through TLS
write closure and Outer termination, then releases it once. A failed physical
frame joins Carrier retirement before its caller can finish cleanup. Node
publishes the joined Carrier and child cleanup outcome together, so a later
TLS error cannot hide the original physical write failure. A timed-out drain
keeps the reservation and roots held until that actual join completes.

Issuer responses have the same 16 KiB encrypted plaintext shape for issued,
exhausted, withdrawn and unavailable results. The client verifies every
finalized token before exposing it to admission. Failure ends the batch;
there is no automatic switch of issuer or key.

Inside the protected terminal channel the canonical result is `ARDIOR01`[8],
status u8 (`issued=1`, `exhausted=2`, `withdrawn=3`, `unavailable=4`),
signature-count u8 and, only for `issued`, that many 256-byte blind
signatures, followed by zero padding to exactly 16,347 bytes. The enclosing
`RESULT` body adds its matching nonce[32], status u8 and result-length u32, so
the encrypted terminal plaintext is exactly 16,384 bytes. All other statuses
have count zero. A malformed count, signature or nonzero padding is
unavailable. This fixed plaintext is not a second encryption protocol: the
selected terminal TLS channel is its sole confidentiality boundary.

CIRCL's blinding State is private, opaque and not serializable. Keep it in
volatile Endpoint-owned memory. A same-process retry may reconcile the exact
pending request while that state exists. After a process crash, a pending
reservation is burned locally; do not recreate blinding randomness, serialize
library internals or reserve the same right again under another ID secretly.
Ready token stock is also volatile and scoped; losing unused stock is a finite
availability cost. The issuer's durable debit remains authoritative.

Before presenting a token, the Endpoint durably marks its SHA-256, receiver,
window/class and attempt as potentially spent. It then presents it only inside
the intended authenticated TLS channel. The receiver validates the challenge
and signature, durably inserts the token nonce/key/context tuple into its
exclusive spend ledger, reserves capacity, and only then enables forwarding.
Bind the accepted operation to that channel's TLS exporter and its local lane
nonce. A TLS exporter binding is not a new client identity.

Receiver rejection after spend, lost acknowledgement, cancellation or crash
burns that token. Duplicate presentations fail even on another connection.
Replacing a lane uses a fresh token and the existing bounded Connection
continuity rules; no Application-operation replay follows.
A failed disk write or ambiguous ledger ownership means unavailable.

If verification has already reserved the receiving host envelope but initial
admission then refuses for duty capacity, a duplicate or failed durable Spend,
or an expired lease, Route releases only that failed attempt's reservation.
The receiving Node preserves the bounded refusal and joins a failed release
with it for its local owner result. After admission, a refused outer-lane
handoff or failed forwarding-owner construction follows the same rule until
the handoff succeeds; the successor forwarding owner then exclusively cancels
the reservation. A clean release leaves the ordinary refusal
unchanged. It neither refunds another live admission, resets the spend root,
nor exposes storage or peer detail through Application IPC. Once admission has
returned its owner handle, that handle's transfer and cleanup lifecycle is a
separate boundary.

The local hosting reservation records three Release phases. A context rejected
before its state-change callback starts leaves that one handle retryable. On
callback entry, including a continuity refusal, the handle becomes terminal:
any later storage outcome can follow a committed release and is not retried.
Observed interface consumption is always retained independently of a released
reservation.

The Endpoint's separate owner-only token-attempt root records each potential
spend before Route receives its token bytes. It uses an exclusive process
lease, marker ardents-token-attempts-v1, and ARDTPS01 journal header:
Network[32] and retained UTC-time floor u64 after the eight-byte magic.
Each 153-byte receipt contains token-SHA-256[32], profile-digest[32],
receiver-Node[32], receiver-duty u64, window-start u64, class u8,
attempt-nonce[32], and observed-time u64. The attempt is the fresh receiving
channel's HELLO nonce, not a context or holder identifier.

The journal holds at most 131,072 receipts. Its append is flushed before
presentation; the selected stock item is removed before that append and is
never returned on refusal or uncertain completion. Missing, partial, foreign
or replaced retained state refuses further use. Compaction stores its deletion
time as the floor in the same atomic replacement, before any later append;
a crash between those operations cannot permit time before that deletion.
Each receipt remains until its hour plus sixty seconds has ended.
The installed Ubuntu journal checks file identity through its opened descriptor; a
pathname re-resolved after replacement cannot stand for the previous file.
The format stores no reusable token, holder, permission, Target or document.
The Admission attempts owner creates a lease only for an empty initial root;
a retained root without its lease refuses, including while a previous owner is
still live. Initial creation and validated reopen flush the root's retained
files and directory before returning ownership. A failed initial flush cannot
be bypassed by retrying Open against complete but unacknowledged files.
The journal implementation supports Linux and macOS using native exclusive
leases and directory synchronization.

A fresh source prefix consumes distinct genuine class-2 stock for Entry and
Interior on new authenticated channels after bootstrap retirement. The local
context retains the opening operation's admission slot and returned prefix; the
private opening handle owns exact stock-to-opening completion, cancellation and
join. Cancellation joins its physical transport and child readers before
releasing the journal root.
This transport composition does not itself provide a trusted participant
command, terminal Service consumer, prefix idle policy or root migration.

Do not replicate a receiving duty behind independent ledgers. A restored
snapshot cannot resume an old duty; explicit fresh State/duty/key generation
and retained authority floors are required. Complete storage/time-authority
rollback lies outside the surviving-boundary claim. Entries may be removed
only after the authenticated acceptance window and its 60-second cleanup
margin have ended; expiry never authorizes reuse. The receiving spend journal
retains deletion time in its atomic compaction before any subsequent append.
A supplied clock below that retained boundary refuses admission, including after
restart; this local floor does not establish authenticated time confidence.
The ARDSPN01 journal retains its binding header and marker-1 spend grammar.
Compaction places one leading 41-byte record with a zero digest, positive UTC
Unix-second deletion time and marker 2; it is committed by atomic replacement,
never by the append crash-tail protocol. Older readers refuse this record.
Uncompacted journals remain readable; their surviving spend records still burn
tokens. No root reset, duty rebinding or storage rollback recovery is added.
The Admission spending owner initializes only an empty receiving root. Its
retained lease file without the spend journal, or retained journal/slot state
without that lease file, refuses opening instead of recreating missing state.
This also refuses incomplete first creation. Initial creation and validated
reopen flush the journal and root directory before the owner becomes available,
so complete initial bytes left by a failed flush cannot bypass that barrier. Complete loss or rollback
of the entire root remains outside the surviving-boundary claim above.

## Bootstrap without a token cycle

The same protected forwarding supports a narrowly typed bootstrap allowance.
It can reach only current public evidence or the one current issuer, never a
private resolver, Introduction submission, data Rendezvous or arbitrary IP.
At each hop allow at most 128 KiB and 10 seconds per bootstrap lane, 4 live
lanes per adjacent connection, 16 total per duty and 256 KiB queued work.
The duty's aggregate bootstrap output ceiling is 1 MiB/minute with a 128 KiB
burst. Refill retains fractional byte credit across output attempts, including
refused sends; reaching the burst ceiling discards surplus credit. Fresh source
addresses or keys cannot enlarge that aggregate ceiling.

If only aggregate credit is temporarily insufficient, an already admitted
Bootstrap payload may keep its existing queue reservation until enough credit
could accrue within the original deadline. It yields the shared writer and
does not reserve future credit. Recheck currentness, lifetime and all byte
limits before charging once and sending. Cancellation interrupts this wait.
Control and termination frames never wait for refill under this rule. This
does not retry an operation, a physical write or an Issuer busy refusal.

The issuer requires the offline permission before expensive signing.
[ADR-0082](../adr/0082-bind-bootstrap-restriction-to-node-child.md) binds the
issuer-bootstrap restriction to each authenticated Node-outer child. Entry
sets it from its actual bootstrap reserve; Interior refuses private ADMIT even
when the token is valid and propagates the restriction toward the exact issuer.
The constraint remains immutable; an Endpoint frame cannot remove it. Ordinary
and restricted children may share a Node Carrier, but not receiving admission.

Before private work, the client obtains genuine one-use forwarding admission
at every required hop and creates fresh children under admitted parents. The
initial implementation retires bootstrap channels and establishes admitted
channels; it does not relabel the old restricted child. Issuance success alone
never upgrades a reserve. The existing finite token, byte, time and queue
budgets include the mandatory additional Node OPEN byte.
This bounds honest resource consumption under a flood; it cannot ensure
availability against an adversary that monopolizes the bounded allowance.

## Retention and public extension

Permission IDs, holder proofs, request IDs and blinded requests belong only to
issuance. Spend nonces belong only to the receiving duty. Neither enters State,
agreement, telemetry or a public log. Ordinary diagnostics retain bounded
reason/counter classes without these identifiers or traffic histories.
Detailed synthetic traces belong only to the test evidence directory.

A public successor must replace offline permissions and appointed issuer/State
eligibility through an accepted R-149 contract with real scarcity/freshness
semantics. Keep the private request/Target/Connection facts out of that contract.
Changing those semantics requires a new authenticated generation and review;
the closed permission format cannot become a permanent public administrator.

Evidence and limitations are in the
[R-152 contract research](https://github.com/dianabuilds/ardents-network/blob/c58268d72f1eaeae173144e76d32d50986de2a77/docs/archive/research/records/r-152-closed-scheme-contract.md).

## Spend journal failure containment

The accepted [consolidation decision in the design revision](https://github.com/dianabuilds/ardents-network/blob/e6168f167332f5a77f02613cc7f30a35a0c49787/docs/adr/0086-consolidate-protected-network-and-retire-predecessor-runtimes.md)
clarifies the required failure boundary: any error from a mutating spend-ledger
operation terminalizes that open owner's admission until close and verified
reopen. Preserve the first storage failure; subsequent Spend calls must not
write or admit work. Include modifying pruning as well as append/sync/close.
The protocol caller returns its existing unavailable outcome, without an
automatic reopen/retry in the same request. This is a required correction,
not a statement that the current implementation already satisfies it.

The forwarding receiver opens its spend ledger, local duty limits and bootstrap
controller through one private Node receiving-resource builder. The builder
retains the exact spend-root lease until all three resources exist, then
transfers only the complete concrete group to the server. Any later
initialization failure closes that lease exactly once and reports both the
initial and cleanup causes. Listener, outgoing-pool and host ownership remain
outside this group; a borrowed host does not acquire another close path.

Recovery may truncate exactly once, and only a valid final incomplete tail: a
final zero commit marker or bytes short of one record after committed records.
A nonzero/non-commit marker, or any bytes after an incomplete record, makes
recovery unsafe. Refuse receiver startup without mutating that journal rather
than discard a potentially acknowledged Spend. A truncate or sync failure also
refuses startup. Previously committed Spend remains unavailable after safe
recovery. Keep the existing token and journal encodings; introduce no generic
persistence engine, new root or authority to repair an ambiguous journal.

The isolated successor imports an existing externally pinned Node identity and
provisions exact Node-signed ARDCIP01 bytes under the
[offline issuer-profile contract](successor-issuer-profile.md). Its separate
binding preparation copies only verified token keys; it never replaces the
independently supplied State profile digest, authority or duty. Existing legacy
consumers and roots are not switched or migrated by that operation.

## Retained presentation history at runtime

`attempts.OpenRetained` and `stock.OpenRetained` refuse missing or erased
presentation history rather than initializing an empty directory. The Reader
uses retained Stock. Explicit offline Endpoint preparation initializes Stock
only after a fresh State claim, genuine signed Epoch/profile acceptance and
exclusive role-directory birth. Ordinary participant bootstrap requires retained
Stock even when the role directory itself is missing. Program delivery, restart
and inspection cannot turn history loss into new rights. These checks do not
recover lost data or protect against complete storage/time-authority rollback.

The same explicit preparation initializes empty Route Entry and role Interior
histories through selection, before Hosting initialization. It draws no pair.
Participant funding uses `OpenRetainedInstallation`; every role borrow under
that original owner also requires retained Interior history. Missing roots,
markers, leases or floors cannot select fresh storage. Existing pointer recovery
keeps its original watermark, alternatives and six-hour/thirty-minute bounds;
it supplies no redraw or new Admission allowance.
