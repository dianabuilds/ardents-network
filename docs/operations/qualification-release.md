# Operator-prepared qualification release

[ADR-0136](../adr/0136-return-quic-from-patched-official-source.md) returned QUIC
to the Carrier set of the nearest closed release on 2026-11-28, superseding
[ADR-0122](../adr/0122-select-tcp-only-closed-release.md) for the Carrier set.
The return is delivered in stages. The Carrier selection admits QUIC again
(#1081); until the both-Carrier qualification is accepted (#1082), no installed
role is qualified on QUIC. Recognized QUIC profiles are distinct signed
inputs executed by the Carrier their Node Record declares, with no enabling
switch or TCP fallback. Retained dual-Carrier receipts describe their original
artifacts and do not qualify this release.

[ADR-0120](../adr/0120-authorize-operator-prepared-qualification-release.md)
selects this isolated operation. It does not qualify installation or independent
distribution. The Release verifier and participant first-pin contract remain
unchanged. Never use diagnostic keys as the operational release authority.

## Forwarding infrastructure artifact component

The transitional Forwarding orchestration and its OLD preparation are retired
(#604 FJD stage D, ADR-0125). `ardents-control forwarding prepare-template`,
`prepare-request`, `prepare-plan`, `prepare-hosting` and `prepare-state` were
removed. Use `internal/host/systemd/infrastructure.service.in` as the signed unit template. The
former `scripts/installation/prepare-forwarding-release-plan.py` public plan
transformation and its build-records native control are removed with the
orchestration; a new-path Forwarding candidate build and release plan builder is
a follow-up, exactly as for Source (#604 stage 1.6). Until it lands, no deleted
script may be invoked.

`python3 -I -S scripts/installation/build-forwarding-candidate.py
--source-manifest PATH --source-manifest-sha256 SHA256 --source-revision REVISION
--output FRESH_OUTPUT` remains the shared candidate builder: it builds the fixed
`ardents-node` artifact twice under the outside controller's
original development lock and joined build scope, and its
`ardents-forwarding-build-execution-v1` records remain the shared build-scope
reference. After the Descriptor retirement (#604 FJD stage D, ADR-0125) its
`ardents-node` cohort has no remaining role-specific public plan preparer; a
new-path candidate build and release plan builder is a separate follow-up. The
complete read-only
source manifest records each file's `sha256` and Git `mode` (`100644` or
`100755`). The tool checks both bytes and modes, the selected Go1.27.5
Linux-amd64 toolchain, module integrity and actual compiled dependency closure.
When the compiled closure contains the selected local QUIC dependency, the
builder admits only the registered module path, version and source directory.
It runs the source integrity test against the cached published archive and
retained patch with network access disabled. The cache must already contain the
published archive. The module record binds the published checksum, selected
source-file manifest and patch digest. Other module replacements refuse.
It retains both executions, canonical build inputs and a scoped SBOM; matching
output grants no independent-builder or installed qualification claim. An
unfinished output is preserved and cannot be adopted. A dirty preliminary
snapshot uses `snapshot-sha256:<manifest pin>`; final delivery still requires the
committed exact revision, normal gates and independent source/remote audit. Its
build-scope discipline also remains the reference for Source build commitments.

The canonical signing purposes remain and are cut over to the platform-led
runtime. Use `forwarding sign-initial-release` for the initial plan and the
distinct `forwarding sign-forward-release` with the retained original five-key
directory and complete predecessor distribution for an explicit forward
candidate. After the #604 FJD stage D signing cutover the bound program is the
static Linux-amd64 `ardents-next` binary and the bound template is the exact
canonical platform unit template (`internal/host/systemd/infrastructure.service.in`); the
signer refuses a substituted program or template. The public
`forwarding prepare-release-plan` / `prepare-forward-release-plan` flag-based
producers emit the closed plans from reviewed public claims; the forward plan
schema is `ardents-forwarding-forward-release-plan-v1` with a strictly higher
descriptor version. Root bytes remain unchanged; Targets/Snapshot/Timestamp and
their exact version references advance by one. New metadata is independently
verified in that fresh diagnostic history before output. This is offline
preparation, not an installation history or first pin, a stopped replacement,
original-prefix recovery or bootstrap acceptance. The platform-led Forwarding
lifecycle (canonical platform unit with the mandatory `platform check`
ExecStartPre gate, `ardents-next node forwarding --retained-config`,
`forwarding repair-retained`) owns installed delivery; a new candidate and the
explicit relaunch/program-change scope require their own exact bootstrap receipt
and direct Product Owner acceptance before any installed execution.

## JOIN infrastructure artifact component

The transitional JOIN orchestration and its OLD preparation are retired (#604
FJD stage D, ADR-0125). `ardents-control join prepare-template`,
`prepare-request`, `prepare-plan`, `prepare-hosting` and `prepare-state` were
removed. Use `internal/host/systemd/infrastructure.service.in` as the signed unit template. The
former `scripts/installation/prepare-join-release-plan.py` public plan
transformation and its build-records native control are removed with the
orchestration; a new-path JOIN candidate build and release plan builder is a
follow-up, exactly as for Source (#604 stage 1.6) and Forwarding (#604 FJD
stage D). Until it lands, no deleted script may be invoked. The shared
`build-forwarding-candidate.py` records remain the build-scope reference; after
the Descriptor retirement no role-specific public plan preparer remains.

The canonical JOIN signing purposes remain and are cut over to the platform-led
runtime. Use `join sign-initial-release` for the initial plan and the distinct
`join sign-forward-release` with the retained original five-key directory and
complete predecessor distribution for an explicit forward candidate. After the
#604 FJD stage D signing cutover the bound program is the static Linux-amd64
`ardents-next` binary and the bound template is the exact canonical platform unit
template (`internal/host/systemd/infrastructure.service.in`); the signer refuses a
substituted program or template. The public `join prepare-release-plan` /
`prepare-forward-release-plan` flag-based producers emit the closed plans from
reviewed public claims; the forward plan schema is
`ardents-join-forward-release-plan-v1` with a strictly higher descriptor version.
Root bytes remain unchanged; Targets/Snapshot/Timestamp and their exact version
references advance by one. New metadata is independently verified in that fresh
diagnostic history before output. This is offline preparation, not an
installation history or first pin, a stopped replacement, original-prefix
recovery or bootstrap acceptance. The platform-led JOIN lifecycle (canonical
platform unit with the mandatory `platform check` ExecStartPre gate,
`ardents-next node join --retained-config`, `join repair-retained`) owns
installed delivery; a new candidate and the explicit relaunch/program-change
scope require their own exact bootstrap receipt and direct Product Owner
acceptance before any installed execution.

## Descriptor infrastructure artifact component

The transitional Descriptor orchestration and its OLD preparation are retired
(#604 FJD stage D, ADR-0125). `ardents-control descriptor prepare-template`,
`prepare-request`, `prepare-plan`, `prepare-hosting` and `prepare-state` were
removed. Use `internal/host/systemd/infrastructure.service.in` as the signed unit template. The
former `scripts/installation/prepare-descriptor-release-plan.py` public plan
transformation and its build-records native control are removed with the
orchestration; a new-path Descriptor candidate build and release plan builder is
a follow-up, exactly as for Source (#604 stage 1.6), Forwarding and JOIN (#604
FJD stage D). Until it lands, no deleted script may be invoked. Descriptor was
the last canonical installed role; the shared `build-forwarding-candidate.py`
records remain the build-scope reference with no remaining role-specific plan
preparer.

The canonical Descriptor signing purposes remain and are cut over to the
platform-led runtime. Use `descriptor sign-initial-release` for the initial plan
and the distinct `descriptor sign-forward-release` with the retained original
five-key directory and complete predecessor distribution for an explicit forward
candidate. After the #604 FJD stage D signing cutover the bound program is the
static Linux-amd64 `ardents-next` binary and the bound template is the exact
canonical platform unit template (`internal/host/systemd/infrastructure.service.in`); the
signer refuses a substituted program or template. The public
`descriptor prepare-release-plan` / `prepare-forward-release-plan` flag-based
producers emit the closed plans from reviewed public claims; the forward plan
schema is `ardents-descriptor-forward-release-plan-v1` with a strictly higher
descriptor version. Root bytes remain unchanged; Targets/Snapshot/Timestamp and
their exact version references advance by one. New metadata is independently
verified in that fresh diagnostic history before output. This is offline
preparation, not an installation history or first pin, a stopped replacement,
original-prefix recovery or bootstrap acceptance. The platform-led Descriptor
lifecycle (canonical platform unit with the mandatory `platform check`
ExecStartPre gate, `ardents-next node descriptor --retained-config`,
`descriptor repair-retained`) owns installed delivery; a new candidate and the
explicit relaunch/program-change scope require their own exact bootstrap receipt
and direct Product Owner acceptance before any installed execution.

## Source infrastructure artifact component

The former `scripts/installation/build-source-candidate.py` candidate builder
and `scripts/installation/prepare-source-release-plan.py` public plan
transformation are retired with the transitional Source orchestration (#604
stage 1.6, ADR-0125). The platform-led Source lifecycle signs the `ardents-next`
binary; a new-path Source candidate build and release plan builder is a
follow-up. Until it lands, no deleted script may be invoked, and the ordinary
canonical command build gates plus the retained Forwarding builder's
build-scope discipline (double execution under the development lock, complete
read-only source manifest with `sha256`/Git `mode` pins, checked Go1.27.5
Linux-amd64 toolchain/module integrity, scoped SBOM, retained unfinished output
and committed-exact-revision delivery) remain the reference for Source build
commitments. A preliminary dirty snapshot still uses the explicit revision
`snapshot-sha256:<manifest pin>`; the final installed candidate uses the
committed exact source revision and still requires every normal gate and the
separately accepted exact bootstrap receipt.

The canonical signing purposes remain. Use `source sign-initial-release` for
the initial plan and the distinct `source sign-forward-release` with the
retained original five-key directory and complete predecessor distribution for
an explicit forward candidate. The forward plan schema is
`ardents-source-forward-release-plan-v1` with a strictly higher descriptor
version; it neither copies an installed history nor creates another initial
pin. The signer preserves the exact Root, authenticates the predecessor pair,
then authenticates the successor under that diagnostic history. Installation
still requires fresh decisions under its own original retained history and
floors. The native Source signer independently checks original plan/resource/key
custody and obtains actual Release decisions. Public preparation and any signed
metadata still supply no direct PO bootstrap acceptance or runtime permission.

For a causal Release-expiry control, the distinct
`ardents-source-timestamp-release-plan-v1` schema remains the timestamp-only
purpose; its former `--timestamp-only` plan preparation belonged to the deleted
builder and is part of the same follow-up. Canonical `source refresh-release-timestamp` additionally requires
the complete current distribution and original matching five-key custody. It
authenticates both existing Source targets through a fresh diagnostic verifier,
requires exact artifact/descriptor/template and compact custom declarations,
copies Root/Snapshot/Targets bytes unchanged, and signs only the next Timestamp
version referencing that same Snapshot. Its expiry cannot exceed any unchanged
parent role. It neither renews artifact safety bounds nor advances a generation,
installs a Source, changes participant floors or establishes runtime authority.
Keep the original safety bounds even when the short Timestamp expires before
them; only this preparation purpose permits that expiry relationship. Initial
and forward metadata must still cover their declared artifact termination.
Prepare every actual metadata variant and inventory before the exact bootstrap
receipt is accepted; a later dynamic variant cannot silently join its cohort.

ADR-0123 accepts a distinct Source program and generation contract.
`ardents infrastructure prepare-runtime-descriptor source` and
`ardents infrastructure prepare-runtime-inventory source` produce the public
artifacts through Infrastructure and Enrollment. The
[command forms](../reference/commands.md) also cover the fixed Node roles.
Use the actual canonical compiled Linux-amd64 `ardents-next` command bytes, the
canonical platform unit template, a release identity and positive version to
prepare the descriptor in a fresh native output directory. Retain original
root-owned public inputs and their ancestors through physical output Close and readback.
They may reside on a separate filesystem. Preparation
produces public unsigned bytes and grants no signing or trust authority.
Use `internal/host/systemd/infrastructure.service.in` as the signed unit template. The former
`source prepare-template` producer was removed (ADR-0125).

The distinct canonical `ardents infrastructure sign-release source sign-initial-release` producer
describes only `ardents/linux-amd64/node` and
`ardents/linux-amd64/infrastructure/source` in one initial signed set under the
existing five-key/ordinary-three-signature and rebuild policy. After the #604
stage 1.6 signing cutover the bound program is the static Linux-amd64
`ardents-next` binary and the bound template is the exact canonical platform
unit template (`internal/host/systemd/infrastructure.service.in`); the signer refuses a
substituted program or template. Its separate
[closed plan and original custody](../reference/commands.md) neither reinterpret
the Endpoint signer below nor accept an arbitrary target/message. Supply fresh
protected operational keys from the separate `source prepare-release-keys`
ceremony, real recorded rebuild inputs and honest scoped
qualification facts; native fixture keys/declarations are not operational input.
The actual Source candidate/normal preparation chain and its exact public
bootstrap receipt remain separate from a tested signing mechanism. Assemble a
separate seven-file public distribution with the
program named `ardents-node-linux-amd64` (the retained compatibility file name
for the enrolled `ardents-next` bytes), `ardents-source.service`,
`infrastructure-source.json`, `root.json`, `timestamp.json`, `snapshot.json` and
`targets.json`. Inventory preparation requires exactly those original regular
files and writes its canonical document to another fresh output directory.
The final distribution contains these seven files plus
`infrastructure-enrollment.json`; no Endpoint companions or additional files.

Deliver and verify the inventory SHA-256 independently before first execution.
Running self-verification cannot establish independent trust in that first
execution. The initial command must execute the identical enrolled file and use
empty independent Release history. It verifies the pin before parsing and keeps
original initial provenance in the same process as the coherent Release pair.
After any floor exists, use only the candidate route with complete retained
history. There is no fallback from missing history to an initial pin and no
reset/conversion of Endpoint, Network or Release roots. Explicit reference time,
environment and Network remain caller bindings, not distributor-selected facts.

Success attests this bounded artifact check only. The public receipt carries
digests and fresh program/generation outcomes; copying it transfers no proof.
Retained template bytes do not attest rendered installed policy or current
native resources. Native installation/startup and final supported command/tool
cutover remain separate, as does the exact public bootstrap receipt requiring
Product Owner acceptance before any future installed execution. Existing
ADR-0120 releases and Endpoint inventories retain their scope.

## Source read-only native preflight

The platform-led Source lifecycle replaces the retired Source preflight
commands and their request grammar and test profile (ADR-0125).
The platform unit's mandatory `platform check` ExecStartPre gate and
`source serve-retained` own pre-start admission. See the
[operator procedure](source-platform-lifecycle.md). Retained
`infrastructure authenticate-initial`/`authenticate-candidate` artifact
admission remains separate. Before isolated installed execution the exact
bootstrap receipt still requires its separate Product Owner acceptance.

## Initial stopped Source component

The transitional stopped-installation journal and the `source-stopped-linux`
profile retired under ADR-0125. ADR-0128 removed the old `ardents-node`
command. The platform-led Source
lifecycle owns first installation: `ardents-next source prepare-state`,
`ardents-next platform initialize-trust`/`unit`, publication of the rendered
`ardents-source.service` unit and `systemctl start ardents-source` with the
mandatory `platform check` ExecStartPre gate and `source serve-retained`. See
the [operator procedure](source-platform-lifecycle.md). Native installed
evidence is `TestNativeSourceInstalledLifecycle` under the
`source_installed_native` build tag. A successful bounded outcome does not
accept the exact bootstrap receipt or permit installed execution; those remain
separately admitted gates.

## Explicit Source stop and subsequent invocation

Retired (#604 stage 1.6, ADR-0125). `ardents-node installation
stop-source/restart-source/replace-source/recover-source` return typed refusals
before reading inputs or attempting any effect; the `source-restart-linux`,
`source-replacement-linux` and `source-recovery-linux` profiles, their make
lanes and the transitional retirement/recovery journal machinery are removed.
The platform-led Source lifecycle owns stop, relaunch, forward program change
and recovery: `systemctl stop ardents-source` with clean-stop verification,
`systemctl start ardents-source` re-running the mandatory `platform check`
ExecStartPre gate and `source serve-retained`, forward program change through
a newly signed strictly forward Release authenticated against retained floors,
and `ardents-next source repair-retained` for a dead retained producer. State
and participation histories are reopened by their own semantic owners, never
reset. See the [operator procedure](source-platform-lifecycle.md).

A new candidate and the explicit relaunch/program-change scope require their
own exact bootstrap receipt and direct Product Owner acceptance before any
installed execution. Earlier receipts, file presence and test compilation
cannot widen that acceptance. Qualification does not authorize deployment or
independent-operation/privacy claims.

## Prepare exact public inputs

Build the linux-amd64 Endpoint command and the separately delivered Custody
executable twice from the exact recorded source tree with `CGO_ENABLED=0`,
`-trimpath`, `-buildvcs=false` and `-ldflags=-w`. Retain byte comparisons, toolchain,
module/build settings and build-input commitments. Build the protected worker
and its lifetime monitor (`./cmd/ardents-worker-lifetime`) and generate the
protected descriptor twice from the actual thirteen resources;
retain matching bytes. The descriptor's canonical grammar is owned by
Enrollment. Validate it with `ardents-next enrollment check-protected-generation`
from the reviewed source before signing.

Prepare a bounded public JSON signing plan with schema
`ardents-qualification-release-signing-plan-v1`, `network`, `reference_time`,
`expires`, absolute `endpoint`, `descriptor`, `resource_root` paths, and
`endpoint_custom`/`generation_custom`. Custom values use the existing Release
grammar. The two values must agree on all common policy/build facts; only
their actual target-digest rebuild records differ. Version is 1 for this fresh
cohort. Use two actual project-controlled execution receipts, not fabricated
identities presented as independent builders. Record the component inventory's
scope and the exact checks behind the proposed artifact admission.

The fixed targets are `ardents/linux-amd64/endpoint` and
`ardents/linux-amd64/protected-endpoint`. Metadata expiry is finite, at most
seven days from the current reference time. The signer rejects a reference
older than five minutes or more than one minute in the future. Refresh an
unsigned plan before execution; never edit signed descriptor or metadata bytes.
Use `announced` for the isolated initial protocol, without invented overlap
history or emergency grounds.

These targets and the maintained signer/assembly inventory do not authorize
installed serving Source or any Node role. Under
[ADR-0131](../adr/0131-distribute-authority-custody-separately.md), the
Endpoint v6 manifest excludes Custody. The offline Authority operator obtains
and independently verifies the separately delivered Custody executable.
The [infrastructure contract](../technical/network-route-node.md#proposed-installed-infrastructure)
names the separate exact targets, custody, command/tool and native lifecycle
boundary under [accepted ADR-0123](../adr/0123-bind-installed-infrastructure-generations.md).
Its acceptance and an exact public bootstrap receipt for future installed
execution remain distinct decisions. The Endpoint-only signer below and its
prior receipts cannot be used with additional Source targets.

## Protected operation on Linux

Build the two adapters explicitly from their source files:

`make release-operation-compile-check` vets and cross-compiles the explicit Linux
adapters. It is required by `quick-check` and the complete `check` gate;
compilation is not a key/signing-operation or installed qualification result.

The Endpoint signing adapter uses the maintained new Enrollment validator for
the exact protected resources and the new Release verifier for both signed
targets. Its two fresh diagnostic histories do not supply a participant's
independent initial pin or replace that participant's retained Release floors.

```sh
go build -trimpath -buildvcs=false -o /absolute/new/prepare-release-keys ./scripts/prepare-qualification-release-keys.go
go build -trimpath -buildvcs=false -o /absolute/new/sign-release ./scripts/sign-qualification-release.go
```

Run on the selected root-controlled release host. Supply previously absent
absolute output directories under root-owned direct ancestors with no group or
other write permissions. Private keys are PKCS#8 files protected by root-only
filesystem permissions; these files are not encrypted Custody Vaults and add
no Custody unlock or general Authority signing interface.

```sh
/absolute/new/prepare-release-keys /root/new-release-keys > /root/new-public-key-receipt.json
/absolute/new/sign-release /root/public-plan.json /root/new-release-keys /root/new-release-metadata > /root/new-public-signing-receipt.json
```

Key creation uses a new `0700` directory and exclusive `0600` files, syncs
outputs and ancestors before a public acknowledgement, and never overwrites an
existing directory. Signing admits exactly five distinct keys with the existing
ordinary 3-of-5 roles. It checks descriptor/resources and common target facts,
then verifies both targets through separate fresh diagnostic Release floor
roots before writing the four metadata files. Those verification roots do not
alter participant floors and are not bundle entries.

Any error or interruption leaves its partial output for inspection and emits
no success acknowledgement. Do not reuse that directory or infer completion
from its existence. Preserve the original refusal before an explicit new
operation. A file-size-limit failure exercises bounded write refusal; it is
not a power-loss durability qualification.

## Assembly and acceptance boundary

### Source public trust preparation

`ardents-next source prepare-trust <public-plan> <fresh-output>` prepares public
transport inputs from **externally supplied credentials**. Certificate/key/CA
issuance, operational trust delivery, rotation/revocation and hot reload remain
external responsibilities. This finite operation supplies no State or startup
authority. Runtime alone reads its matching private pair and checks certificates
again at each handshake using State's sole trusted clock. The
fresh output requires exclusive creation and successful file and directory sync. The plan and the six public certificate and CA inputs
may be read from separate root-controlled directories. Preparation
compares the certificate and CA digests with the plan and rechecks every
original file through publication.

The development `source serve` command verifies the original plan,
certificate, matching private key and client CA before opening State. Supply
direct single-link files and restrict the private key to its invoking user.
The process uses its loaded credentials through joined shutdown. A fresh launch
reads and checks its own inputs. State continues to observe the clock file.

The plan is one complete JSON object, at most 64 KiB, with no unknown, duplicate,
null, missing or trailing fields. Its exact fields are:

- `schema`: `ardents-source-trust-preparation-v1`;
- `reference_time`: canonical whole-second UTC RFC3339, at most five minutes
  behind or one minute ahead of the preparation host clock, rechecked through
  commit. It is only an offline X.509 observation;
- `clock_observed_at`: a **separate** existing runtime Source-plan time
  declaration; State independently verifies it and the declared live clock file;
- `client`: the complete existing `ardents-headless-runtime-v2` declaration,
  including all its named fields and both permission objects (`request_path`,
  `response_path`, exact three-element `maxima`). It is retained as a local
  declaration, not accepted Installation startup;
- `client_certificate`, `client_root`: each exactly `{path, sha256}`, with an
  absolute public PEM path and independently reviewed lowercase SHA-256 of the
  **complete file bytes**;
- `client_leaf_key_digest`: independently reviewed lowercase Source pin;
  `client_private_key`: opaque absolute external runtime key path;
- `order_seed`: nonzero lowercase 32-byte hex; `materialization_index`: integer
  0..63; `refresh_interval_ms`: integer 100..60000;
- `sources`: exactly two objects, each with `identity` (nonzero lowercase
  32-byte hex), `family`, `endpoint_handle`, literal-IP/nonzero-port `address`,
  `server_name`, public `certificate` and `root` objects as above,
  `leaf_key_digest`, opaque external `private_key`, `state_root` and
  `participation_root`.

Each public PEM is at most 64 KiB and contains only 1..4 certificate blocks,
with no mixed/private/trailing material. Explicit CA roots, chain, EKU, name and
reference validity are checked by the new Source owner. The exact compatible
leaf pin is SHA-256 of ASCII `ardents-h3-source-transport-key-v1`, one zero byte
and the raw Ed25519 public key; it is neither SPKI nor a raw-key hash. Distinct
Source identities/families/handles/addresses/keys and separate client/State
authority keys retain the same runtime collision rules. Declared families never
prove independent effective control. There is no TOFU or system-root fallback.

The output is exactly ten 0600 files in one fresh 0700 directory:
`client-certificate.pem`, `client-root.pem`, each
`source-1-certificate.pem` / `source-2-certificate.pem` and corresponding
`source-1-root.pem` / `source-2-root.pem`, `source-1-serve.json`,
`source-2-serve.json`, `client-source.json`, `client-headless.json`.
Serve files directly use `ardents-next source serve`; client files directly use
the existing installed Source declaration/projection. No JSON editing or second
runtime schema is required. All six runtime State/participation roots are
separate from each other and output; none is opened. Private declarations are
distinct, outside output and never opened, generated, copied or exported. Their
presence cannot attest runtime key match/access. Private paths never appear in
stdout or diagnostics. The receipt hashes local plans but grants no authority.

The caller must be Linux root with root-controlled, non-group/other-writable
direct ancestors. Original public descriptors must be root-owned single-link
regular files with group and other write access disabled. The Source trust plan
and its root-owned 0700 output parent must remain under root control. Original bytes/inodes/access and every
ancestor remain retained and reobserved through the 30-second operation. The
finite writer performs exclusive creation, file sync/close, directory/parent
sync and exact readback/inventory **after the final original-input barrier**.
Physical close/join precedes receipt delivery. Cancellation, partial output,
replacement and independent close/sync/receipt failures remain failed original
outcomes; prefixes remain incomplete and cannot be adopted, overwritten or
cleaned by a later invocation. No listener, process, State root or floor effect
is admitted offline. The real runtime consumer still independently admits each
process/profile, State and key pair; a successful preparation receipt cannot
repair a later refusal.

### Initial State and Node keys

`ardents-next network prepare-initial-keys <public-plan> <fresh-private-directory>`
is the one-shot new composition producer. Both paths must be canonical absolute
paths. The direct root-owned public plan is at most 1024 bytes and has exactly
`schema: "ardents-initial-keys-plan-v1"`, `operation: "prepare-initial-keys"`
and integral `node_count` from 1 through 64. Duplicate, unknown, mixed, trailing
or supplied private/seed fields refuse. The production command uses fresh
standard-library OS-backed randomness for every Ed25519 key and refuses the
whole attempt on a repeated public key; it never redraws a role or identity.

The actual Linux root and direct-ancestor admission below applies.
The parent must be 0700, every direct ancestor root-owned without group/other
write, and the destination previously absent. A fresh 0700 directory contains
exclusive 0600 canonical complete PKCS8 files `state-key.pem`, ordered
`node-00-key.pem` through the requested final Node, and `public-receipt.json`.
Original descriptors, inodes, access, exact bytes, closed inventory and
file/directory/parent durability barriers precede joined Close and success.
Symlinks, hardlinks, replacements and existing destinations refuse.

The public receipt names each purpose, Node index, basename, public key and
SHA-256 of that public key, with signature, State acceptance, installed
qualification and independent custody explicitly false. It contains no private
bytes or arbitrary private path. The same receipt is returned on standard output
only after output completion. Any failure, including final receipt delivery or
cancellation, remains failed even if files or a receipt already exist. Retain
incomplete output; a later invocation cannot adopt, overwrite or clean it.

All owned key, seed, DER, PEM and private readback buffers are cleared after
their synchronous users and original descriptors join, on success and refusal.
These are root-controlled plaintext files, not encrypted Vaults; root, kernel
and Go runtime internals may observe plaintext, and absolute memory erasure is
not promised. No private material enters Network. Separate public preparation,
independent signer admission and State acceptance are still required. NodeID
is separately supplied; no Network identity, duty, floor, Source trust or other
authority is generated. A State key may be separately pinned for Epoch and
profile under the existing contract. Verification uses isolated development keys;
operational bootstrap receipt acceptance remains separate under ADR-0120.

### Fixed-purpose signing

#### Local Node certificate

Canonical Control's bounded Forwarding path uses `forwarding prepare-node-key`,
`prepare-node-record`, `sign-node-record` and `prepare-node-certificate` as
specified in the [command reference](../reference/commands.md). The public flags
produce the canonical `ardents-forwarding-node-record-plan-v1` declaration and
unsigned Record; no hidden JSON editing or fixture-key extraction is required.
Its frozen reference and original Node facts enforce the same time, secret,
X.509 and joined-output rules below. The certificate command consumes that exact
declaration, signed Record, reviewed signed-Record SHA-256, protected Node key and
fresh output. Public receipts explicitly mark State acceptance, installed
qualification and runtime authority false. This separate canonical composition
calls only the new Epoch owner and native mechanisms; no Next process or old
runtime supplies its successful authority.

`ardents-next network prepare-node-certificate <public-plan> <signed-record>
<reviewed-record-sha256> <original-node-key> <fresh-output-directory>` produces
one public `node-certificate.pem` and a public stdout receipt. Paths are canonical
absolute paths; the separately reviewed lowercase commitment covers the entire
signed Record. The closed `ardents-node-certificate-plan-v1` object has exactly
`schema`, `reference_time` and `record`. The latter is the complete matching
`ardents-initial-node-record-plan-v1` public declaration, including its separately
bound public Node key. Canonical preparation and ordinary signed ARNR-v2
generation-one verification must agree exactly; both selected Carriers are
admitted and the Record keeps the Carrier it declares.
CSR, arbitrary subject/extensions, CA requests and mixed purposes refuse.

The protected native input, finite reference and output rules of the initial
signers below apply unchanged. Validity is exactly the Record interval, at most
seven days in whole UTC seconds. Both original reference and actual time must
remain inside it; the original reference stays within five minutes past/one
minute future. Checks follow I/O and precede crypto/output commit and final
acknowledgement. No renewal or interval shift is supplied. Standard-library
crypto/rand, Ed25519 and X.509 produce one self-signed leaf with empty subject,
CA=false, DigitalSignature and server/client transport EKUs. Its random positive
serial is not a Node identity. The actual encoded leaf is parsed and its
signature/key/interval/closed profile verified separately before output.

Only the existing original root-protected canonical PKCS8 Node key is read;
it is neither copied to output nor replaced. No State root, socket or process
is opened. Original descriptors/bytes/access/ancestors remain retained through
finite exclusive 0700/0600 output, sync/Close/readback and final inventory after
the last original-input barrier. Uncertain output remains incomplete and cannot
be adopted, overwritten or cleaned by another invocation. Cancellation, expiry,
randomness, physical and receipt failures stay failed. Owned private copies
are cleared after synchronous users/physical join; absolute Go/kernel erasure
is not promised. Public output contains no private bytes, paths or arbitrary
native errors. Receipt marks State acceptance and installed qualification false.
Self-signature grants no membership or runtime readiness; State, Node and Route
independently admit their exact authority/process/credential/lifetime. Source
X.509 trust, installed infrastructure and ADR-0120 bootstrap receipt remain
separate boundaries.

#### Initial and profile signing

`ardents-next network sign-closed-profile` takes the same ordered arguments as
the initial signers below: public plan, exact `profile.unsigned`, independently
reviewed lowercase SHA-256, protected private-key path and fresh output directory.
Its closed schema is `ardents-closed-profile-signing-plan-v1`, with exactly
`reference_time`, `state_authority_key` and `profile` after `schema`. The latter
is the complete public preparation plan, either `ardents-closed-profile-plan-v1`
(ARDCPR03) or `ardents-delegated-profile-plan-v1` (ARDCPR04).
The explicit public `state_authority_key` is the independently pinned State
signing authority from the admitted State trust configuration. It is not inferred
from the private key or the profile's separate `issuance_authority_key`.
The State pin must differ from the Admission authority, Permission signer
and schedule signer.
The command reprepares and compares every unsigned byte and reviewed commitment,
then obtains the validated fixed signing transcript from new Network closedprofile.
It verifies the exact signed bytes under that State pin and public context before
writing only `profile.bin`. This proves signature and public grammar; State alone
joins current Epoch/Record/role/issuer facts and commits acceptance and floors.

The original native custody, finite reference, post-I/O checks, durable output
and failure rules below also apply. The hourly profile lasts at most six
hours. The delegated profile contains at most six consecutive 30-minute
cohorts with three classes each. Actual signing and final
acknowledgement must remain inside the original interval. Profile contains no
Carrier field and signing grants no transport participation. Unknown, mixed or
retired schemas refuse. No State root, key generation, Custody extension, generic
signing service, rotation/history policy or installed claim is introduced.
Only isolated supplied test authorities qualify engineering verification;
operational bootstrap receipt acceptance remains separate under ADR-0120.

New isolated composition offers `ardents-next network sign-initial-node-record`
and `sign-initial-epoch`. Each takes, in order, an absolute public signing plan,
exact public preparation artifact, independently reviewed lowercase SHA-256 pin,
original protected private key path and fresh output directory. Plans use
`ardents-initial-node-record-signing-plan-v1` with `reference_time` and `record`,
or `ardents-initial-epoch-signing-plan-v1` with `reference_time` and `epoch`.
The nested object is the exact corresponding new public preparation plan.
These commands reprepare canonical bytes before signature; a digest alone is
never signing authority. Node Record uses its exact matching Node key; Epoch
uses exactly one matching pinned initial State key, with ordinary signed Record,
Epoch and materialization verification. They admit TCP/TLS only.

Linux root, root-owned non-group/other-writable direct ancestors, one original
root-owned single-link regular 0600 PKCS#8 Ed25519 file (at most 16 KiB), and
root-controlled output are required. Public inputs are retained
bounded direct root-owned files without group/other write. The output parent
must be 0700. Original descriptors, bytes, access and links are reobserved
through use and commit. Key encoding is canonical unencrypted version-zero
PKCS#8 Ed25519 with one seed and no attributes, parameters or trailing DER.
Original reference is at most five minutes past or one
minute future; canonical whole-second UTC validity contains both it and actual
signing time, and spans at most seven days. Failure retains incomplete output
and independent native errors; repeated invocation never adopts a destination.
Plaintext key files are not encrypted Vaults. Owned key/DER/raw copies are cleared
after joined use; root, kernel and runtime may still observe plaintext, and
absolute memory erasure is not claimed. No operational ceremony, new trust,
key generation or installed acceptance follows from these
engineering operations. ADR-0120 bootstrap receipt acceptance remains separate.

The maintained initial Network preparation under ADR-0120 is the isolated new
public composition: `ardents-next network prepare-initial-node-record` and
`prepare-initial-epoch`
([command reference](../reference/commands.md#public-network-preparation-in-the-isolated-command)).
Both take one absolute public plan and one previously absent absolute output
directory. The Node plan schema is `ardents-initial-node-record-plan-v1` with
explicit Network/Node identities, valid host/port, canonical ASCII family text,
finite whole-second validity, the closed TCP/TLS Carrier and capacity 1..1024;
NodeID and its public key are distinct explicit facts. The output is
`node-record.signing-input`, unsigned existing ARNR-v2 bytes with generation
one and closed capability two.

Sign each exact message separately with its matching Node identity key before
Epoch preparation. The Epoch plan schema is `ardents-initial-epoch-plan-v1`:
supply 1..64 signed Records in the exact intended Source order, 1..16 strictly
ordered Role Domains, nonzero Network/assignment seed, finite validity covered
by every Record, and 1..16 distinct public State authority keys. Preparation
reuses ordinary Record evaluation and refuses any rejection/collision,
including a Node key reused as a State authority. It computes actual
input/view/rejection commitments, family/capacity/Domain summaries and
deterministic assignments. The output `epoch.unsigned` is existing AREP-v3
with Epoch one, zero predecessor, closed Route profile and no retired
interactive Gateway/Transit projection.

These public commands create exclusive `0700`/`0600` outputs and synchronize
files/directories before acknowledgement; retain partial outputs on failure.
They sign no Record or Epoch and admit no State. Separate State signatures over
the actual unsigned Epoch digest, ordinary verification/materializations,
closed profile and Source delivery preparation remain required. Never use test
fixtures, copied historical authorities or cleared floors as operational input.
The former `ardents-control prepare-qualification-node-record` /
`prepare-qualification-epoch` routes retired with ADR-0127 (#647) and return
typed before-effect refusals pointing at these successor commands; the
canonical ARNR-v2/AREP-v3 wire bytes are unchanged.

Initial State and Node key birth uses the maintained
`ardents-next network prepare-initial-keys` operation specified in
[Initial State and Node keys](#initial-state-and-node-keys) above; it replaces
the retired `scripts/prepare-qualification-network-keys.go` adapter (ADR-0127,
#647). Keep these roles separate from Release, Source and Custody keys. The
closed-profile signer must be one of the configured pinned State authorities;
the single initial State key can fulfill that State-owned signing
responsibility. Never reuse diagnostic keys in the admitted qualification
operation.

Record and Epoch signing uses the maintained
`ardents-next network sign-initial-node-record` / `sign-initial-epoch`
operations specified in [Initial and profile signing](#initial-and-profile-signing)
above; they replace the retired `scripts/sign-qualification-network.go`
adapter (ADR-0127, #647). The Record public key must match the supplied Node
key; the Epoch operation admits exactly one matching initial State key, signs
the reprepared unsigned digest, runs ordinary Epoch verification, derives every
materialization and verifies again with all materials required. No State root,
floor, Source credential or installed process is created, and the receipt
explicitly leaves State acceptance and installed qualification false.

The ACA1 disclosure preparation and signing operations are retired (ADR-0127,
#647): `ardents-control prepare-qualification-evidence` and
`prepare-qualification-catalog` return typed before-effect refusals, and
`scripts/prepare-qualification-alpha-evidence.go`,
`scripts/prepare-qualification-alpha-catalog.go`,
`scripts/prepare-qualification-alpha-keys.go` and
`scripts/sign-qualification-alpha.go` are removed. No maintained ACA1 signing
or inspection operation remains; the catalog was disclosure-only and never
granted Release, Network or Endpoint authority.

The enrollment v3 descriptor grammar is unchanged (ADR-0112/ADR-0119): the
bundle still binds the exact companion inventory `catalog.ac1`, `release.ac1`,
`network.ac1`, `compatibility.ac1`, `catalog.pub`, `release.pub`,
`network.pub`, `compatibility.pub` and `corpus.pub`. These bytes remain
digest-bound retained evidence; the maintained packaging lane supplies them as
inert inventory (see `packaging/alpha-bundle/test.sh`), and the successor
enrollment verifier checks their digests like every other static entry.
Supplying them grants no disclosure authority, and no maintained reader
verifies their signatures. Existing signed ACA1 bundles and inspection floors
stay on disk byte-for-byte with no maintained reader, converter or deleter
(ADR-0124).

The four metadata files alone are not the complete bundle. Supply the exact
signed Network companions and the retained-evidence alpha-control companion
inventory required by the unchanged v3 grammar; keep authority roles separate.
Supply exact signed descriptor/resources and
all required static companions to the maintained alpha-bundle assembler.
Verify the complete 27-entry unpacked inventory and collect its manifest digest.
Wrong-pin, mixed/expired metadata, resource substitution and incomplete inventory
must refuse. Do not copy the signing verification roots or private keys into
the bundle.

Present the completed public root commitments, artifact digests, bounded
artifact-admission evidence and manifest digest to the Product Owner. Installed
execution waits for that exact bootstrap receipt to be accepted. Record the
same-operator trust boundary honestly; this does not prove independent initial
delivery. Two installed Endpoint roots, public Custody/permission operations,
both Carrier journeys and actual containment/empty-scope observations remain
separate acceptance evidence.

### Descriptor-role public resource preparation

Use the canonical Descriptor public commands in the [command reference](../reference/commands.md#descriptor-role-public-preparation).
After the #604 FJD stage D signing cutover the bound program is the static
`ardents-next` binary and the bound template is the canonical platform unit
template at `internal/host/systemd/infrastructure.service.in`. Keep the actual program, platform template, infrastructure
descriptor and four Release metadata files as the exact seven-file inventory
input; public preparation cannot supply signatures, independently delivered
first trust or operational build qualification. Record original input/output
hashes and retain failures. No live Store, State, credential, allowance or
process is opened by these public commands. The former fixed
`descriptorinstallation.Template` and `cmd/ardents-node` program binding retired
with the transitional orchestration.
