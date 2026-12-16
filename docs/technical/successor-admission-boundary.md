# Admission: boundary and ownership

Admission owns the bounded right to obtain and spend a token allowance.
It does not own physical resources, network authority, a transport session or
an Introduction registration. The product meaning is defined in CONTEXT.md;
the current rules are in docs/technical/private-admission.md.

This document fixes the successor's scope and evidence boundary. Completion
requires the implemented owners, real command consumers and verification below;
it does not imply completion of adjacent domains.

Route issuance composition derives and validates its pure intent against one
fresh Network observation, with no I/O between those two steps. Issuer duty,
each receiver's exact generation and all signed horizons remain checked.
Stock independently reobserves original authority before batch reservation,
request access and completion; Route retains its own I/O and final handoff
checks. The copied drafting view grants no effect authority or accepting cache.

## State owners

The pure issuer-profile codec also authenticates offline public inventory for
Control. `PublicPins` supplies independently authorized Network, issuer and
Node signer identities; `Inspect` reports the signed interval and canonical
cohorts without clock or State acceptance. Its distinct opaque `Inspection`
cannot be converted to the stronger `Verified`. `Verify` still requires the exact
independently selected interval. The real `inspect-closed-issuer-profile`
command consumes new Issuer's raw profile or the existing public JSON export,
opens no private root and retains the same public State-preparation report.

| Owner | Owned facts and decisions | Commit boundary |
| --- | --- | --- |
| Allocation | Holder request, role, hour, aggregate allocation maxima, exact request repeat, allocation journal transition | Decision must be durably recorded by Custody before its purpose-specific signature is returned |
| Issuance quota | Permission, holder proof, request ID and digest, bootstrap count, class balance, issuer rolling duty total | Admission ledger commits debit; only then returns opaque DebitConfirmation |
| Issuer-profile signing | Independently pinned imported Ed25519 material, original exclusive lease, permanent failure latch and only validated profile requests | Exact ARDCIP01 bytes after retained custody checks; joined Close before erasure |
| Issuance material/results | Class/hour RSA keys, canonical public inventory, committed response for an exact debit | ResultStore accepts only DebitConfirmation and retains the exact response; failure never refunds the debit |
| Holder stock | Private holder key, one permission per context/hour, pending blind state, reserved balance, available tokens and presentation marks | Taking a token removes stock and durably records presentation before returning bytes |
| Receiving | Token binding to receiver/class/hour, irreversible spend, finite allowance and refusal cleanup | Spend journal precedes acceptance; post-I/O expiry cannot refund a spend |

Allocation also owns the offline unsigned proposal operation. It validates the
public journal, verifies the request and checks the current hour again when
deciding. Its result still requires the separate Custody commit and signature.

These are separate consistency boundaries inside one Admission context, not
five new domains and not a single shared transaction. Issuer is an application
coordinator over quota, key and result owners. Token and issuerprofile are
supporting cryptographic/format code, not additional business owners. The private `issuerprofile/signing` child is a supporting Admission mechanism; pure `issuerprofile` remains a standard-library public leaf.
Attempts and spending hold different histories: presentation by a holder and
acceptance by a receiver must not be collapsed into one journal.

Holder `Preparation` reserves one original stock/opening sequence across its
ordered bootstrap batches and physical Source opening. Unrelated issuance and
permission replacement refuse while it is retained. An exact Permission
request awaiting a signature excludes another Preparation until Stock imports
a current signed Permission. Its ordered deficit query
counts duplicate requested receiver challenges against actual retained stock;
it grants no token or transport authority and consumes/refunds no rights.
Each batch still uses normal current-authority verification and irreversible
reservation. Copied preparation cannot act for the original. Cancellation
denies further issuance, and Close refuses while an original exchange remains
active. After joining the cold Bootstrap Prefix, composition retires only its
exact pending bootstrap batch before returning coordination. Live original
openings retain exact retry. The class allocation and two-batch allowance keep
their no-refund rules.

A permanent Spend error stays with the original receiving journal through
Close. Receiving checks it after admission serialization and before reserving
capacity for either Accept or Refill. Node observes the same cause to retire
the original role. Replay, expiry and insufficient capacity refuse the request.

## Explicit exclusions

| Responsibility | Owner and reason |
| --- | --- |
| Current Epoch/profile, conflicts, membership, duty generations and trusted time | Network; Admission consumes selected facts and cannot promote signed bytes into current authority |
| Authority private key, unlock, encrypted record, allocation journal persistence | Custody; Admission supplies allocation rules and exact signing grammar |
| Runtime Node TLS private key | Node runtime; offline issuer-profile signing grants no runtime credential or duty |
| Physical memory, bandwidth reservations and host capacity | Hosting; a token never guarantees capacity |
| TLS/QUIC, HELLO binding, OPEN/ADMIT framing, lane state, route selection and child lifetime | Route/Node/Endpoint composition; contextual checks stay at those boundaries |
| Introduction registration IDs, slot replay and withdrawal | Route's receiving Introduction owner; a fresh token must not erase an earlier registration floor |
| Permission file paths, file publication/import, command output | Application adapters; Stock accepts and returns bytes and request commitments |
| Context/Publisher creation, worker identity and shutdown tree | Endpoint; Admission only retains/revokes the holder's admission state |

Removed from this successor tree during the boundary correction:
the second ClosedTokenIssuer (including its second quota ledger, key root,
signer and platform files); the duplicate ARDCIP01 encoder/decoder;
IntroductionSlots and its linkage to the spend ledger; permissionfile and
Stock.ExportFile/ImportFile. Existing maintained implementations outside
successor were not removed or rewired.

Batch grammar and holder-proof validation are shared by quota and holder code.
Permission structural decoding is shared by inspection and holder/issuance
inputs. Inspection reports invalid fields as `malformed-permission`, including
an all-zero allocation, and signature verification failures as `invalid-signature`.
SPKI parsing is shared by token and issuer profile. The remaining
issuance path is issuer.IssueCurrent -> Ledger.DebitObserved -> ResultStore.Issue.
There is no second live issuer implementation in this tree.

### Predecessor retained issuance history

The predecessor's ARDILG01-to-ARDILG02 promotion is an owner-local recovery
obligation, described by the [private admission contract](private-admission.md#retained-issuer-journal-recovery).
It does not initialize or authorize this owner's quota, key or result roots.
Matching request IDs and debited counts are insufficient for a lossless transfer:
the predecessor journal lacks the canonical Permission commitment, its maxima
and the debit's observed time stored by `quota.verifiedBatch`/`debitRecord`.
The new binding additionally retains Authority, duty bounds and the exact key
inventory; its time floor and hash chain cannot be manufactured from a directory
name or an old profile digest alone. Complete signed inputs may supply some
missing facts, but the old journal alone does not.

Normal initialization creates a genuinely independent root. It is not recovery
for an existing duty and cannot replace retained debit/result history with an
empty ledger. [ADR-0124](../adr/0124-start-new-installations-without-legacy-data-transfer.md)
selects a new installation without predecessor obligations, so no transfer
contract or converter is required for retirement. Provision new purpose-specific
material and authority; predecessor rights do not become new issuance permission.
Old readers remain only for their actual remaining consumers, not for a future
migration promise. New owners refuse foreign roots. No replay-through-Debit
shortcut, predecessor key import or shared live lease is provided by these
interfaces. An existing new root retains its own debit/result history and keys;
initialization cannot replace its restart or recovery.

## Review of rules outside the old Admission directory

| Source | Admission-owned part | What remains outside |
| --- | --- | --- |
| [Retired Custody source](https://github.com/dianabuilds/ardents-network/blob/e269c74744df91588f77c90b14d4e81b3908b472/internal/domain/custody/admission_authority.go) | Allocation decisions and permission grammar now owned by new Allocation and public Permission | New Custody owns durable encrypted commit, signing key and custody operation; the retired backend supplies no runtime authority |
| internal/domain/endpoint/participant_linux.go and the retired runtime plan | Aggregate role maxima represented by allocation.ValidateMaxima | Selecting the user's context/role and configuring file paths |
| internal/domain/endpoint/permission.go; internal/domain/endpoint/issuance.go | Holder request, accepted permission, pending batch and stock | Context authorization, choosing an exchange, joining network work |
| internal/domain/node/authority/token.go; internal/domain/node/admission.go | Receiver token verification and spend scenario represented by receiving | Current authority observation, host reservation and actual channel ownership |
| internal/domain/route/closed_admission_channel.go | Class allowance and deadline bound represented by receiving.Allowance | Channel handshake and delivery of the accepted allowance |
| internal/domain/route/closed_forwarding_channel.go | Historical replacement rule superseded by ADR-0141 | Route decides forwarding-parent eligibility, counts bytes and owns the ADMIT/ACCEPT exchange; Admission component tests do not prove that transport |
| internal/domain/route/closed_join_replenishment.go | Historical source only | A paired JOIN accepts a fresh right on its own side under [ADR-0141](../adr/0141-carry-forward-paid-bytes.md); class-2 allowance alone cannot authorize refill |
| internal/domain/route/closed_duty_limits.go | Verification admission bound represented by receiving.VerificationGate | Other transport/role counters and scheduling |
| internal/successor/network/closedprofile/token_spki.go and profile key fields | Canonical token key grammar represented by issuerprofile | Signed profile acceptance, membership and currentness |
| internal/domain/admission/spending/introduction_slots.go | None: slot replay belongs to Route's receiving Introduction owner | Whole slot history and registration lifetime |

This is a responsibility review of the named sources, not a claim that
every line in the repository has been semantically classified. The old runtime
still uses its retained implementations; its Linux holder keeps its finite
RoleLimit consumer. The unused Custody backend and allocation issuer/journal
helpers are retired. Switching other runtime owners is a separate integration
step, not evidence that this successor is complete.

## Implemented ownership boundaries

Admission owns the canonical permission and batch bytes. Holder token
preparation and finalization consume that batch contract directly. Issuerprofile
owns the exact public RSA-PSS key grammar and its malformed-key refusal. Network
uses that public predicate when it decodes a closed profile. The signed State,
currentness, private issuer keys and irreversible effects retain their own checks.

Stock.Owner owns permission and stock; Attempt exposes copied public requests
and one terminal completion. The application executes and joins transport.
The former Host and exchange-operation implementation are removed. Failed
exchange keeps the exact pending batch and its original deadline; Close erases
the holder and invalidates outstanding attempts.

`Attempt.CompleteBound` restricts deposit to the retained external delivery
lifetime after blind-signature verification. Stock reobserves its original
profile, permission and deadline at that boundary, then calls a bounded local
guard under its own lock. The guard performs no I/O or callbacks into Stock and
cannot grant authority. A refused verified result is erased; its consumed batch
cannot be revived or refunded. Stock imports no Route owner.
Stock retains an original operation/journal borrow before external authority
observation. These observations and presentation journal writes run outside its
state mutex; local effects compare current admission, exact original preparation,
attempt and permission after returning.
Permission import independently reobserves authority. The original handover
check runs after that observation and before local Stock commit. Stock checks
the exact signed response and caller again at commit.
Fresh Stock observations are serialized through acquisition of the local state
lock, so concurrent callbacks cannot commit their time observations in reverse
order and manufacture a rollback refusal. The separate observation lock grants
no cached authority and does not delay synchronous retirement of Stock state.
Stock copies the signed batch into caller-owned request space only while the
attempt is current. A short destination receives no bytes. Stock retains the
independent original bytes and blind state for an eligible exact retry.
Completion keeps its active original
attempt through verification and final observation; verified tokens remain local
until the final deposit gate. Close seals admission and erases secrets before
waiting for those original users and then returning its owned journal. A late
presentation mark retains its irreversible spend/error but returns no token under
retired or changed permission. These borrows grant no new right or deadline.
The maintained holder console uses this same boundary with its original caller
context when completing a supplied result. An explicitly failed exchange uses
normal terminal completion without verification or deposit and retains pending
bytes for an exact retry; it cannot bypass the successful-result guard.

issuer.IssueCurrent composes the quota, key and result owners with the original live duty.
It observes authority before debit, after debit and after result storage/owner
cleanup. A refused response never refunds a committed debit.

receiving.Owner composes authority observation, verification bounds, token
verification, reservation acquisition, durable spending and finite allowance.
Both profile and duty bound the allowance. A byte refill retains the original
deadline and adds 32 MiB to a positive remaining balance of at most 32 MiB. Forwarding and JOIN use the last accepted Grant for their next
refill. Once Receiving hands off its successor, another request using that
predecessor is refused before reservation and spend. The work owner keeps
each transferred reservation through physical join.
Closing Receiving does not release already accepted work.

Receiving retains each original operation before waiting for its separate
serialization token. Fresh observations, time-floor advances, verification,
reservation, irreversible spending and final handoff remain ordered. Foreign
authority/reservation callbacks, refusal release and durable I/O run outside
the local state mutex. Close synchronously seals admission, wakes queued callers
and invalidates fresh-root evidence before joining original users and returning
the spend lease. A queued canceled caller need not join another owner's held
observation or reservation. Returning foreign results recheck original denial,
caller cancellation, authority and immutable bounds before spend; final Grant
transfer is ordered under the local admission barrier. An already admitted
spend may finish its I/O during retirement, but cannot publish a late Grant and
is never refunded. Close still waits for refused reservations' actual release,
including late failures; the attempt returns its cleanup cause. Accepted work
retains its own exactly-once release independently of Receiving Close.

`receiving.OpenRetained` separately selects `spending.OpenRetained` for an
explicit retained invocation. It requires the original existing lease and
complete bound journal, never creates either file, repairs no incomplete crash
tail and issues no fresh-root fact. An original directory left empty after
both files disappear remains unavailable. Ordinary fresh opening retains its
existing initialization/recovery behavior; strict restart cannot select it as
a missing-history fallback. Failed strict opening closes only its own native
lease and preserves malformed bytes. Network duty/time and Installation's
original retirement/startup permission remain independent requirements.

The selected class policy remains Control 64 KiB/30 seconds, Forward
32 MiB/1,800 seconds and Registration 1 MiB/600 seconds. Registration includes
bidirectional capsule/control traffic and has no forwarding refill right.
The new owner restores the selected Registration maximum; the preserved
predecessor's 8 MiB implementation is not a policy amendment. Class IDs,
canonical token bytes, issuance counts and irreversible spend remain unchanged.

The root contains contracts and validation. The quota child owns durable debit
state and opaque confirmation; no compatibility facade remains at the root.

Stock and Receiving have maintained local command consumers in ardents-next.
The compiled-process scenario covers allocation, issuance, presentation,
redemption, restart and interruption. Allocation returns an unsigned decision;
new `internal/successor/custody` calls `allocation.Prepare` and original
`Request.Decide`, signs the exact decision internally and commits encrypted
successor/readback/floor before public handoff. Allocation supplies no signature,
durable ACK or private key. The genuine `ardents-custody` terminal consumer and
native custody lane independently cover that collaboration; the earlier local
signing fixture does not qualify encrypted storage. Exact retry retains its
original hour, and output failure never refunds allocation. Acceptance requires
the full repository gate in addition to these functional checks; execution
results and integration status belong to the selected issue ledger.

No additional domain responsibility is planned. These items complete or
separate existing responsibilities; they do not authorize adding Network,
Introduction, Endpoint, Hosting, file transport or route implementations here.
A discovered new responsibility requires updating this boundary explicitly.

Receiving also exposes `Owner.TakeFreshRoot`: an opaque one-use storage lifecycle
fact originating only after exclusive creation and successful synchronization of
a genuinely fresh spend journal. Retained opens (including header-only or pruned
empty history) do not issue it. Any receiving/refill attempt, even one refused
before verification, invalidates it; Close, foreign binding, repeated consumption
and late completion refuse. The fact grants no token, Network or Service authority
and exposes no private journal, spend inventory, mutex or root lease. Route uses
it solely through `introduction.OpenReceivingRegistry` to initialize its own
independent slot history before listener admission. Retained Registry preparation
strictly reopens Route history and consumes no renewed creation fact. Receiving
never owns that Registry or its physical Close; composition joins Receiver and
closes Registry before closing Receiving.
Route retains slot policy and its own lease; Admission never stores new slots.

The live spend owner binds its lease and journal to the original open directory.
Append, repair of a final crash tail, pruning and final directory sync use those
original handles. Losing the original namespace retires the live owner before it
can transfer a fresh-root fact or acknowledge a spend.

## Evidence scope

Linux Spending `OpenInspection` is a distinct root-only, finite read-only
lifetime over complete existing receiving history, its exact public binding,
numeric principal and original exclusive lease. It retains its own native
file/ancestor identities and exact bytes, creates no files, repairs no crash
tail, prunes/spends nothing and issues no fresh-root fact. Check permanently denies
on real change; restoring files cannot revive the original observation.
Close denies new checks before joining original readers and physical closes,
returns the spend lease last and preserves late errors/cancellation. This seam
lends no Ledger, token, Network currentness or installation/recovery authority.

The independent holder/issuer/receiver cycle uses real permission signatures,
blind issuance, the public Stock operation, durable presentation, quota and
result roots, and a receiver spend root. It includes exact issuance retry after
reopening, foreign receiver generation, expired authority facts, repeated
spending after reopening and repeated stock consumption.

This scenario supplies authority facts at the boundary. It is not a test of
Network authenticity or transport integration. Architecture checks enforce exact
imports and disallow issuer
composition from importing token signing or owning a second signer.

The separate new Network-backed composition exercises actual signed intake,
`CurrentRuntime`, blind issuance, durable presentation/spend and genuine
Hosting reservations. Its command tests cover authority loss before effects,
a signed successor after spend without refund, conflict/clock refusal, refill
deadline retention and release after physical join. Network owns authenticated
facts; Admission still owns quota, verification and irreversible spend. See
[Network's consumer contract](successor-network-state.md#contracts-for-subsequent-domain-replacements)
and the [domain map](../development/domain-map.md) for source/evidence identity.
These tests do not qualify Route or either selected Carrier.


## Behavioral evidence map

Paths below are relative to internal/successor/admission. These are component
contracts; external authority authenticity and application transport remain
outside this evidence.

| Contract | Reproducing scenario | Forbidden effect checked |
| --- | --- | --- |
| Fresh key creation and foreign-root refusal | cmd/ardents-next/admission_fresh_roots_linux_test.go: TestIssuanceFreshKeysAndPredecessorRootRefusal (repository-relative path) | Independent initializations have disjoint public keys; existing, partial and synthetic predecessor roots refuse without changed bytes or public export |
| Initialization is not quota recovery | Same file: TestAdmissionFreshInitializationCannotResetSpentHistory | Repeated initialize cannot erase a debit or exact retry; predecessor journal refuses unchanged |
| Independent new issuance authority | Same file: TestAdmissionFreshAuthorityRefusesPredecessorPermission | A genuine signature from another fixture authority cannot debit the new ledger; replacing only that signature with the new authority's admits the same request |
| Role allocation maxima and exact retry | allocation/request_linux_test.go: TestMixedRoleLimitsExactRetryAndChangedRequest | No extra allocation or mutated journal on refusal |
| Retained allocation time floor | allocation/request_linux_test.go: TestWindowAdvanceCannotResetPriorQuotaAfterRollback | Clock rollback cannot restore spent allocation |
| Canonical request and result grammar | quota/batch_test.go: TestBatchContract; batch_result_test.go | No malformed or noncanonical wire acceptance |
| Single holder attempt, exact retry, revocation | stock/lifecycle_test.go: TestHolderRetryRevocationAndSingleCompletion | No second reservation, deadline extension or revival after Close |
| Authority changes after quota commit | stock/lifecycle_test.go: TestCurrentIssuerChangesAfterDebitDoNotRefund | No response under stale authority, no second debit on exact retry |
| Permission expires after result commit | stock/lifecycle_test.go: TestIssuerWithholdsCommittedResponseAfterPermissionHour | No expired response export; committed result retained |
| Profile bounds accepted work | stock/receiving_cycle_test.go: TestReceivingAllowanceCannotOutliveProfile | Allowance cannot outlive profile even if duty lasts longer |
| Bound shortens during reservation or spend | stock/receiving_cycle_test.go: TestReceivingShrinkingBoundRefusesBeforeAndAfterSpend | Reservation released; spend occurs only in post-spend case |
| Authority disappears after spend | stock/receiving_cycle_test.go: TestReceivingAuthorityFailureAfterSpendRetainsBurnAndReleasesCapacity | No spend refund across reopen, no leaked reservation |
| Refill and ownership transfer | stock/receiving_cycle_test.go: TestReceivingRefillPreservesDeadlineAndTransferredReservations | No deadline extension or premature release at receiver Close |
| Real standalone consumers and durable reopen | `tests/e2e/node/admission_cycle_test.go`: `TestAdmissionStandaloneCommandsIssuePresentReceiveAndReopen`; `tests/e2e/admissioncli/admission_interrupt_unix_test.go`: `TestAdmissionHolderInterruptJoinsInputAndReleasesLease` | No token revival after holder restart, no repeated receiver spend, no lease left after SIGINT while inherited stdin stays open |
| Selected Registration allowance with genuine signed Network and Hosting | cmd/ardents-next/registration_allowance_linux_test.go: TestRegistrationSelectedAllowanceWithSignedNetworkAndDurableSpend (repository-relative path) | Receiving returns the independent 1 MiB oracle, retains earlier caller bound and work-owned reservation, returns capacity once and refuses spent tokens after reopen |
| Selected class allowance through the compiled command consumer | `tests/e2e/node/network_commands_linux_test.go`: `TestNetworkCommandsAndAdmissionUseAuthenticatedRoots` | Real class-2 and class-3 issuance/presentation/spend return selected bytes without extending the caller deadline; command restart cannot revive spend |
| Hosting budget with genuine tokens | `tests/e2e/node/admission_hosting_linux_test.go`: `TestAdmissionHostingReservationAndWork` | Native Hosting and Receiving owners are exercised with genuine issued tokens and a synthetic local transfer; authority/budget refusal cannot burn token or leak a reserve, and receiver Close cannot free accepted work |

The only batch request parser and result codec live in the Admission root.
`UnpadClosedTokenBatch` locates the canonical batch within a fixed transport
body and refuses nonzero trailing padding. It returns a borrowed byte slice;
framing validation conveys no permission or holder-proof authority. The issuer
still performs genuine canonical decoding and permission verification.
Quota and issuer signing consume parsed requests; signing and holder finalization
consume the same result codec. Root file count is not a reason to merge these
contracts with the independently owned durable quota journal.
