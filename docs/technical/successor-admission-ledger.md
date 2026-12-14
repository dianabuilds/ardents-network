# Issuer Admission accounting

Quota owns durable issuance accounting in
`internal/domain/admission/quota`. The current Issuer supplies Network-backed
observations of its original duty. Signed permissions and token issuance
material remain independently owned. Hosting stays outside this ledger.

## Transfer and behavioral oracle

| Rule | Current dev provenance | New verification |
| --- | --- | --- |
| Permission signature, hour, maxima and binding | successor/admission inspection; private-admission contract | shared inspection and independently signed batch fixtures |
| ARDIBR01, holder transcript, 1..32 elements | route/credential closed_token_batch.go | canonical framing, tampering, unsigned-time overflow |
| Exact 346-byte PSS SPKI and element range | network/closedprofile token_spki.go; credential closed_token_key.go | canonical re-encoding and independent DER fixtures |
| Shared 65,536 in a rolling 60 minutes, permission/class maxima, two bootstrap batches | credential closed_token_issuer_ledger.go | boundary, mixed classes/kinds/permissions and concurrency |
| Request ID + SHA256(full wire) + kind | credential issuer issue/reserve | changed-body refusal and exact retry after reopen |
| Debit before signing; never refund | private-admission; credential issuer issue | cancellation, crash and ambiguous storage |

## Interface and authority

`Initialize` prepares a fresh root and `Open` checks its retained state.
`Ledger.DebitObserved` verifies the signed batch against the exact original
binding, current request facts and class limits. Its live observer supplies
a duty-time point after the journal's successful commit.
`RecoverObserved` completes a retained debit under the same current duty.
`Ledger.Close` joins retained activity before returning the lease.

A `DebitConfirmation` is opaque evidence of a durable debit and seal.
Network owns currentness and the observed time; the Issuer checks those
facts around debit, private signing and retained response.

## Persistence and refusal

Fresh canonical absolute owner-only root uses marker
`ardents-admission-ledger-v2`, canonical `admission.pin`,
`admission.lock`, `admission.journal`, `admission.floor` and the
temporary floor replacement `admission.pending`. Initialization refuses
existing directories. Open requires exact inventory, pin and file identities.
The nonblocking exclusive lease stays held until Close.

The hash-chained journal has a 32-byte binding digest header, 193-byte hourly
or 210-byte delegated debit records and 93-byte seals. A seal links to its debit's exact end position and
hash. Its observation is made after the debit's marker has been flushed.
The record ceiling is 393,216 logical debits. A full hourly journal occupies
112,459,808 bytes. The file reader bounds both formats by the larger frame
width (119,144,480 bytes). Duty duration and rolling limits still apply.
Reopening streams the original file through a bounded buffer and rebuilds
the in-memory indexes before publishing the owner.

The duty limit applies to 65,536 tokens in the rolling 60 minutes, measured
using the accepted observation and persistent floor. Each batch also obeys
signed class maxima and the two-batch Bootstrap allowance. Reopen validates
and rebuilds the decisions against the same limits. An incomplete or corrupt
frame refuses. A complete visible debit with no seal is synchronized and
held for recovery. New debit or replay waits for its seal.

The separate floor uses exclusive pending creation, flush, rename, directory
flush and readback. An interrupted replacement or journal/floor conflict
refuses with evidence retained. Whole-root rollback and malicious root access
are outside the surviving-storage claim. Stalled filesystem calls retain the
original lease until they join.

Request cancellation before the debit refuses. After a durable debit the
healthy duty completes its seal while the canceled or expired request receives
a refusal. Loss of duty/time or an uncertain write remains fail-closed.
Exact retry checks the current Permission, original request digest and kind.
A copied Ledger shares its private state and retained Close result.

## Command and evidence

`admission initialize --config PATH [collector]` takes root and binding.
Quota initialization uses exact fields in a strict 16 KiB JSON declaration with
lowercase hex, whole-second UTC RFC3339 and canonical decimal strings. Current
issuance uses `admission issue-current --config PATH` and the retained Issuer's
authenticated Network path. Its input is described in the
[Admission command contract](successor-admission-commands.md). Admitted is an
accounting category. Authenticated lane authority remains with its owner.

OTel has finite operation/phase/outcome and duration only, no IDs, paths,
permissions, keys, counters or file contents; collector refusal cannot change
accounting. Command owns decode/signals/output/OTel; domain owns all decisions
and storage. Add no generic application or persistence framework.

Acceptance uses independent synthetic signed fixtures, real temporary files,
process leases/crash/reopen and compiled CLI; bounded local OTLP capture checks
actual protobuf. Run quick/full repository gates and registered `make admission-check` Linux
behavior/race profile. Preserve failed evidence/source identities in an external
checkpoint. No complete-network or C0 qualification claim follows.

## JSON configuration

Initialize requires exactly `root` and `binding`. Binding contains exactly
`network`, `issuer`, `authority`, `profile`, `duty`, `start`, `end`, `keys`;
each key contains `window`, `class`, `spki`. Identifiers are 64 hex characters,
SPKI is 692 hex characters, and keys are ordered by hour then class 1,2,3.
Every cohort uses a different exact SPKI. The current issuance command takes
an inline blinded batch and a retained Network declaration. Malformed CLI
configuration returns exit 2. Authority and issuance refusals, including
ambiguous cleanup, return exit 1. Cancellation returns exit 130 when observed
in the current Issuer call.

The old issuer root opener has a narrowly scoped pre-lease refusal for
`admission.pin`, preventing creation of its lock inside the new owner's root.
This does not connect the old issuer to the new ledger.
