# Command reference

Run `ardents --help` for participant commands, `ardents help operator` for
host and infrastructure entry points, and `ardents help release` for packaging
and signed infrastructure artifact preparation.

| Role | Receives or installs | Action |
|---|---|---|
| Participant reading a document | Protected Endpoint delivery on the selected Ubuntu profile, including its confined worker | Run `ardents read CONNECTION_SOCKET` and enter a Target Link on standard input. |
| Participant publishing a document | The same Endpoint delivery with the Publisher role and local Administration permission | Run `ardents publish ADMINISTRATION_SOCKET DOCUMENT`, then `ardents link ADMINISTRATION_SOCKET`. Withdraw with `ardents endpoint withdraw ADMINISTRATION_SOCKET`. |
| Participant exchanging arbitrary data | Protected Ubuntu Endpoint with the confined byte-stream profile and local Connection permission | Run `ardents stream connect APPLICATION_SOCKET --link-file PRIVATE_LINK_FILE`. Send and receive bytes through standard input and output. |
| Service operator accepting an arbitrary-data exchange | The same protected Endpoint with local Administration permission | Run `ardents stream publish ADMINISTRATION_SOCKET`, then obtain the Link with `ardents link ADMINISTRATION_SOCKET`. The first command attaches standard input and output to the exchange. |
| Endpoint host operator | Independently pinned v6 Endpoint bundle or platform package | Run `ardents enrollment verify BUNDLE MANIFEST_SHA256`, then follow [protected Endpoint platform delivery](#protected-endpoint-platform-delivery). The installed service manager invokes `endpoint start-installed` and the fixed Application worker. |
| Network infrastructure operator | Separate signed distribution and configuration for the assigned Source or Node duty | Use [the fixed infrastructure unit template](../../internal/host/systemd/infrastructure.service.in). Provision trust and bind the launch declaration to the assigned role. The service manager invokes `source serve-retained` or the selected `node` duty. |
| Offline Service or Admission Authority operator | Independently authenticated [standalone Custody executable](#ardents-custody) and a separate encrypted Vault | Run `ardents-custody create-service-authority` or `ardents-custody create-admission-authority` with the listed flags. The same utility issues, verifies and handles locked recovery. |
| Release or qualification operator | Reviewed source, the pinned toolchain and an admitted stand for installed checks | Run `ardents enrollment check-candidate BUNDLE` for the packaging check. The installed worker is a signed resource, and qualification workers are built only by their test recipes. |

The Endpoint candidate exposes bidirectional Application streams and the existing document application.
The product target is protected exchange of ordered Application bytes.
Applications own the meaning and presentation of messages, images, audio,
documents and files.

Build `ardents` from the reviewed source:

```sh
go build -trimpath -buildvcs=false -o ardents ./cmd/ardents-next
```

`ardents infrastructure provision forwarding prepare-profile --network-id HEX32
--authority-key HEX32 --issuance-authority-key HEX32 --bundle ABSOLUTE_BUNDLE
--token-inventory ABSOLUTE_PUBLIC_INVENTORY --duty NODE_HEX32:DOMAIN:SUBROLE
--output FRESH_ABSOLUTE_DIRECTORY` prepares only the initial signed Epoch's
hourly ARDCPR03 profile. Repeat `--duty` up to 32 times in canonical Node-ID order;
every other option is required once. Domains/subroles are the existing closed
profile numbers. No role or family is selected automatically. The genuine
canonical token-key producer's public inventory supplies the fixed aligned
interval and keys; its issuer/public Node signer must match the actual Epoch.
The State pin and separate permission authority pin must be independently
reviewed. The exact signed Epoch, canonical key cohorts, Record references,
domain assignments and profile interval are verified before output. In a protected
root-owned directory, fresh output contains `profile-plan.json` and `profile.unsigned`.

`ardents infrastructure provision forwarding sign-profile PLAN PREPARED REVIEWED_SHA256 STATE_KEY
FRESH_OUTPUT` rebuilds that exact original public preparation before reading
the matching root-owned 0600 PKCS8 State key and writes only `profile.bin`.
The frozen preparation reference allows five minutes of elapsed time and one
minute of future skew within the original profile interval; it is never renewed
by signing. Unknown/duplicate scalar options, changed bytes or pins, conflicting
roles, stale time, wrong signer and existing/partial output refuse without
adoption or reset. Receipt SHA names the unsigned/signed artifact respectively;
State acceptance, runtime authority and installed qualification remain false.
State must independently authenticate and persist this profile before use.

`ardents infrastructure provision forwarding prepare-token-keys --network-id HEX32
--issuer-node-id HEX32 --issuer-node-key HEX32 --start UTC_HOUR --end UTC_HOUR
--output FRESH_ABSOLUTE_DIRECTORY` prepares one to six aligned UTC hours of
offline Admission material. Each scalar option is required exactly once. The
public issuer Node key is explicit; this command opens no Node private key and
appoints no issuer. Run as root with an existing root-owned
0700 output parent. The new output contains `token-key-plan.json`, Admission's
private `material` root and the separate public `public/token-inventory.json`.
Only the public inventory SHA-256 and false authority/qualification flags reach
stdout. Retain the private material root separately from public distribution;
the public file cannot authorize issuance or replace a Node-signed issuer
profile or State-signed closed profile. Existing or partial output refuses
without adoption or reset. Cancellation joins original Admission/native users;
no installed Node/Issuer, token issuance or bootstrap acceptance occurs.

Canonical Linux `ardents infrastructure provision forwarding prepare-state-key FRESH_PRIVATE_OUTPUT`
creates a separate protected `state-key.pem` and returns only its public key.
It grants no installed trust or State acceptance. `forwarding prepare-epoch`
requires `--network-id`, `--authority-key`, `--assignment-seed`, `--node-id`,
`--valid-from`, `--valid-until`, `--domain`, `--record-plan`, `--record` and
`--output`. Repeat `--domain` in canonical order (1..16), and pair each of 1..64
`--record-plan` paths with the corresponding `--record` in the supplied order.
These are actual outputs from Node Record preparation/signing; no JSON editing
or private Node-key read is required. The fixed seed is never redrawn. It writes
`epoch-plan.json` and `epoch.unsigned`. The selected Node must occur in the exact
signed inputs; selecting its proof does not select or grant a duty.

`forwarding sign-epoch PLAN PREPARED REVIEWED_SHA256 STATE_KEY FRESH_OUTPUT`
rebuilds exact AREP-v3 genesis bytes, matches the reviewed unsigned commitment,
and only then admits the protected matching State key. This bounded producer
supports one explicit State authority and threshold one; it neither changes
runtime trust nor weakens another configured threshold. New Epoch verifies the
actual signature and every signed Record. Output is exactly `epoch.bin`,
`material.bin` and `state-bundle.bin`, containing all inputs and one verified
proof for the explicitly selected Node, including a nonzero candidate index.
Original reference/current time checks, exclusive output and joined key/input
custody remain mandatory through acknowledgement. Historical Node declaration
references authenticate no current operation; their signed facts must still
cover the Epoch under its owning verifier. Receipts mark State acceptance,
installed qualification and runtime authority false. There is no Source serving
right, automatic successor, assignment redraw or output adoption.

Canonical Linux `ardents infrastructure provision forwarding prepare-node-key FRESH_PRIVATE_OUTPUT`
creates one protected `node-key.pem` and prints only its public key. It creates
no NodeID, effective family, State authority or membership.
`forwarding prepare-node-record` requires exactly `--network-id`, `--node-id`,
`--node-key`, `--family`, `--endpoint`, `--valid-from`, `--valid-until`,
`--capacity` and `--output`, plus the one optional flag `--carrier`, which
names `ardents-carrier-quic-v2`; without it the Record declares
`ardents-carrier-tcp-tls-v2`, and an absent Carrier keeps every earlier plan's
exact bytes. Network ID, NodeID and public key are separately supplied
lowercase 32-byte hex values. The endpoint is canonical literal IP with an
unprivileged port, used by the declared Carrier; validity is whole-second UTC
RFC3339, at most seven days. Capacity is 1..1024. It creates
`node-record-plan.json` and `node-record.signing-input` in fresh protected
output, without opening a private key or assigning a duty. `sign-node-record`
and `prepare-node-certificate` verify the signed Record against that plan on
either Carrier.

`forwarding sign-node-record PLAN PREPARED REVIEWED_SHA256 NODE_KEY FRESH_OUTPUT`
reconstructs the exact unsigned Record from that public plan and matches the
reviewed SHA-256 before admitting the original protected matching Node key.
It writes only `node-record.bin`. Then `forwarding prepare-node-certificate
PLAN SIGNED_RECORD REVIEWED_SHA256 NODE_KEY FRESH_OUTPUT` verifies the entire
signed Record and writes only `node-certificate.pem`. Each frozen preparation
reference must remain within five minutes past/one minute future and inside
the original validity interval through final acknowledgement. Outputs are
exclusive; existing or partial output is never adopted or overwritten. Public
receipts mark State acceptance, installed qualification and runtime authority
false. These are fixed offline Node purposes, with no Source/Next backend,
generic signer, exported private key or accepting State/process right.

On Linux, `ardents-next infrastructure prepare-runtime-descriptor forwarding
<release-identity> <positive-version> <program> <unit-template> <fresh-output>`
writes `infrastructure-forwarding.json`. The corresponding
`infrastructure prepare-runtime-inventory forwarding` command consumes the
exact seven-file distribution and writes `infrastructure-enrollment.json`.
Both operations retain root-controlled originals through durable readback.
`forwarding prepare-hosting`, `forwarding prepare-state`,
`forwarding prepare-template`, `forwarding prepare-request` and
`forwarding prepare-plan` were removed with the
transitional preparation (ADR-0125). Unknown operations exit with code 2
before reading any input. Use [the fixed infrastructure unit template](../../internal/host/systemd/infrastructure.service.in) for Forwarding. The platform-led Forwarding lifecycle
owns Hosting/State preparation and installed delivery. The generic network
authority preparation above (profile/token-keys/epoch/node-*) and the
descriptor/inventory preparation remain available.

The separate Linux Forwarding Release producers are:

```text
ardents infrastructure sign-release forwarding prepare-release-keys FRESH_PRIVATE_OUTPUT
ardents infrastructure sign-release forwarding prepare-release-plan --network NETWORK --reference RFC3339 --expires RFC3339 --program NODE --descriptor DESCRIPTOR --template TEMPLATE --program-custom PUBLIC_CLAIMS --generation-custom PUBLIC_CLAIMS --output FRESH_PLAN_OUTPUT
ardents infrastructure sign-release forwarding sign-initial-release PUBLIC_PLAN PRIVATE_KEYS FRESH_METADATA FRESH_VERIFICATION
ardents infrastructure sign-release forwarding prepare-forward-release-plan --network NETWORK --reference RFC3339 --expires RFC3339 --program NODE --descriptor DESCRIPTOR --template TEMPLATE --program-custom PUBLIC_CLAIMS --generation-custom PUBLIC_CLAIMS --output FRESH_PLAN_OUTPUT
ardents infrastructure sign-release forwarding sign-forward-release PUBLIC_PLAN PRIVATE_KEYS FRESH_METADATA FRESH_VERIFICATION PREDECESSOR_DISTRIBUTION
```

Before initial signing, use the canonical `prepare-release-plan` producer above
with reviewed public claims and fresh protected keys. The former
[controlled Forwarding build and public-plan tools](../operations/qualification-release.md#forwarding-infrastructure-artifact-component)
(`prepare-forwarding-release-plan.py` and its build-records native control)
retired with the transitional Forwarding orchestration (#604 FJD stage D,
ADR-0125); a new-path Forwarding candidate build and release plan builder is a
separate follow-up, exactly as for Source (#604 stage 1.6). Build records and
signatures do not grant independent builders, a participant first pin or the
separate bootstrap acceptance.

Key preparation creates five distinct Ed25519 PKCS8 files, `release-key-1.pem`
through `release-key-5.pem`, under an exclusive root-owned 0700 directory;
the files are 0600. Its receipt contains only public keys and commitments. Plan
preparation retains the exact public artifact and reviewed claim files and writes
`forwarding-release-plan.json` with schema
`ardents-forwarding-initial-release-plan-v1`. It requires all nine flags exactly
once, version one, the exact canonical platform unit template
(`internal/host/systemd/infrastructure.service.in`) and an actual static Linux-amd64
`ardents-next` executable (the #604 FJD stage D signing cutover). It invents no
build or qualification claim. The
public claims must describe the actual artifacts and evidence; component fixture
claims are not operational qualification or independent builds.

Signing retains that plan, the original five-key directory and protected inputs,
checks current time, signs the existing Release root/targets/snapshot/timestamp
metadata with threshold three of five and exactly the Node and Forwarding
descriptor targets, then obtains two coherent authorizations from Release in a
separate fresh verification history before publishing metadata. Every input,
secret and output user joins before success. Partial output remains retained
and cannot be adopted as a fresh retry. Reference time must be within five
minutes behind or one minute ahead of current UTC; expiry is later and at most
seven days after reference. Neither public receipt nor self-verification supplies
the independently delivered initial pin, installation or bootstrap acceptance.
Source, Endpoint and forward-replacement signing plans are refused by this
initial-only purpose.

The separate forward purpose accepts schema
`ardents-forwarding-forward-release-plan-v1` and a descriptor version strictly
greater than the exact complete eight-file predecessor distribution. The same
five private keys must match its original three-of-five Root roles; Root bytes
remain exact, preserving the independently delivered initial pin. Before any
forward signature, a fresh diagnostic Release history verifies the predecessor's
actual coherent Node/Forwarding pair. New Targets, Snapshot and Timestamp versions
each advance by one with matching version/hash references, then the new pair
advances that same diagnostic history. Protected predecessor files and namespaces
remain retained through output. Missing/changed/stale/mixed predecessor authority,
different keys, exhausted metadata versions or non-forward descriptors refuse.
No timestamp-only purpose, Root rotation or Source target enters this operation.
The canonical `prepare-forward-release-plan` producer emits this separate plan
from reviewed public claims and a forward descriptor, without JSON editing; the
former public build-plan script's `--forward` switch retired with the
transitional Forwarding orchestration (#604 FJD stage D, ADR-0125). Its
signatures and diagnostic floors remain separate from the platform-led
lifecycle's actual retained trust, forward program change and bootstrap
acceptance. Existing partial output or diagnostic history is never reused.

The Linux-amd64 infrastructure commands in `ardents-next` implement public
artifact preparation and separate Source authentication under ADR-0123:

- `infrastructure prepare-runtime-descriptor <role> <release-identity> <positive-version> <program> <unit-template> <fresh-output>` writes `infrastructure-<role>.json`.
- `infrastructure prepare-runtime-inventory <role> <seven-file-directory> <fresh-output>` writes `infrastructure-enrollment.json` for the selected role and its signed metadata. The fixed roles are `source`, `forwarding`, `issuer`, `descriptor`, `introduction`, `join` and `authorization`.
- `infrastructure authenticate-initial <distribution> <independent-inventory-pin> <new-release-history> <environment> <network> <reference-time>` checks its actual executing artifact and two fresh Release proofs.
- `infrastructure authenticate-candidate <distribution> <retained-release-history> <environment> <network> <reference-time>` requires complete retained floors and supplies no initial-pin provenance.

The [platform-led Source lifecycle](../operations/source-platform-lifecycle.md)
owns Source pre-start and installation. Former `infrastructure preflight-initial`,
`infrastructure preflight-candidate` and `infrastructure install-initial-stopped`
invocations return the standard unknown-operation exit code 2 before reading inputs.

All paths are canonical absolute. Preparation retains root-controlled original
files and a fresh private output directory. Authentication refuses
overlapping distribution/history paths and symlink history ancestors before
effects, and uses the exact separate
seven-file inventory plus its inventory document; metadata retain their 1 MiB
per-file bound, descriptor/inventory 16 KiB, other artifacts 64 MiB. Reference
time is explicit RFC3339. All other invocations/platforms refuse. Once Release
floors exist, initial admission refuses; candidate authentication is the retained
route. Public output reports artifact checksums and the two verification outcomes
after joined Release Close, never serialized authorization or startup permission.
See the [operation](../operations/qualification-release.md#source-infrastructure-artifact-component).
None of the retained commands starts Source, provides a metadata signer,
replaces independent first-distribution trust or performs installation effects;
the [platform-led Source lifecycle](../operations/source-platform-lifecycle.md)
owns installation, start and program change.

The former preflight variants' read-only native observation and the
`ardents-source-preflight-v1` request grammar are retired with the transitional
Source orchestration (#604 stage 1.6, ADR-0125). The platform unit's
`platform check` ExecStartPre gate and `source serve-retained` replace the
transitional preflight/installation admission path; see the
[operator procedure](../operations/source-platform-lifecycle.md).

`ardents-next source repair-retained <source.json>` is the Linux operator's
explicit repair for a dead platform Source's sole retained serving producer.
Run outside the service as the fixed `ardents-source` account, using its original
root-controlled public plan, retained roots and loaded stopped/failed fixed unit.
The command loads no private transport key. It requires authenticated consistent
State/floors, both retained leases, the actual original manager and empty kernel
cgroup; other obligations and partial histories refuse without pre-commit writes.
It emits `repaired` only after actual cleanup. This abandons a dead invocation,
not a successful SourceCompletion; relaunch independently repeats the mandatory
platform check and producer Claim. See the [operator procedure](../operations/source-platform-lifecycle.md).

`ardents-next source prepare-trust <public-plan> <fresh-output>` performs one
30-second offline public observation and prepares exactly two Sources and one
client. All paths are canonical absolute. Its closed schema is
`ardents-source-trust-preparation-v1`; see the
[complete input/output and custody contract](../operations/qualification-release.md#source-public-trust-preparation).
It reads supplied public chains/roots against independently reviewed SHA-256
commitments and Source leaf pins, never the three declared private-key paths.
Outputs are existing `source serve` plans, `ardents-source-plan-v1` acquisition
declarations and the supplied `ardents-headless-runtime-v2` declaration, with
directly usable public paths. A public receipt lists only artifact basenames,
hashes and `offline-public-observation`. Local configuration files contain paths
and remain local. On Linux the command requires root-controlled public inputs
and a fresh protected destination. This supplies no CA issuance, State acceptance, Installation
startup, operational trust or independent-family evidence.

`ardents-next network prepare-initial-keys <public-plan> <fresh-private-directory>`
creates one State and 1..64 distinct Node Ed25519 keys in a fresh protected
root-owned Linux directory. The closed public plan has schema
`ardents-initial-keys-plan-v1`, operation `prepare-initial-keys` and integral
`node_count`. Files use canonical PKCS8 and compatible `state-key.pem` /
`node-NN-key.pem` basenames; the finite public receipt contains only purposes,
indices, basenames and public key commitments. No NodeID, Network identity,
signature, duty, State acceptance or independent custody is supplied. Existing
output refuses, including after failed receipt delivery. See the
[protected operation](../operations/qualification-release.md#initial-state-and-node-keys)
for input, secret lifetime, native prerequisites and retained-failure rules.


`ardents-next network sign-initial-node-record <public-plan> <prepared-artifact>
<reviewed-sha256> <private-key-path> <fresh-output>` and the distinct
`network sign-initial-epoch` and `network sign-closed-profile` forms perform one bounded offline signing
operation. All paths are canonical absolute. The strict signing schemas,
embedded preparation declarations, original protected-file/time requirements
and acceptance boundary are defined in
[qualification release](../operations/qualification-release.md#assembly-and-acceptance-boundary).
Record emits `node-record.bin`; Epoch emits `epoch.bin`, Source-ordered
`input-NN.bin` and accepted-View-ordered `material-NN.bin`. A successful public
receipt reports verified signatures and leaves State acceptance and installed
qualification false. Profile emits only `profile.bin`; its strict declaration
additionally supplies the independent `state_authority_key` pin, distinct from
the Admission authority inside the profile and from any delegated signers.
It signs the transcript for the exact nested plan, ARDCPR03 or ARDCPR04,
within the original profile interval and finite reference bounds.
No private bytes enter arguments or receipts. These
operations require root on Linux and refuse other platforms.

[ADR-0136](../adr/0136-return-quic-from-patched-official-source.md) returned QUIC
to the Carrier set of the nearest closed release on 2026-11-28, superseding
[ADR-0122](../adr/0122-select-tcp-only-closed-release.md) for the Carrier set.
The return is delivered in stages. The Carrier selection admits QUIC again
(#1081); until the both-Carrier qualification is accepted (#1082), no installed
role is qualified on QUIC. Recognized QUIC profiles are distinct signed
inputs executed by the Carrier their Node Record declares, with no enabling
switch or TCP fallback. Retained dual-Carrier receipts describe their original
artifacts and do not qualify this release.

Status: **current maintained command routes.** These commands exercise the
implemented closed-test-network Modules. They are not a public operator API,
installer, supported Node hosting profile, or compatibility promise for old
plans and results, except for explicitly documented bounded migration adapters.

[ADR-0117](../adr/0117-reset-closed-service-formats-to-v3.md) selects the
current Service v3 identities and fresh-root startup. A mixed set of old and
new Service artifacts is not a supported workflow.

Every command fails closed on malformed, unavailable, or unqualified input.
Its bounded input belongs to the owning Module; a plan is not an ambient
configuration format or an authority source.

## Infrastructure and Endpoint operator commands

The Endpoint distribution exposes `ardents`. Its Go command source is
`cmd/ardents-next`. Infrastructure examples using `ardents-next` refer to a
reviewed source build or the program bound by the role's signed distribution.
Follow that distribution's exact program and unit paths on managed hosts.

### Public Network preparation in the isolated command

The separate Linux-root offline certificate operation is:

```text
ardents-next network prepare-node-certificate <absolute-public-plan> <absolute-signed-record> <reviewed-record-sha256> <absolute-original-node-key> <fresh-output-directory>
```

Its closed schema `ardents-node-certificate-plan-v1` has exactly `schema`,
`reference_time` and `record` (the complete public initial Record declaration
below). The independently reviewed lowercase SHA-256 covers the entire signed
Record. One matching original protected Node key produces only public
`node-certificate.pem`; stdout returns `ardents-network-signed-v1` with operation,
certificate PEM SHA-256, verified signature and false State/installed claims.
The self-signed leaf has no subject identity or CA authority, and its interval
equals the verified Record. Exact native custody, finite reference, failure and
completion requirements are in the [operation owner](../operations/qualification-release.md#local-node-certificate).
It starts no runtime and grants no membership, duty or ready state.

On Linux with a private output directory, use:

```text
ardents-next network prepare-initial-node-record <absolute-plan> <fresh-output-directory>
ardents-next network prepare-initial-epoch <absolute-plan> <fresh-output-directory>
ardents-next network prepare-closed-profile <absolute-plan> <fresh-output-directory>
```

The plan is one public JSON object, at most 8 MiB. Names are exact lowercase
snake case, identifiers/public Ed25519 keys are 64 lowercase hex characters,
signed Record and SPKI bytes are lowercase hex, numbers are unsigned integers,
and times are whole-second canonical UTC RFC3339 (`...Z`). Duplicates, unknown,
missing, null, trailing and mixed-operation declarations refuse before output.
No private key, State root or signer field is accepted.

| Operation / schema | Required fields after `schema` | Artifact |
|---|---|---|
| `prepare-initial-node-record` / `ardents-initial-node-record-plan-v1` | `network_id`, `node_id`, `valid_from`, `valid_until`, `family`, `endpoint`, `carrier`, `capacity`, `public_key` | `node-record.signing-input` |
| `prepare-initial-epoch` / `ardents-initial-epoch-plan-v1` | `network_id`, `assignment_seed`, `valid_from`, `valid_until`, `domains`, `records`, `authority_keys` | `epoch.unsigned` |
| `prepare-closed-profile` / `ardents-closed-profile-plan-v1` | `network_id`, `state_generation`, `epoch_digest`, `issuer_node_id`, `issuance_authority_key`, `epoch`, `not_before`, `not_after`, `nodes`, `token_keys` | `profile.unsigned` |
| `prepare-closed-profile` / `ardents-delegated-profile-plan-v1` | Same fields plus `permission_signer_key`, `schedule_signer_key` and `permission_delegation` | `profile.unsigned` |

The hourly plan produces ARDCPR03 with a validity of at most six hours.
The [delegated plan](../technical/private-admission.md#delegation-for-short-permissions)
produces ARDCPR04. Encode the two 32-byte public keys and the 176-byte
delegation certificate as lowercase hex. Supply the unique Issuer (domain
2, subrole 6) and Authorization (domain 2, subrole 7) duties. Supply classes
1, 2 and 3 in order for each consecutive 30-minute interval starting at
`not_before` and ending at `not_after`. The limit of 18 keys allows three
hours. Use the same nested plan for `network sign-closed-profile`.

Record generation is fixed to one. Carrier must be `ardents-carrier-tcp-tls-v2`
or `ardents-carrier-quic-v2`, and the Record keeps the Carrier it declares.
Epoch preparation admits signed Records of either Carrier in one Epoch and
refuses every Record with a retired Carrier. `domains` is the canonical ordered Role
Domain list (1–16); `records` contains 1–64 genuinely signed initial Node
Records; `authority_keys` contains 1–16 distinct public State pins. The supplied
seed is used exactly once, without searching for an assignment. Each profile
Node object has exactly `node_id`, `record_digest`, `role_domain`, `subrole`,
`duty_generation`; each token-key object exactly `window_start`, `class`, `spki`.
Existing Network owners enforce profile ordering, finite intervals and public
SPKI grammar. Profile preparation does not join those declarations to live State.

The output parent must already exist, be owned by the caller with mode 0700. Every path component must be direct, without
symlinks. The command exclusively creates a fresh directory and one 0600 file,
syncs/closes and verifies exact bytes and original custody before a receipt.
An interrupted/uncertain prefix remains incomplete and retained; choose a new
explicit directory for any separately authorized attempt. Existing output is
never overwritten, adopted, retried or automatically removed. Unsupported
platform/filesystem, invalid input, cancellation, physical failure or receipt
failure returns nonzero. A retained artifact alone is not a success receipt.

The public `ardents-network-prepared-v1` receipt contains operation, artifact
name, exact unsigned SHA-256, `signed:false`, `state_accepted:false` and
`validation:public-grammar-only`. Preparation cannot sign, generate keys, accept
State, grant a duty, start runtime work or complete provisioning. Later private
Node Record, Epoch and profile signing remain purpose-specific separate rights.

The isolated `ardents-next execution prepare-permission --config <file>`
operation consumes a local Grant, executes empty INIT through a verified fixed
installed reader or Publisher worker and joins that original worker before
opening signed Network and holder Stock. Its configuration contains `generation`,
`principal` and a `holder` object with the existing holder plan. A signed `network`
is mandatory; asserted profile files refuse. The finite owned console retains
the holder key while its request/import and issuer-bootstrap operations
execute, checking the exact completed-current preparation before authority
effects and response handoffs. This is permission preparation, not installed
Endpoint startup, Service readiness, private Publication/Connection or a
qualification receipt. The selected active fixed Endpoint and genuine artifact
are prerequisites; missing prerequisites refuse before holder/root effects.

`ardents-next execution route-holder --config <file>` uses the same configuration
with a mandatory `holder.route`. It retains one live qualified worker operation
for genuine protected Route setup, issuer Control and Descriptor lookup. Local
permission checks surround signed currentness, effects and response handoffs.
Route/Stock/Network resources join before the operation and original worker;
physical cleanup failure closes local generation admission. Private Descriptor
publication, registration and JOIN/Service operations refuse. This bounded
consumer establishes neither Service readiness nor installed startup acceptance.

### Protected Endpoint platform delivery

The transitional `ardents-next installation` command family is retired.
Platform commands drive trust initialization, signed generation staging and
pre-start verification through the Endpoint launch owner.
Use [the fixed infrastructure unit template](../../internal/host/systemd/infrastructure.service.in) for offline infrastructure preparation. Endpoint activation and
pre-start verification use the admitted Ubuntu system manager. Existing installation data remains on disk.

Before first Endpoint runtime, the actual runtime principal runs
`ardents endpoint prepare-history HEADLESS_PLAN BUNDLE SIGNED_PROFILE [ACTIVATION_ROOT]`.
The bounded v2 Headless declaration supplies only trust, clock and storage
targets here; it is not accepting runtime-plan validation. `BUNDLE` uses the
existing Source bundle framing and `SIGNED_PROFILE` the signed closed profile.
Existing vacant 0700 State/participation/token/Entry directories are required. Fresh
State authenticates the public inputs and retains its exclusive claim through
initialization of participation, empty Entry/role Interior histories and
Reader[/Publisher] Stock. No Route member is drawn. No permission,
worker, Source transport, Service or Startup is created. All owners join before
the fixed `history-preparation` diagnostic reports `prepared`; stdout is empty.
For cold Admission provisioning, supply a separate vacant owner-only (0700)
`ACTIVATION_ROOT`. Each prepared role gets independent `first` and `spare`
Ed25519 seeds in owner-only files. Transfer only the role's
`reader-registration.json` or `publisher-registration.json` to the
authorization role through protected provisioning. It contains the Network,
Issuer duty and generation, local role and both public keys. The private seed
files stay with the Endpoint. Registration data alone grants no Permission.
On the protected Linux authorization host, first run
`ardents admission prepare-permission-signer NETWORK ISSUER DUTY NEW_ROOT`.
Send the resulting public `delegation-request.bin` to offline Custody for
`delegate-admission-signer` and transfer its reported SHA-256 independently.
Use the certificate when preparing the closed profile for the Endpoints.
The independent signer seed stays in its root-only inventory.

On the provisioning side, inspect the original public exports with
`ardents admission inspect-permission-inputs DELEGATION_REQUEST READER_REGISTRATION PUBLISHER_REGISTRATION`.
It verifies the shared scope and distinct keys, then reports the SHA-256 of each
file for transfer over the independent approval channel.

On the signer host, run
`ardents admission enroll-permission-inputs SIGNER_ROOT READER_REGISTRATION READER_SHA256 PUBLISHER_REGISTRATION PUBLISHER_SHA256`.
Supply the two independently approved commitments. The command admits four
distinct public inputs for that signer's Network and Issuer duty and publishes
them once into its fixed enrollment directory. Repeating either preparation
refuses the existing output.

To withdraw one Reader or Publisher, stop the authorization process and wait
for its original owner to exit. On its Linux host run
`ardents admission withdraw-permission-enrollment SIGNER_ROOT REGISTRATION_SHA256`
with the approved digest from inspection, then restart the same duty and root.
The command takes the same exclusive lease as the signer. A successful repeat
is idempotent. The other role keeps its inputs and balance. Previously delivered
Permissions and admitted work retain their finite bounds.

For a provisioned Authorization journal, stop the service and wait for its
processes to exit. As the dedicated `ardents-authorization` account, run
`ardents admission withdraw-permission-enrollment SIGNER_INVENTORY REGISTRATION_SHA256 ENROLLMENT_ROOT`.
The command reopens the same exclusive enrollment history, verifies the public
scope and key, and durably withdraws the selected registration before reporting
success. Reopen the retained history on the next service start.

For a fresh Issuer key store under a delegated duty, `ardents issuance initialize`
accepts `cohort_seconds` set to the string `1800` in the key binding. Start
and end must span one to six complete half-hour cohorts. The public inventory
contains the three independently generated class keys for each cohort. Use
these public keys when preparing the initial State profile.

For a fresh delegated Issuer quota root, `ardents admission initialize --config FILE`
accepts the ordinary ledger declaration with two additional hex fields in
`binding`, `permission_signer_key` and `permission_delegation`. Supply the
offline authority, profile digest and complete ordered half-hour keys of the
same duty. Initialization verifies the delegation and creates the empty
quota journal. It refuses an existing root.

Partial/completed preparation refuses retry without cleanup or reset. Ordinary
`endpoint start-installed` requires retained State and role Stock, including
the role child directory. Shared Entry and each role Interior also open retained.
Missing histories cannot trigger initialization. Hosting is initialized separately
after this preparation; Service preparation remains separate. This command requires Linux;
other platforms refuse before reading the declaration.

`ardents` is the Endpoint and Network State command adapter.

The Portable per-user `endpoint user-unit`/`endpoint enroll` start route is
retired (#617 S3.5); platform delivery owns first execution. Use `ardents platform unit` with `endpoint construct-plan` and `prepare-history`, then
`ardents endpoint start-installed` under the platform unit. The
[independently pinned Ubuntu verification procedure](portable-enrollment.md)
still applies before running a downloaded program.

After Endpoint `platform initialize-trust`, `ardents platform
stage-endpoint <request>` seals the independently pinned generation using
the already committed Release metadata. Run it as the enrolled executable.
The host must provide the dedicated Endpoint account and its empty private
mutable roots. The installation root must be absent. The command binds
the exact account and root identities, writes the complete sealed inventory
and publishes selection. It refuses existing or partial roots, leaves
Release floors intact and installs no Worker resources or systemd units.

For replacement, use `ardents platform stage-endpoint <request>
<previous-launch>`, where `<previous-launch>` is the launch declaration of
the previous generation. Follow the [signed replacement procedure](../technical/endpoint-service-runtime.md#selected-protected-installation-handoff).

For a fresh platform delivery, prepare the dedicated `ardents-endpoint`
system account with a private primary group. The host assigns the non-root UID and GID
independently. Its home is `/nonexistent`, its shell is `/usr/sbin/nologin`,
and it has no supplementary groups. The host prepares the declared
writable directories with mode `0700` and the account's UID/GID before staging.

Deliver the signed document worker executable into
`/usr/lib/ardents/text-worker-root/ardents-text` with mode `0555`.
The Worker root and its fixed subdirectories are root-owned with mode
`0555`. Deliver both signed Worker service templates and both sockets
to `/etc/systemd/system`, the signed polkit rule to
`/usr/share/polkit-1/rules.d` and the signed tmpfiles declaration to
`/usr/lib/tmpfiles.d`. These files are root-owned with mode `0644`.
Install `ardents-worker-lifetime-linux-amd64` as root:root mode `0555`
at `/usr/lib/ardents/worker-lifetime`. Install the two lifetime service
templates in `/etc/systemd/system` and the signed account declaration in
`/usr/lib/sysusers.d/ardents-worker-lifetime.conf` as root:root mode `0644`.
Run `systemd-sysusers /usr/lib/sysusers.d/ardents-worker-lifetime.conf`.
The resulting service UID and exclusive primary group must be distinct
from the Endpoint account and every dynamic worker.
Create `/run/ardents-text` with mode `0710`, root ownership and the
Endpoint group. The root-owned mode-`0644`
`/etc/ardents/text-worker-artifact.json` carries schema
`ardents-text-worker-artifact-v2` and the SHA-256 map keyed by installed
paths for both executables, the four worker units, the two lifetime units
and the polkit rule.
Endpoint independently compares these files to the sealed generation.

After staging, initialize the domain histories through their owning
commands. Install the output of `ardents platform unit <launch>`
as the fixed Endpoint system unit, reload systemd, and start that unit.
Its pre-start check and the Endpoint's original runtime observations
still determine whether the launch can accept work.

### Local operator commands

| Route | Purpose |
|---|---|
| `network accept-epoch --config PATH` | Verify signed Epoch, inputs and materializations with the Network State owner. Reports whether the accepted Epoch is current or pending. The bounded JSON uses `network`, `epoch`, `inputs` and `materials`. |
| `network accept-profile --config PATH` | Submit a signed `ARDCPR03` or `ARDCPR04` to an existing State root using `network` and `profile` in a bounded JSON plan. An exact retry is harmless. A different valid digest records durable conflict. |
| `enrollment verify <bundle-root> <manifest-sha256>` | Recheck the running executable and the pinned v6 Endpoint inventory. Establish first-execution trust using the external pin procedure. |
| `diagnostics timeline` | Read app or journalctl JSON lines from standard input and project bounded local runtime events. |
| `endpoint withdraw <administration-socket>` | Send a withdrawal request to the local Administration socket and render its bounded receipt. The Publisher must expose that socket to the authorized local caller. |

The Network intake plans pin the State root, Network ID, authorities,
threshold, profile signer and an independent clock-observation file. Submit the
profile after accepting the Epoch. The two operations have separate receipts
and State transitions.

Selected Network, Enrollment, Release, Publication, Execution and local
Application commands also emit one finite local command-result observation on
stderr. Their stdout receipts and actual effects remain separate. Exit 2 means
usage or output failure, not a proven domain refusal. Custody uses the same safe
local categories without adding a network/export capability. Endpoint installed
and preparation reports identify their exact operation; permission metadata is
excluded by the common projection.

The diagnostic timeline accepts retained bounded runtime schemas from Node,
Source and the headless Endpoint, plus current Node role and Source command
reports through their finite operation/phase/outcome adapter. For a live local view, pipe an authorized
journal stream into it, for example:

    journalctl -f -o json | ardents-next diagnostics timeline

Each tab-separated row is occurrence time (UTC), clock origin (event, journal or unavailable),
owner, journal process ID, role, Carrier, kind, state, and quoted bounded reason. It preserves input order.
For current command reports, the last three fields are operation, phase and
quoted outcome. A report without journal time shows `-` and `unavailable`;
collector receipt time is never presented as producer time. No private command
fields or resource details are projected from these reports.
Old Source events without an occurrence time use the journal receipt time when
available. For journal records, runtime event fields come exclusively from
`MESSAGE`. The journal supplies the process ID and fallback receipt time.
Unknown schemas and unrelated journal messages are ignored; corrupt
input records and malformed recognized categories fail without printing their
raw content. Present projected string fields must be JSON strings; null and other
types fail, while absent optional fields remain unavailable. The projection
omits Network IDs, destinations, addresses, permission commitments, tokens,
document bytes, and all other fields. It is a local navigation view of existing
events, not an authority source, telemetry export, or complete Route trace.
The former `cmd/ardents` CLI, its retired routes and its persisted enrollment
document reader have been removed. Published artifact names and pins retain
their original identities.

## `ardents-node`

The `ardents-node` binary is fully retired: it was removed with the legacy
headless CLI retirement (314760b9) and no refusal stub remains. Every
`ardents-node ...` selector is therefore refusal-by-absence (the shell finds no
such command), not a typed before-effect refusal returned by a live binary. The
typed retirement refusals quoted in this section are historical contracts of the
removed binary; the maintained duties live in `ardents-next` subcommands and the
platform-led lifecycles.

The transitional Forwarding orchestration is retired (#604 FJD stage D,
ADR-0125). The former `ardents-node forwarding start-installed BINDING` refusal
was `old Forwarding start-installed orchestration is retired; use the
platform-led Forwarding lifecycle (ardents-next node forwarding
--retained-config, platform check/unit, systemctl start ardents-forwarding)`;
every other `ardents-node forwarding ...` form (`inspect-inputs`,
`install-initial-stopped`, `start-initial`, `restart`, `start-selected`, `stop`,
`replace`, `recover`, `inspect-initial-history`, `inspect-start-history`,
`supervise-transition`) refused with `old Forwarding installation transactions
are retired; use the platform-led Forwarding lifecycle (ardents-next platform
check, node forwarding --retained-config, forwarding repair-retained)`. The
former `installation/forwarding` package, its fixed `forwarding start-installed`
unit and the OLD-path installed QA profile are removed. The platform-led
Forwarding lifecycle owns installed delivery: the canonical platform unit with
the mandatory `platform check` ExecStartPre gate, `ardents-next node forwarding
--retained-config` and `ardents-next forwarding repair-retained` for a dead
retained producer. State and participation histories are reopened by their own
semantic owners, never reset. A new candidate and the explicit
relaunch/program-change scope require their own exact bootstrap receipt and
direct Product Owner acceptance before any installed execution. The historical
transaction contracts remain superseded provenance in the
[Node owner](../technical/network-route-node.md#proposed-lifecycle-and-effect-admission).

The isolated development consumer `ardents-next node forwarding --config <file>`
starts one original authenticated Forwarding duty on Linux. Its closed input
contains `network`, `node_id`, `process_profile`, `participation_root`,
`spend_root`, `hosting_root`, `certificate`, `private_key`, `work`, `termination`
and `retirement_wait_ms` (1..5000). It requires the sole
`ardents-forwarding-process-v1` native envelope described by the
[Node/resource owner](../technical/network-route-node.md#forwarding-development-process-profile).
Roots are canonical, independent and new-domain owned; certificates must match
the exact signed member. Work must cover the receiving class allowance through
Hosting before spend. This development consumer supplies no installed restart
or cutover acceptance; the separately selected installed contract owns those gates.

The Linux development command `ardents-next route receive --config <file>`
reports its joined outcome after its Receiver and borrowed owners close. On
cancellation, confirmed peer retirement of accepted Carriers reports
`phase=joined`, `outcome=canceled` and exits 130. An independent physical,
listener or cleanup failure, including one mixed with peer retirement, reports
`phase=joined`, `outcome=failed` and exits 1. Peer-retirement diagnostics alone
do not establish the accepted-Carrier witness.

`ardents-next node issuer --config <file>` composes one original closed Issuer
duty under mandatory `ardents-issuer-process-v1` on Linux. It accepts the same
Network, credential, root and bounded retirement-wait inputs, plus
`bootstrap_work` and `issuance`. The nested `issuance` object uses the exact
`issuance initialize-results` prepared-root/binding declaration; startup opens
these quota/key/result roots without initialization or key generation.
All six local roots and State are canonical, distinct and non-nested. The
credential and provisioned signer must match the authenticated Role2/subrole6
member. Ordinary `work` must cover full Control64KiB, `bootstrap_work` must
cover its actual128KiB lane, with separate termination capacity. No refill or
bootstrap-to-ordinary relabel exists. Original key/journal custody remains
until Route and issuing borrowers join. Bounded `node.issuer` output uses the
same fixed phase/outcome/owner fields. A retirement wait timeout reports
completion-unavailable and retains the process and its original owners until
physical join; the bounded failed result cannot later become successful EXIT.

`ardents-next node descriptor --config <file>` composes one original
Role2/subrole5/PurposeReachability3 duty on Linux under mandatory
`ardents-descriptor-process-v1`. Its closed fields are `network`, `node_id`,
`process_profile`, `participation_root`, `spend_root`, `hosting_root`,
`descriptor_root`, `certificate`, `private_key`, `work`, `termination` and
`retirement_wait_ms` (1..5000). All five roots are canonical, distinct and
non-nested; TLS material must match the exact authenticated member. Ordinary
work must cover full Control64KiB before durable Receiving spend. No bootstrap,
Forward refill, role choice, root adoption or automatic replacement is supplied.
The genuine independent Store owns verification, conflict floors and durable
ACK; this command grants no Publisher readiness or Service Connection. Its
fixed `node.descriptor` projections retain original failures and physically
joined completion. State closes after Node; a bounded retirement report cannot
release original roots, producer, native pins or TLS material ahead of join.

`ardents-next node introduction --config <file>` composes one original
Role4/subrole3 duty under mandatory `ardents-introduction-process-v1`. The
closed fields match Descriptor with `introduction_root` replacing
`descriptor_root`. The independent private Route History is prepared before
listener; only the genuine fresh Receiving birth fact can initialize vacancy.
Retained history strictly reopens without reset/adoption. Purpose4 requires
full Registration1MiB coverage and original600s bounds; Purpose5 requires
full Control64KiB coverage and original30s bounds, further limited by the
original capsule deadline and original slot. The capsule ceiling is thirty
seconds under [ADR-0121](../adr/0121-bound-installed-connection-setup.md);
earlier original bounds still apply. Spend is irreversible. Node
owns original caller/process/producer/TLS and joined retirement; Route owns
slot, opaque delivery and floors. The fixed `node.introduction` projections
supply no Publication readiness, qualified recipient or Service acceptance.
State closes last; completion-unavailable keeps original resources until join.

`ardents-next node join --config <file>` composes one original Role2/subrole4
Rendezvous DataJoin under mandatory `ardents-join-process-v1`. Its exact closed
fields are `network`, `node_id`, `process_profile`, `participation_root`,
`spend_root`, `hosting_root`, `certificate`, `private_key`, `work`, `termination`
and `retirement_wait_ms` (1..5000). Network/participation/spend/Hosting roots
are independent, canonical and unnested. The credential is fixed to the accepted
Node key. Each side requires full class-2 shared work coverage and finite cleanup
coverage before irreversible spend; mismatches never refund. Existing Route
owns both RESULTs, duplex credit/EOF/CLOSE and original thirty-second-or-earlier
unpaired bound. There is no JOIN refill/renewal or automatic restart.
`node.join` reports only fixed listening/refusal/retiring/joined outcomes and
owner categories. Unsupported platforms refuse before reading config. State,
producer, credential and roots stay retained until real physical join; a timeout
report grants no completion, Service authentication or installed qualification.

The command emits bounded `node.forwarding` listening/refusal and joined/retiring
outcomes. Joined cancellation exits 130, failure or unavailable completion exits
1, and malformed input/output failure exits 2. The wait starts when the original
Node begins stopping, including autonomous refusal. Pending listening output is
canceled. After a retirement notice the command waits for physical join and
State release before exit. Unsupported platforms refuse before reading configuration.
Joined failures may include fixed `first_owner` and `cleanup_owner` categories.
Startup refusals may include the first startup cause and the first cleanup
owner as separate bounded fields. `cleanup_owner` identifies the first cleanup
failure and reports `network` for a failed State release when role cleanup
succeeded. These fields omit raw errors, identifiers and paths. Refused
exchanges can retain an actual Route cleanup failure, which remains failed
despite known physical join.

The generic Node, issuer and Hosting commands are retired; with the
`ardents-node` binary removed these selectors are refusal-by-absence. The former
typed refusals (selected from the arguments alone) are historical:

| Retired selector | Historical refusal prefix | Maintained owner |
|---|---|---|
| `ardents-node node --config PATH` | `old Node --config runtime is retired` | `ardents-next node <role> --retained-config` for the independently admitted installed role. |
| `ardents-node issuer initialize` and `ardents-node issuer serve` | `old Node issuer initialize/serve is retired` | `ardents-next node-identity import`, `ardents-next issuance initialize-profile` and `ardents-next node issuer`. |
| `ardents-node hosting initialize --config PATH` | `old Node hosting initialize is retired` | `ardents-next hosting initialize`. |

Previously issued records and plans remain historical evidence. The
[old-start retirement contract](../technical/network-route-node.md#old-start-retirement)
records the previous reservation-level refusals.

`ardents-node source --config PATH` is retired; with the binary removed it is
refusal-by-absence. Its former typed refusal was
`old Source profile is retired` for the recognized complete selector; no old
Source backend or automatic plan conversion remains.

`ardents-node source start-installed BINDING` is retired (#604 stage 1.6,
ADR-0125); with the binary removed it is refusal-by-absence. Its former typed
refusal was `old Source start-installed orchestration is retired; use
the platform-led Source lifecycle (ardents-next source prepare-state,
ardents-next platform initialize-trust/unit, systemctl start ardents-source)`. The platform-led Source
lifecycle owns the installed Source start: `ardents-next source prepare-state`,
`ardents-next platform initialize-trust`/`unit`, then `systemctl start
ardents-source` with the mandatory `platform check` ExecStartPre gate and
`source serve-retained`. See the
[operator procedure](../operations/source-platform-lifecycle.md).

`ardents-next source prepare-state SERVE_PLAN BUNDLE` is a separate finite
offline producer run by the non-root owner of the two empty roots, with
its actual primary GID and no additional groups. For installed Source, run it
as the host-provisioned service account. It consumes the public serving declaration and bounded signed Epoch /
materialization bundle with original file/ancestor custody, and requires the
already created runtime-owned 0700 State and participation directories to be
empty. State's fresh-only opening exclusively creates the first lease and
refuses every complete or partial earlier attempt. New State
authenticates and durably accepts the bundle under its independently selected
pins and confirmed time, including the serving declaration's fresh independent
clock observation. After acceptance, `network/duty` initializes only an empty
participation history under its independently created original lease, granting
no Source exposure or live duty. The command joins both owners before releasing inputs and emits
only a bounded outcome. It opens no serving/acquisition transport, process Guard,
Installation Startup or runtime TLS key. Partial failure preserves the resulting
State/participation files; another invocation refuses the partial pair. It
supplies no reset, adoption, continuation or rollback operation.
It accepts no Route profile and proves no Node duty, independent-family supply,
installed runtime admission or bootstrap acceptance.

The distinct finite inspection form is:

```text
ardents-next source inspect-latest SERVE_PLAN CLIENT_CERT CLIENT_KEY SERVER_CA SERVER_NAME SERVER_KEY_PIN SOURCE_ID FAMILY HANDLE MATERIAL_INDEX
```

It contacts exactly the Source address in the public serving declaration, using
the independently supplied CA, hostname and lowercase hex server-key pin / Source
identity, one honest family and endpoint handle, and decimal material index 0–63.
The caller-owned client private key must be 0600; original plan, credential and
CA files remain retained through the joined mTLS exchange. It performs one LATEST
request, with no retry/fallback or fabricated second Source. The ordinary
two-family acquisition policy remains unchanged. The bounded local output carries
the response status, object digest and base64 payload, not accepted State or
independence evidence. Keep raw Source responses as private local evidence;
bootstrap/public receipts contain only their reviewed finite commitments and limits.

Canonical public Source artifact preparation uses:

```text
ardents infrastructure prepare-runtime-descriptor source RELEASE_ID VERSION PROGRAM TEMPLATE FRESH_OUTPUT
ardents infrastructure prepare-runtime-inventory source SEVEN_FILE_DISTRIBUTION FRESH_OUTPUT
```

These Linux root operations retain the original root-controlled public inputs and
write one public descriptor or inventory into a fresh 0700 directory under a
protected root-owned 0700 parent. Output files are exclusive 0600 originals,
synced and re-read through retained descriptors before bounded receipt output.
Existing/partial output is never adopted or overwritten. Inventory requires the
exact seven Source files and independently checks descriptor/resource agreement;
it authenticates no Release signature or initial pin. The ordinary Source signing
producer, exact compiled program and installed bootstrap remain separate gates.

The former `source prepare-template` route was removed (ADR-0125).
Use [the fixed infrastructure unit template](../../internal/host/systemd/infrastructure.service.in) for Source. `ardents-next platform unit` renders
and the operator publishes the fixed `ardents-source.service` unit. See the
[operator procedure](../operations/source-platform-lifecycle.md).

The separate closed initial Source key birth and signing forms are:

```text
ardents infrastructure sign-release source prepare-release-keys FRESH_PRIVATE_OUTPUT
ardents infrastructure sign-release source sign-initial-release PUBLIC_PLAN PRIVATE_KEYS FRESH_METADATA FRESH_VERIFICATION
ardents infrastructure sign-release source sign-forward-release PUBLIC_PLAN PRIVATE_KEYS FRESH_METADATA FRESH_VERIFICATION PREDECESSOR_DISTRIBUTION
ardents infrastructure sign-release source refresh-release-timestamp PUBLIC_PLAN PRIVATE_KEYS FRESH_METADATA FRESH_VERIFICATION CURRENT_DISTRIBUTION
```

Key birth writes exactly five fresh distinct `release-key-1.pem` through
`release-key-5.pem`, under original root-owned protected directories. Its
public-only standard-output receipt lists file/public-key/digest facts and the
ordinary threshold three, with `independent_custody: false`. Retain this receipt
outside the private key directory so the signer's exact five-file inventory
stays intact. No key is imported from fixtures or another release ceremony;
this operation signs nothing and grants no trust or bootstrap acceptance.

Its exact public plan fields are `schema`, `network`, `reference_time`, `expires`,
`program`, `descriptor`, `template`, `program_custom` and `generation_custom`.
Schema is `ardents-source-initial-release-plan-v1`; this is not the Endpoint
signer's schema. The program must be a static Linux-amd64 Go `ardents-next`,
descriptor version one and template the exact canonical platform unit template
(`internal/host/systemd/infrastructure.service.in`). The signing target cut over from
`ardents-node` and the old Source unit template with the transitional Source
orchestration retirement (#604 stage 1.6, ADR-0125). Both
custom values use the existing Release grammar and common build/policy facts;
their two actual rebuild records bind each respective target digest. Retain the
real execution receipts and honest qualification limits behind those declarations.
Reference must be current, metadata lifetime at most seven days. The initial
form refuses successor plans; neither form accepts an arbitrary target, generic
signing message or Endpoint translation.

The separate forward form requires schema
`ardents-source-forward-release-plan-v1`, a strictly higher descriptor version
than the complete eight-file predecessor distribution, the same five private
keys and unchanged predecessor Root. Timestamp, snapshot and Targets versions
advance by one with exact consistent-snapshot references. The original protected
predecessor inputs remain held through output. Before signing, Release
authenticates the predecessor and its coherent pair in the exclusively born
diagnostic history; the new pair then advances that same history. This verifier
is diagnostic only. Installation must independently verify the candidate against
its actual retained trust history and monotonic floors. No fresh initial pin,
diagnostic history or public signing receipt supplies successor permission.

The private directory contains exactly five distinct canonical PKCS#8 Ed25519
`release-key-1.pem` through `release-key-5.pem`, root-owned 0600 under protected
ancestors. Both fresh destinations have private root-owned 0700 parents. The command keeps original files/keys and namespaces through
three-signature metadata creation, actual new-Release verification of the coherent
pair under one fresh diagnostic history, and durable public output readback.
Diagnostic floors stay separate from participant history and distribution files.
It outputs exactly `root.json`, `timestamp.json`, `snapshot.json`, `targets.json`;
partial output/history is never adopted on another operation. The bounded receipt
claims no installed qualification, independent custody/builders or bootstrap
acceptance. The exact public Source bootstrap receipt still requires direct PO
acceptance before installed execution.

The fixed offline one-Record genesis chain is:

```text
ardents infrastructure provision source prepare-initial-keys FRESH_PRIVATE_OUTPUT
ardents infrastructure provision source prepare-initial-plan --network ID --node ID --node-key PUBLIC_KEY --state-key PUBLIC_KEY --family FAMILY --endpoint IP:PORT --valid-from UTC_TIME --valid-until UTC_TIME --assignment-seed SEED --domains DOMAIN[,DOMAIN...] --output FRESH_OUTPUT
ardents infrastructure provision source prepare-initial-record PUBLIC_PLAN FRESH_OUTPUT
ardents infrastructure provision source sign-initial-record PUBLIC_PLAN PREPARED_RECORD PREPARED_SHA256 NODE_PRIVATE_KEY FRESH_OUTPUT
ardents infrastructure provision source prepare-initial-epoch PUBLIC_PLAN SIGNED_RECORD FRESH_OUTPUT
ardents infrastructure provision source sign-initial-epoch PUBLIC_PLAN SIGNED_RECORD PREPARED_EPOCH PREPARED_SHA256 STATE_PRIVATE_KEY FRESH_OUTPUT
```

Key preparation creates exactly two distinct standard-library keys, named
`source-state-key.pem` and `source-node-key.pem`, with protected original native
output and secret-buffer retirement. Its receipt contains only public keys;
it creates no identity, family, assignment or accepted State. These keys are
separate from Release and external runtime/client TLS credentials.

The public flag preparer writes `source-initial-network.json` in a fresh protected
native output; its current reference time comes from the original command. It
creates no identity/key or random assignment seed: select those public facts
explicitly and preserve the produced plan through the separately reviewed signing
steps. No JSON editing is required. Comma-separated Role Domains keep their supplied
order; Network's later Epoch preparation validates them with the actual signed
Record and computes assignment. A prepared declaration is not an accepted Epoch.

Public plan schema `ardents-source-initial-network-plan-v1` has exactly `schema`,
`reference_time`, `network_id`, `node_id`, `node_public_key`, `state_public_key`,
`family`, `endpoint`, `valid_from`, `valid_until`, `assignment_seed` and `domains`.
Identifiers/pins/seed use exact lowercase 32-byte hex, times are current and within
the canonical bounded interval, and the endpoint is literal-IP TCP. The supplied
domains remain Network's ordered Role Domain declarations, never a sixth Source
role. The producer fixes generation/Epoch one, one signed Record with capacity
one, one honest family and selected TCP/TLS. Network's existing preparers/verifiers
own canonical bytes, signatures, eligibility and assignment. Both signers rederive
and match the original prepared artifact and its separately reviewed SHA-256 before
importing the matching protected private key. They accept no arbitrary message.

Epoch signing writes `epoch.bin`, `material-00.bin` and `source-bundle.bin` after
genuine verification of the signature, original Record and materialization. It
accepts no State or Route profile and creates no Node duty or independent-family
supply; the complete Route remains unavailable under one effective controller.
All operations require fresh output, original root-controlled native files and
actual time, with no prefix adoption, reset or automatic retry. Keep real
operator preparation separate from the native tests' generated fixture keys.

The former `source prepare-install-inputs` route was removed (ADR-0125).
The [platform-led Source lifecycle](../operations/source-platform-lifecycle.md)
provides the corresponding preparation and delivery.

The former root installation transaction forms are retired (#604 stage 1.6,
ADR-0125):

```text
ardents-node installation install-initial-stopped ...
ardents-node installation start-source ...
ardents-node installation stop-source ...
ardents-node installation restart-source ...
ardents-node installation replace-source ...
ardents-node installation recover-source ...
```

Each returns `old Source installation transactions are retired; use the
platform-led Source lifecycle (ardents-next platform check, source
serve-retained, source repair-retained)` before reading inputs or attempting
any effect. The transitional install/start/stop/restart/replace/recover
orchestration, its journals and its native transaction profiles are removed.
The [platform-led Source lifecycle](../operations/source-platform-lifecycle.md)
owns Source delivery: `ardents-next source prepare-state`,
`ardents-next platform initialize-trust`/`unit`, `systemctl start
ardents-source` with the mandatory `platform check` ExecStartPre gate and
`source serve-retained`, systemctl stop/relaunch and forward program change,
and `ardents-next source repair-retained` for a dead retained producer.
Forward Release signing (`source sign-forward-release`) remains the separate
forward authorization purpose.

Before any isolated installed Source execution, ADR-0123 requires the completed
public exact-artifact bootstrap receipt and its separate direct Product Owner
acceptance. A compiled command, component pass or this command reference
supplies no such acceptance or qualification.

The retired dedicated-host Contributor subcommand (`apply`, `restart`,
`diagnose`, `drain`, `withdraw`, `remove`) is removed entirely by ADR-0114: no
live `ardents-rendezvous-contributor` installation remains, the owned-shutdown
obligation of ADR-0089 has no object, and `internal/contributor` with its
runbook is deleted. A `contributor` argument is no longer a recognized command
shape and fails with the standard usage error before any platform, filesystem,
supervisor, or Network effect.

## `ardents-custody`

On Linux and macOS, the first interrupt or SIGTERM cancels work in
`ardents-next` and `ardents-custody`. A second interrupt or SIGTERM during
cleanup takes its normal operating-system action. Custody bounds the wait
for a blocked prompt or diagnostic stream during cancellation and restores
the terminal settings as part of normal cancellation.

The offline Authority operator obtains the standalone executable for the
intended release and platform. Obtain its release identity, filename, and
lowercase SHA-256 digest from the authenticated release owner through a
channel independent of the download. Verify the exact copy in the operator's
private directory before first execution:

```sh
set -eu
artifact=/absolute/private/path/ardents-custody-linux-amd64
expected=64-lowercase-hex-characters-from-the-release-owner
test -f "$artifact" && test ! -L "$artifact"
test "$(sha256sum "$artifact" | cut -d ' ' -f1)" = "$expected"
chmod 0700 "$artifact"
```

The release build produces this program from `./cmd/ardents-custody` and
publishes its exact bytes as a separate release asset. Vault and ceremony
inputs travel through their own workflows.

`ardents-custody` is separate from Endpoint, Release, and Update. It accepts no
Authority material or password through flags, environment, configuration, or an
Application data stream.

| Route | Required flags | Result |
|---|---|---|
| `create-service-authority` | `--vault-root PATH` plus exact environment, Network, and Authority-root public commitments | Reads a new password and confirmation only from the terminal, generates the Service Authority inside custody, and emits its opaque record ID, public Authority, derived Target, and identity commitment. |
| `issue-service-credential` | `--vault-root PATH --record ID --request PATH --response PATH` plus the exact public Service Authority binding | Before opening the Vault or asking for its password, requires the Custodian to type the lowercase `request_sha256` transferred independently from the requesting host. A mismatch fails without password entry, response, record, or floor mutation. The supported issuer additionally limits one Credential to 24 hours and its terminal horizon to 48 hours. It then writes the monotonic public response to the explicit new file and emits its deterministic encrypted successor record ID. An exact retry returns the same response; a different request cannot advance the stale record. |
| `create-admission-authority` | `--vault-root PATH --environment-commitment HEX --network-commitment HEX --root-commitment HEX` | Creates a separate interactive admission Authority in Custody and emits its record ID, identity commitment, and public key as `ardents-admission-authority-v1`. |
| `issue-admission-permission` | `--vault-root PATH --record ID --request PATH --permission-output PATH --environment-commitment HEX --network-commitment HEX --root-commitment HEX --kind admission --id-commitment HEX` | Requires the Custodian to enter the independently transferred request SHA-256 before opening the Vault or asking for its password. After verifying the admission Authority binding, writes the private Permission to an owner-only destination and emits its digest. Linux checks ownership and private mode. Windows checks the original handle and its protected owner-only DACL. macOS refuses private delivery before opening the Vault. An existing different Permission refuses retry. |
| `verify-record` | `--vault-root PATH --record ID --environment-commitment HEX --network-commitment HEX --root-commitment HEX --kind service|name|admission --id-commitment HEX` | Reads one password from an interactive no-echo terminal, verifies one active encrypted record against exact public commitments, and prints bounded non-secret facts as `ardents-custody-verification-v1`. |
| `export-recovery-bundle` | Exact vault record, public Authority commitments, and output Bundle path | Reads the record secret only from the terminal, writes a separately passworded Bundle, and test-restores it before success. |
| `restore-recovery-bundle` | Empty destination Vault, public commitments, Bundle path | Reads the Bundle password from the terminal and writes only an `authority-locked` quarantine record. |
| `purge-record` | Exact vault record, public commitments, and terminal confirmation | Deletes only the exact verified encrypted record after explicit confirmation while retaining the Authority floor. |

The command surface has no automatic Service Credential renewal route. The
interactive issuance, finite validity, and published-Instance restart limits
are owned by [Custody](../technical/release-update-custody.md) and
[Endpoint and Service](../technical/endpoint-service-runtime.md); replacing a
file, changing a Target, or deleting state is not a command-level recovery
procedure.

The custody command deliberately exposes no Service recovery activation. A
restored Service Authority remains locked and issuance-unavailable. ADR-0105
retired the never-exposed Namespace signing, submission, and reconciliation
operations along with the subsystem itself; a restored Name Authority record
remains verifiable, exportable, and purgeable through the
generic record commands, and no Namespace witness or activation route exists.

The completed `ardents-release-custody` and `ardents-state-custody` local
ceremony commands have no maintained routes. ADR-0067 retires their current
reader/writer contracts; R-119 through R-121 and Git history retain the exact
historical evidence.

## Public profile inspection

```text
ardents-next network inspect-closed-profile PROFILE STATE_KEY NETWORK_ID STATE_GENERATION EPOCH_DIGEST EPOCH AT
ardents-next issuance inspect-public-profile PROFILE NODE_KEY NETWORK_ID ISSUER_NODE_ID
```

Use canonical lowercase hex for public keys and identifiers. The first
command verifies a signed ARDCPR03 or ARDCPR04 profile against the explicitly pinned
State context and RFC3339 time. The second accepts the raw signed public
issuer profile and verifies its Node key and Network/issuer bindings before
returning its public token inventory. State acceptance remains a separate
operation.

The former Control executable and its retirement-only selectors are removed.
The ACA1/ACA2 decisions remain historical evidence for their original inputs.

## Bidirectional Application stream

The protected Endpoint candidate offers one bidirectional Application exchange
over the same authenticated Service Connection. The operator publishes a
single-exchange Service with `ardents stream publish ADMINISTRATION_SOCKET`.
After `ardents link ADMINISTRATION_SOCKET` supplies the Target Link, the
participant stores it in a private regular file and runs
`ardents stream connect APPLICATION_SOCKET --link-file PRIVATE_LINK_FILE`.
The private file must contain exactly one bounded Target Link, optionally
ending in LF or CRLF; the whole input is checked before opening the socket.
Supply absolute paths and keep the Link file readable only by its owner.

Use pipes for byte input and output on the selected installed Linux profile.
Each direction carries up to 4 MiB per admitted Connection. Larger transfers
continue at the confirmed byte offsets on freshly admitted Connections. A
transfer ends if its authority or capacity expires. EOF on input
ends sending while receiving remains available. If the Endpoint socket stops
accepting writes with a broken pipe, the commands continue delivering the
response within the original operation lifetime. The commands report errors on
standard error and require a clean authenticated terminal result and response EOF
for success.
An interrupted exchange can leave partial output. A completed publication
withdraws its Link. The installed two-Endpoint qualification gates support
for this candidate.

## Document commands and worker

These commands use the selected C0 document application. Its UTF-8 and
size checks apply to the document. The underlying Service Connection carries
opaque bytes.

`ardents link /absolute/path/to/administration.sock` explicitly presents
the canonical Target Link of the currently committed document through
the private Administration socket. It refuses an unavailable, uncommitted, or
withdrawn publication; it neither publishes nor retries. The output is an
interruptible terminal or pipe presentation and is absent from ordinary
diagnostics. Interrupt or SIGTERM cancels presentation, reports
`link cancelled` if standard error is available, and exits with status 2
even when the diagnostic stream is full.
If the Administration request reaches its 15-second deadline, the command
reports `link timed out` and exits with status 2.

The local client command is `ardents read /absolute/path/to/connection.sock`.
Use Linux terminal or pipe input/output; non-interruptible descriptors are refused.
Enter one explicit Target Link on standard input. A terminal accepts the line
on Enter; redirected input is read to EOF and must contain only one bounded
link, optionally ending in LF or CRLF. The
destination is not a command argument or diagnostic. If reading standard input
fails, the command reports `could not read Target Link from standard input`.
Invalid input and unreadable input both stop before the client opens the
Connection socket. The client sends one AAI4
Target-Link request, then closes its unused sending direction and receives raw
file bytes, with a 60-second setup deadline after input. Established transfers retain the caller lifetime. It prints the complete document only after successful
terminal completion and joined local stream cleanup. C0/C1 controls other than
LF/tab, ESC and Unicode bidi controls appear as local `\uXXXX` escapes. Links
remain text; the command does not launch or fetch them. There is no output-file
option, history, automatic retry or alternate-interface fallback. Interrupt or
SIGTERM cancels the input/read and joins the owned local handles.

This client does not establish confinement or authenticate Network facts.
The selected Endpoint must enforce canonical Target admission, verified worker
launch and the protected Service path before accepting its AAI4 request.
Client conformance against a local test peer is not proof that the protected
participant composition or installed Ubuntu workload is ready.

The trusted publication client is
`ardents publish /absolute/path/to/administration.sock /absolute/path/to/document`.
On Linux it imports the selected regular file without following symlinks,
checks the original bytes twice in bounded chunks, and commits only after the
Administration owner reserves storage and receives the complete verified file. It returns success only after the owner confirms committed
publication, including the actual Descriptor acknowledgement. An invalid
invocation exits with status 2. A failed publication, including inaccessible
or changed input, exits with status 1. Diagnostics distinguish file input,
Administration connection, snapshot staging and final confirmation failures.
They also report cancellation and timeout. Output omits file contents, paths
and the Endpoint's private refusal reason. The Endpoint Administration owner launches
the fixed Publisher worker with that snapshot and retains the publication after
the command returns. Obtain its Target Link with `ardents link
/absolute/path/to/administration.sock`; withdraw through `ardents endpoint
withdraw /absolute/path/to/administration.sock`. These commands require the
running file Application and its separately accepted Administration
permission.
Component conformance and installed journey results remain separate evidence;
command success does not establish full host qualification.

The installed document worker is built from
`./internal/application/filetransfer/worker`. The systemd units invoke its fixed
`worker-reader` and `worker-publisher` entrypoints with no additional
arguments. The worker audits inherited descriptors before the fixed exchange.
Ordinary failure diagnostics contain no destination, content or underlying
peer reason.

## Process and support limits

On Windows, an existing participation or Route Selection root must already be
owned by the current user and carry a protected DACL granting that user full
control and no other principal. Existing files must have the same owner and an
owner-only DACL. Opening refuses insufficient protection without changing the
root or its files. A missing root created through the ordinary store creation
path receives its protected descriptor at creation; a command requiring an
existing fresh root requires it to be securely provisioned before invocation.

All maintained commands return a non-zero process status when their bounded input or
owned lifecycle fails. The repository's current process tests cover retained
source and Node lifecycles; they do not qualify public deployment, platform
durability, privacy, or Node capacity. See the current technical contracts for
[Network, Route, and Node](../technical/network-route-node.md),
[Endpoint and Service](../technical/endpoint-service-runtime.md), and
[Release, Update, and Custody](../technical/release-update-custody.md).

### Closed Introduction registration reservation

An `ardents-node` plan may select exactly one `closed_introduction` reservation
with `admission_root`, `connection_limit` (1–16), and `drain_timeout_ms`
(1–60,000). It requires the same independently pinned
`closed_profile_authority` as the other closed duties. State supplies the
Introduction Node identity, assignment and literal Carrier endpoint; the
reservation has no peer, slot, Target or verification callback input. It cannot
be combined with another native or closed duty reservation. This currently
starts the registration/withdrawal receiver; it does not yet provide the
complete Publisher capsule-delivery or publication-readiness journey.
An `ardents-node` plan may instead select one exclusive `closed_data_join`
reservation with `admission_root`, `connection_limit` (1..16) and
`drain_timeout_ms` (1..60000). It requires the same separately named profile
signer already pinned in State. The plan supplies no remote address, role,
profile bytes, peer identity or verifier; current State selects the Rendezvous
DataJoin duty and Carrier. Mixed duty reservations refuse before startup.

## New Direct-Origin Source development invocation

`ardents-next source serve <plan>` runs one Linux development Source. The bounded
JSON plan contains `network` (the existing new Network authority plan),
`process_profile` equal to `ardents-source-process-v1`, `participation_root`,
`address` (literal IP/nonzero TCP port), `certificate`, `private_key`, `client_root`
and one to three `client_pins` (the accepted Source transport-key transcript digests as 32-byte arrays).
Paths are absolute and canonical; State and participation roots are independent.
The Network root must already hold independently authenticated new State.
Transport credentials and CA are supplied inputs; the command creates no keys.
Only signed Epoch bundles are distributed. No Node role, acquisition, refresh,
signing, certificate provisioning, installed startup or operator cutover is selected.
Output reports fixed `source.serve` phase and outcome fields. Cancellation
closes State and waits for its work and reporting to finish.

At startup the command checks the plan, certificate, private key, client CA
and their original ancestors. A symlink, changed original or non-single-link
input refuses startup. The key must belong to the invoking user and exclude
group and other access. The command closes those descriptors after the final
check, before giving State the decoded TLS configuration. Later file changes
take effect on the next invocation. State independently checks the live clock
observation and the retained time floor.

Source reports require an interruptible native stream with a one-second write
bound. Failure output uses the fixed `first_owner` and `cleanup_owner`
categories. A five-second
completion-unavailable notice retains failure and all original custody while
waiting for actual join, rather than returning completion from a timer.

READY output is bounded by the earlier of its one-second write bound and the
original caller context. Terminal reporting keeps its own finite write bound
after caller retirement. Ordinary cancellation cannot become an invented
background/output failure; real retained process and cleanup errors remain failed.

## JOIN public artifact preparation

On Linux, root may run these separate bounded offline producers:

```text
ardents-next infrastructure prepare-runtime-descriptor join IDENTITY VERSION PROGRAM TEMPLATE OUTPUT
ardents-next infrastructure prepare-runtime-inventory join DISTRIBUTION OUTPUT
```

The first operation exclusively creates `OUTPUT/infrastructure-join.json`,
binding exact public program and template bytes. It does not validate the native
unit policy. The second requires exactly `ardents-node-linux-amd64`,
`ardents-join.service`, `infrastructure-join.json`, `root.json`, `timestamp.json`,
`snapshot.json` and `targets.json`, checks descriptor/resource agreement and
exclusively creates `OUTPUT/infrastructure-enrollment.json`. OUTPUT is a fresh
protected directory outside the distribution; existing or partial output is
refused. Original root-controlled public inputs and ancestors remain checked through
durable output and physical Close. The receipt reports the preparation outcome
and public output digest.

Neither operation signs metadata, supplies an independently delivered initial
pin, authenticates a Release, or admits installed JOIN execution. Source and
Forwarding inventories cannot be substituted. Other platforms refuse before
input/output effects.

`join prepare-hosting`, `join prepare-state`, `join prepare-template`,
`join prepare-request` and `join prepare-plan` were removed with the transitional
preparation (ADR-0125). Unknown operations exit with code 2 before reading
any input.
Use [the fixed infrastructure unit template](../../internal/host/systemd/infrastructure.service.in) for JOIN. The platform-led JOIN
lifecycle owns Hosting/State preparation and installed delivery. The generic
network authority preparation below (profile/token-keys/epoch/node-*) and the
descriptor/inventory preparation remain available.

### JOIN fixed Release preparation

The separate JOIN Release commands are:

- `join prepare-release-keys FRESH_PRIVATE_OUTPUT`: five fresh distinct Ed25519
  files, with public-only facts and the fixed three-of-five ordinary threshold.
  It creates no signature, initial pin or independent-custody claim.
- `join prepare-release-plan` and `prepare-forward-release-plan`: the same nine
  explicit public flags `--network`, `--reference`, `--expires`, `--program`,
  `--descriptor`, `--template`, `--program-custom`, `--generation-custom`,
  `--output`. After the #604 FJD stage D signing cutover they bind the
  canonical static Linux-amd64 `ardents-next` executable, exact JOIN descriptor
  and the canonical platform unit template (`internal/host/systemd/infrastructure.service.in`)
  to reviewed common public claims. Initial version is 1; forward version is
  strictly above 1. Output is the fresh `join-release-plan.json`, without
  opening private keys or runtime roots.
- `join sign-initial-release PLAN PRIVATE_KEYS FRESH_METADATA FRESH_VERIFICATION`
  and `join sign-forward-release PLAN PRIVATE_KEYS FRESH_METADATA
  FRESH_VERIFICATION PREDECESSOR_DISTRIBUTION`: fixed Node/JOIN targets only.
  The forward operation verifies the original complete JOIN predecessor and
  matching five-key/three-threshold Root, preserves its exact Root bytes and
  strictly raises Targets/Snapshot/Timestamp versions. It cannot supply
  predecessor runtime retirement or permission for an installed replacement.

The former `prepare-join-release-plan.py` public build-plan tool and its
build-records native control retired with the transitional JOIN orchestration
(#604 FJD stage D, ADR-0125); a new-path JOIN candidate build and release plan
builder is a separate follow-up. The shared `build-forwarding-candidate.py`
records remain the build-scope reference for the retained JOIN/Descriptor
cohorts. Signed metadata and independently produced inventory must be copied
unchanged; separate initial trust and exact bootstrap acceptance remain required
before isolated installed execution. No JOIN runtime is started by any of these
operations. Original private input/output users join before acknowledgement;
partial outputs remain retained and cannot be adopted.

### Retired JOIN installation and runtime commands

The transitional JOIN orchestration is retired (#604 FJD stage D, ADR-0125).
The `ardents-node` binary is removed, so `ardents-node join start-installed
BINDING` and every other `ardents-node join ...` form (`inspect-inputs`,
`install-initial-stopped`, `inspect-initial-history`, `start-initial`,
`restart`, `stop`, `replace`, `recover`, `supervise-transition`) are
refusal-by-absence. Their former typed refusals were `old JOIN start-installed
orchestration is retired; use the platform-led JOIN lifecycle (ardents-next
node join --retained-config, platform check/unit, systemctl start ardents-join)`
and `old JOIN installation transactions are retired; use the platform-led JOIN
lifecycle (ardents-next platform check, node join --retained-config, join
repair-retained)` respectively. The former `installation/join` package, its fixed
`join start-installed` unit and the OLD-path installed QA profile are removed.
The platform-led JOIN lifecycle owns installed delivery: the canonical platform
unit with the mandatory `platform check` ExecStartPre gate, `ardents-next node
join --retained-config` and `ardents-next join repair-retained` for a dead
retained producer. State and participation histories are reopened by their own
semantic owners, never reset. A new candidate and the explicit
relaunch/program-change scope require their own exact bootstrap receipt and
direct Product Owner acceptance before any installed execution. The historical
transaction contracts remain superseded provenance in the
[Node owner](../technical/network-route-node.md#proposed-lifecycle-and-effect-admission).

The canonical `ardents infrastructure provision join` offline producers remain
`prepare-state-key`, `prepare-node-key`, `prepare-node-record`,
`sign-node-record`, `prepare-node-certificate`, `prepare-epoch`, `sign-epoch`,
`prepare-token-keys`, `prepare-profile` and `sign-profile`. Each retains
fixed-purpose input/output custody; signatures and accepted State are distinct
from installed duty or bootstrap acceptance. The former `prepare-state`
producer retired with the transitional JOIN orchestration; the platform-led
JOIN lifecycle owns State preparation.

## Descriptor-role public preparation

The transitional Descriptor orchestration and its OLD preparation are retired
(#604 FJD stage D, ADR-0125). The `ardents-node` binary is removed, so
`ardents-node descriptor start-installed BINDING` and every
`ardents-node descriptor ...` installation transaction
(`install-initial-stopped`, `inspect-initial-history`, `start-initial`, `stop`,
`inspect-started-history`, `restart`, `replace`, `recover`,
`supervise-transition`, `inspect-inputs`) are refusal-by-absence; their former
typed before-effect retirement error pointed to the platform-led Descriptor
lifecycle (`ardents-next node descriptor --retained-config`,
`platform check/unit`, `systemctl start ardents-descriptor`,
`descriptor repair-retained`). The former
`descriptor_installed_linux.go`/`descriptor_installation_linux.go` compositions
and the `installation/descriptor` package are removed; Descriptor was the last
canonical installed role consumer.

These are the fixed Linux offline preparation and signing commands
(fresh OUTPUT directories; original inputs must have protected root-owned
ancestors):

```text
ardents-next infrastructure prepare-runtime-descriptor descriptor ID VERSION PROGRAM TEMPLATE OUTPUT
ardents-next infrastructure prepare-runtime-inventory descriptor DISTRIBUTION OUTPUT
ardents infrastructure sign-release descriptor prepare-release-keys FRESH_PRIVATE_KEYS
ardents infrastructure sign-release descriptor prepare-release-plan --network NETWORK --reference UTC --expires UTC --program PROGRAM --descriptor ARTIFACT --template TEMPLATE --program-custom PUBLIC_CLAIMS --generation-custom PUBLIC_CLAIMS --output FRESH_OUTPUT
ardents infrastructure sign-release descriptor prepare-forward-release-plan --network NETWORK --reference UTC --expires UTC --program PROGRAM --descriptor ARTIFACT --template TEMPLATE --program-custom PUBLIC_CLAIMS --generation-custom PUBLIC_CLAIMS --output FRESH_OUTPUT
ardents infrastructure sign-release descriptor sign-initial-release PUBLIC_PLAN PRIVATE_KEYS FRESH_METADATA FRESH_VERIFICATION
ardents infrastructure sign-release descriptor sign-forward-release PUBLIC_PLAN PRIVATE_KEYS FRESH_METADATA FRESH_VERIFICATION PREDECESSOR_DISTRIBUTION
```

`descriptor prepare-template`, `prepare-request`, `prepare-plan`,
`prepare-hosting` and `prepare-state` were removed. Unknown operations exit
with code 2 before reading any input.
Use [the fixed infrastructure unit template](../../internal/host/systemd/infrastructure.service.in) for Descriptor. After the #604 FJD stage D signing
cutover the bound program is the static Linux-amd64 `ardents-next` binary and the
bound template is that canonical platform unit template; the signer refuses a
substituted program or template. The exact immutable resources are
`infrastructure-descriptor.json` and `ardents-descriptor.service` alongside the
program and four Release metadata files. `prepare-runtime-descriptor` binds supplied
program/template bytes; it neither validates loaded unit policy nor signs
metadata. `sign-forward-release` independently verifies the exact original signed
predecessor and unchanged root/key purposes before raising
Targets/Snapshot/Timestamp versions. Input/output users join before the public
hash receipt. These operations supply no initial trust, Release permission,
installed startup, Store ACK, publication readiness or live Node duty. Other
platforms refuse.

The separate public `scripts/installation/prepare-descriptor-release-plan.py`
build-records preparer and its native build-records control retired with the
orchestration; a new-path Descriptor candidate build and release plan builder is
a separate follow-up. The shared `build-forwarding-candidate.py` records remain
the build-scope reference with no remaining role-specific plan preparer.

The canonical `ardents infrastructure provision descriptor` offline network authority
producers remain `prepare-state-key`, `prepare-node-key`, `prepare-node-record`,
`sign-node-record`, `prepare-node-certificate`, `prepare-epoch`, `sign-epoch`,
`prepare-token-keys`, `prepare-profile` and `sign-profile`. Each retains
fixed-purpose input/output custody; signatures and accepted State are distinct
from installed duty or bootstrap acceptance. The former `prepare-hosting` and
`prepare-state` producers retired with the transitional orchestration; the
platform-led Descriptor lifecycle owns Hosting allowance and State preparation.

## Explicit internal measurement capture

`ARDENTS_LOCAL_METRICS=1 ardents-next <existing command>` enables capture-local
internal stage/queue/resource aggregates. The command and original cleanup run
normally. The last 32 one-second snapshots and final snapshot are emitted as
safe JSON on stderr after work returns; overwritten history is counted.
`ARDENTS_METRICS_OTLP_ENDPOINT=http://127.0.0.1:<port>` additionally selects live
bounded OTLP delivery in `ardents-next`. Unset is no export. Collector admission
and request bounds are the common telemetry owner's contract.

`ARDENTS_LOCAL_METRICS=1 ardents-custody <existing command>` enables the same
local numeric capture with no exporter/network capability. Password prompts and
artifact stdout retain their contracts. No arguments, keys, record identities,
Targets or Route/Job correlation labels enter the measurement catalogue.
See [internal measurements](../development/local-diagnostics.md#internal-domain-measurements)
for units, availability, retention, reset and interpretation limits.
