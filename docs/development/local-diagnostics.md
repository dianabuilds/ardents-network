# Local Docker diagnostics

This owner defines the engineering diagnostic environment, its Interface and
limits. Commands and reproducible recipes live in
[`scripts/diagnostics/README.md`](../../scripts/diagnostics/README.md).
It does not qualify installed Ubuntu workers, replace `make check`, or select
additional Network behavior. Product, security and technical owners retain
Route/currentness/authority, workload and confinement requirements.

## Project-wide telemetry contract

An operation owner defines the meaning and finite vocabulary of its diagnostic
signals. Structured operation observations use stable operation, phase and
outcome categories. Resource measurements declare the measured quantity,
units, source scope, observation time and availability. Treat unknown categories
or missing measurements as incomplete evidence. Keep export failure separate
from the operation result and from the observed component's health.

New in-process OTLP export uses `internal/diagnostics/telemetry` for collector
admission, bounds and shutdown. The existing command profile exports only to
an explicitly configured HTTP loopback collector and defaults to no export.
Its attributes are operation, phase and outcome. A command owns the fixed
categories it supplies. Telemetry consumers must not route free-form errors,
identities, addresses, paths, keys, credentials, application data or cross-role
correlation identifiers into labels, events or trace context. See the
[product diagnostic rules](../product/operating-model.md#diagnostics).

`runtimeevent.Operation` selects one of the eleven existing command observations;
the shared `runtimeevent` catalogue fixes scope, operation, phase and outcome
spellings for both local projections and OTLP. The exporter keeps no second
vocabulary. Successful outcomes also require their actual command phase; input
refusal and cleanup cannot be relabelled as successful completion.
Adapters classify owner results into an opaque `Completion`. Unknown operations,
foreign or unclassified completions and repeated completion make delivery
`unavailable`; unclassified observations produce neither spans nor metrics.
Validation happens before SDK data is constructed. Span timestamps and duration
still measure the original Begin-to-completion interval. A catalogue entry admits
an export label; it neither defines domain policy nor grants operation authority.
Add a producer only with its owning categories and real consumer verification.
The existing `ardents.issuance` scope also covers identity import and binding
preparation; this adapter identity does not establish domain-wide coverage.

The common contract applies across the project. Today the finite Admission,
Issuance and Hosting command adapters use the shared OTLP exporter. Current
Node, Endpoint and Source command reports are distinct local results; they do
not match the retained schemas below. The shared decoder explicitly adapts
current Node, Source, Endpoint and existing instrumented command reports.
Explicit finite command-boundary observations cover the other registered CLI
operations. They describe command completion, not domain health, readiness or
the absence of durable effects. This does not establish uniform internal runtime
metric coverage. The monitor's resource exposition
reports observations from its selected local sources. Offline
`ardents-custody` emits command results and diagnostics without a collector
connection. A signed artifact, command result or explicit engineering capture
retains its own contract and access boundary.

The exporter supplies one delivery classification: `local-only` when explicitly
disabled, `completed` after successful joined export, and `unavailable` after an
opening, classification or export failure. Admission and Hosting retain their existing stderr
field spelling; Issuance, results and issuer-profile stderr add `telemetry` next
to operation/phase/outcome. Their stdout result fields, exit status and durable
operation outcome remain separate. The common projection retains the finite
delivery status independently and the saved report flags unavailable OTLP
without turning a successful domain result into failure. No raw collector error is printed. An early
input refusal before export opens still emits only its command result.

## Internal domain measurements

`ARDENTS_LOCAL_METRICS=1` explicitly selects one process-local measurement
capture in `ardents-next` or offline `ardents-custody`. Other nonempty values
refuse before command execution. Unset means no recorder, clock reads or
exporter from these producers. Existing command observations keep their contract.
The capture collects numeric aggregates only; it never selects a Target,
Permission, Job, Route, root, role identity or admission decision.

`runtimeevent.Instrument` is the one finite catalogue for name, semantic owner,
kind and unit. The `measurement` supporting leaf owns enabled recording and
bounded sample retention; it imports only standard library and `runtimeevent`.
Original owners record transitions through this leaf with no I/O, SDK call,
foreign observer or new domain resource/authority borrow. Its lock never calls
another owner, exports or writes. Original domain lock and join ordering stays
unchanged. SDK ownership stays in `telemetry`.

- A **stage** records active calls, observed peak concurrency, ended-call count,
  cumulative monotonic elapsed seconds and maximum ended-call seconds. It counts
  refusals/cancellation as calls, never successful domain effects. An active call
  has no fabricated completed duration. Nested stage durations are not additive.
- A **gauge** aggregates the actual retained quantity in owners created within
  this capture. It records current and observed peak. Resource returns follow
  the original owner transition: revoke cannot return cleanup slots; failed
  cleanup retains them; stale/idempotent release cannot subtract a replacement.
- A **sample** is the last confirmed owning transaction's quantity, with its
  observed peak over this capture. Hosting used/reserved/remaining bytes are
  samples, not sums across roots, handles or processes. A failed transaction
  invalidates their availability until a new confirmed observation; missing or
  unavailable values are never measured zero.

Samples have schema `ardents-domain-measurements-v1`, explicit capture start,
sampling time, export delivery and finite instrument values. Sampling time is
not a domain-effect timestamp or proof that an old owner remains live. Capture
start is the counter/reset boundary. Different instruments do not form an atomic
domain snapshot; no policy invariant or cross-owner causality is inferred from
their relative sample values. No record or correlation identity is added.
Unknown names, malformed/null values, duplicate keys/quantities, impossible
bounds and foreign units/types cannot create a series. Units/types come from
the catalogue, not input. Integer quantities are exact through 2^53; overflow or
underflow becomes unavailable rather than wrapping. Stage sums/maximum remain
finite nonnegative seconds.

The sampler takes one snapshot each second and after original command return,
retains at most 32 snapshots and counts overwritten snapshots. Final local JSON
is emitted only after original work and its cleanup return; no producer waits
for its sink. This is a bounded engineering capture, not continuous durable
logging. A crash/forced kill can lose the retained local window. Overwrite is an
explicit history gap; counters and peaks retain their capture scope. A local
sink failure preserves a failing command's original exit, and changes only the
capture exit after an otherwise successful command.

For live delivery, `ardents-next` additionally accepts an explicitly configured
`ARDENTS_METRICS_OTLP_ENDPOINT` with the existing HTTP loopback-only admission.
It exports the same catalogue quantities every second and at completion through
`telemetry`'s bounded transport: 250 ms per export, one connection, 32 KiB bodies,
4 KiB responses, no retries/redirects, no exemplars or dynamic attributes.
Exporter unavailability cannot block owner transitions or change their result;
the capture retains finite `unavailable` delivery, including when the explicitly
configured collector address cannot be admitted. The sampler joins its last
bounded export, sends the final snapshot and closes the exporter before local
emission. Counter `StartTime` is capture start; no field/label is a trace identity.
Offline Custody always supplies no exporter; its measurement path adds no SDK or network client,
including when the OTLP environment variable is present.

Timeline, collector, saved report and Prometheus text use the same validated
snapshot and series catalogue. Saved reports retain the latest quantities and
up to 32 samples, report overwrite/reset/order gaps, and list unobserved
instruments separately. `ardents_domain_*` exposition includes capture/sample
time, availability, gauge current/peak, stage calls/seconds totals and maximum;
it is historical capture evidence, not live readiness. Absence is not zero and
counter reset is not recovery. Existing OS/process-group/container counters keep
their separate source scope and are never attributed to a domain from activity.

## Current command-report projection

The shared decoder recognizes registered command reports by their exact
operation/phase/outcome tuple, only when no schema is declared. Existing
Admission/Hosting uppercase stderr fields are an explicit compatibility grammar;
mixed spellings are refused. Holder/receiver `closed` reports retain their
numeric `exit_code`, are projected through its finite command category, and are
emitted only after the original authority cleanup contributes to that result. The independent journal MESSAGE still supplies the report body.
Unknown operations remain unrecognized; wrong types, duplicate keys and invalid
transitions in recognized reports make the observation invalid. Listening,
retiring with completion unavailable, and joined cancellation/failure remain
distinct facts. No decoder result grants readiness or proves physical join. Counts measure
projected records, not unique operations: a command can report the same result
on stdout and stderr, and no correlation identifier or heuristic deduplication
is introduced. Only the existing OTLP operation counter counts Begin/completion.

`ardents-command-report-v1` names the collector's normalized projection, not a
schema declared by these producers. Its kind is the fixed operation name; owner,
phase, outcome and the derived failure category come from one finite catalogue.
Counts describe projected records, not unique operation attempts: stdout receipts
and stderr delivery reports can describe the same invocation. There is no
heuristic deduplication or new correlation identity. Existing OTLP `.operations`
retains its separate exactly-once completion measurement. Export delivery is
preserved as a separate finite field; `unavailable` creates a delivery gap, not a
false domain failure or a loss of the already captured local evidence.
The collector parses bounded structured records from both stdout and stderr;
the stream does not define severity. The saved report/panel and live monitor use
that same validation.
Existing stdout receipts, first/cleanup owner fields and local nested failure
facts retain their own contracts. Endpoint progress adds explicit operation and
outcome fields while retaining the original local role/request-digest exchange.
Platform refusal names identify `endpoint.start-installed`, `prepare-history`
or `construct-plan` explicitly. Generic phase strings without operation identity
are never guessed to be Endpoint events. Private details, resource subobjects,
request digests and supplied `at` fields are excluded from the projection.
No command report declares an event timestamp. Timeline uses a genuine journal
receipt time when present; otherwise it renders `-` with clock `unavailable`.
Collector receipt time remains separate. These command reports supply no resource
measurements; the explicitly selected internal measurement profile above is separate. Command-boundary observations use phase
`command`: exit 0 is `completed`, exit 1 is `failed`, exit 2 is
`usage-or-output-failure`, and exit 130 is `canceled`. Exit 2 cannot identify an
input defect alone, and successful command completion cannot authorize a domain
operation or prove current readiness. Custody emits only a local command result;
it creates no exporter or network connection. Unknown selectors/arguments are
never retained as labels. New observations do not parse stdout, Credentials,
proofs or private artifact receipts to manufacture a domain result.

## Retained diagnostic readers

`internal/diagnostics/runtimeevent` decodes the recorded Node, Source and headless
Endpoint event schemas for both timeline and engineering collector. The shared
catalogue also supplies safe stored-report and metric filtering. Journal MESSAGE
is decoded independently of its envelope, including when outer event keys are
present. Known string fields reject null and other JSON types; invalid timestamps
and Source kind/reason combinations are refused without echoing input. Missing
optional fields remain unavailable. A recognized record is at most 1 MiB; the
collector retains its stricter 16 KiB input-line bound.

`internal/diagnostics/timeline` formats the decoded facts and requires an event
or journal timestamp. The collector retains event time as unavailable when
absent; collector receipt time never becomes producer time. Local timeline
roles and bounded Node reasons are not safe export labels. Its collector
projection drops those fields and projects unknown finite categories as
unclassified/incomplete. Malformed records increment invalid-line accounting
and make the saved capture incomplete. Ordinary non-object console and Go test
output remains unrecognized text, not a declared corrupt event. The original schema and
category spellings remain input compatibility; the reader does not establish
that current runtimes produce those events. Unknown schemas and event kinds
are filtered; malformed fields in known schemas are refused without raw echoes.

`tests/diagnostics/heapdump` is a test-driven engineering harness, not a runtime
process module. Its parser tests exercise the harness itself. The explicit
`heapdump-capture` and `heapdump-role-map` targets verify existing receipt-bound
captures and their original source digests, including separately retained source
archives. Neither ordinary parser tests nor a historical capture qualifies the
current runtime. The harness retains its historical report and capture profiles.
A direct link requires the complete declared 32- or 64-bit pointer to fit in its
own memory record. A malformed pointer field contributes no link to a byte match.

The OTLP exporter uses the existing per-command bounds: 250 ms per export,
750 ms total shutdown context, 32 KiB request bodies, 4 KiB response bodies and
headers, one connection per collector host, one queued span, one span per batch,
and metric cardinality 16. Retries, redirects, keep-alives and metric exemplars
remain disabled. These are local diagnostic limits, not runtime admission rules.

## Continuous monitoring and explicit debug mode

The selected engineering direction is continuous local Node monitoring with
console and rotating file logs, metric history, local alerts and an explicit
debug mode. The finite command collector described below supplies diagnostic
evidence; its file caps and saved reports do not implement this system.

### Normal monitoring

- Select each local process or Node explicitly. Show source identity, observation
  time, age, collection failure and unavailable fields. Process survival and an
  earlier ready event cannot establish present product readiness.
- Preserve structured console output and provide a private file sink with size
  and time rotation, finite retained bytes, file count and age. Rotation applies
  only to logs. A bounded sink must keep draining producers during saturation;
  report loss, full disk, write and shutdown failures independently of that sink.
  Join producers before bounded final drain and close. Reopening after restart
  must preserve the retention budget rather than restart its accounting at zero.
- Capture metrics with units, source scope and availability. Distinguish gauges,
  cumulative counters, interval rates, current values, observed peaks and actual
  configured limits. Counter resets and missing samples break rate continuity.
  OS process, process group, container and Node duty observations remain distinct.
  Unpopulated admission fields are unavailable, even when their encoded default
  is zero. Role-specific Usage values need their owner's meaning; they are not
  automatically waiting queue length or generic workload.
- Render time series against a shared selectable time interval. Show gaps rather
  than interpolate healthy operation through missing evidence. Each plotted
  value must be inspectable with its units and observation time.
- Evaluate local alerts over measured signals with explicit windows. Retain
  pending, firing and resolved transitions, deduplicate repeated evaluations,
  support acknowledgement and expiring silence, and retain recovery history.
  Silence and acknowledgement do not change measured health. Source loss and
  collection failure are independent visible conditions. External notification
  delivery requires separate explicit configuration and authorization.

Delivery observations retain their scope. A local sink with no lost bytes does not
prove complete backend history. Queue drain and resumed delivery do not restore
records already lost. Terminal failed records, retry attempts and enqueue failures
are distinct signals. An unavailable counter cannot become measured zero; a
counter reset cannot erase the need for retained incident history.

Normal monitoring must not enable expensive profiling merely to read counters.
Its retention budgets include indexes, temporary rotation files and backend
working space; a backend retention setting alone is not a filesystem quota.

### Selected-source live log implementation

The `monitor` engineering command supervises one explicitly supplied local
command and keeps safe console delivery, private retained log segments, an
independent bounded status writer and an optional live loopback panel. Its safe
source label and actual PID identify the selected local process; no Network
readiness or cross-owner attribution is inferred. Collector heartbeat and last
producer output have separate ages. A quiet stream is not a failed Node verdict.

The diagnostic Docker image builds `cmd/ardents-diagnostics`.
`internal/diagnostics/runner` owns the Linux engineering operations. `internal/diagnostics/logstore` owns the
monitor's Linux writer lease and
segment inventory. It verifies the original owner-private files and reopens
them under the same retention policy after the active sinks join. The monitor
retains subprocess delivery, `monitor.json`, console and panel state. A fresh
monitor run starts new counters. The terminal-panel maintenance in the same run
preserves received, written, lost and expired totals.

The panel reads bounded supervisor memory, so file or snapshot failure remains
visible without reading the failed sink. Source exit stays visible until the
operator stops monitoring; periodic log age pruning remains active through that
terminal-panel lifetime, with its own visible failure. Tail filters and pause affect the view only. Declared
log retention enforces size, age, count and bytes across restart; loss counters
are session-local, and intentional retention expiry is separate from failed
delivery. The independent status file plus its one replacement are each at most
64 KiB in addition to the log payload budget. Queues and the memory tail (at most 64 rows and 48 KiB of serialized rows)
are finite. Filesystem quota remains the operator's responsibility; no power-loss
durability is promised. A failed console stops retrying writes while continuing
to account discarded records. Snapshot I/O does not block source cancellation;
bounded sink joins retain timeout and write/close failures rather than declare
incomplete cleanup successful. Uninterruptible OS I/O can exceed an individual
worker's join bound and must remain a failed outcome.

Structured stdout and stderr use the shared safe projection. Events and resource
samples have separate sequences in monitor delivery order. Retained events and
console events follow the memory tail order, and sample history follows the
latest-sample updates. Each sink can have independent gaps. These sequences
cannot reconstruct emission order across stdout and stderr. Unknown or oversized
output becomes fixed notices; raw stream retention is explicit private engineering
capture, never HTTP access. Source arguments and private raw paths do not enter
the live status. Continuous metric history, local alerts and the final
monitoring/administration interface are not supplied by this log slice. Limits,
restart refusal conditions and console prerequisites belong to the command
[recipe](../../scripts/diagnostics/README.md#continuous-logs-and-live-monitoring).

### Selected-source metric endpoint

The existing optional monitor panel also exposes GET /metrics from the same
bounded supervisor memory. It opens no raw files and enables no sampling or
profiling. Fixed unlabelled signals expose supervisor age/freshness, observed
process survival, independent delivery/retention/cleanup failures and session
loss/intentional-expiry counters. Source names, PID, arguments, paths and event
tails are excluded. A three-second stale supervisor omits current source and
delivery-health values; process survival is not Node readiness. Session start
identifies a reset boundary but does not itself provide gap-safe rate queries.

Native Linux Node resource export requires an explicit positive
-sample-max-age budget (at most one hour) from the selected producer interval.
Zero, the default, disables resource values without inventing a freshness
budget. Producer and receipt times must both be fresh and within the supervisor
session; receipt time cannot refresh an old producer observation. Missing fields
remain absent, stopped/stale sources lose resource values, and invalid
observations return503 without partial successful exposition.

The retained input catalogue exports only cumulative cgroup CPU time and current
cgroup memory from the recorded Node resource schema. Current Node inspection
reports are not a producer for that stream. CPU microseconds
become cumulative seconds; cgroup memory includes kernel and cache charges and
is not process RSS. The resource event does not identify whether the extended
process sampler or the closed owner-cgroup sampler supplied it. Consequently
encoded zero or positive values for Go memory, descriptors, sockets, threads,
goroutines, socket memory, PSI and memory-event counters cannot establish
availability and are excluded until producer measurement coverage is explicit.
RSS/admission and role-specific timer/queue/storage/Hosting Usage values remain
excluded pending their own source scope and semantics. A fresh sample does not
mean every serialized field was measured.
This endpoint retains the panel's loopback Host/origin protections,16KiB metric
response cap and existing bounded HTTP lifecycle. An arbitrary container Host
cannot bypass those protections; separately deployed collectors require an
explicit protected integration, not a panel-protection waiver. This endpoint
does not supply a Prometheus deployment, historical store, Loki delivery, alert
consumer or installed Node qualification.

### Protected collector metrics connection

The monitor can separately expose its memory metrics to one selected diagnostic
client using -metrics-listen, -metrics-certs and -metrics-client-pin together.
This listener serves only GET /metrics; it does not expose panel status, raw
logs, profiles, certificate files or product control. The existing panel's
Host/origin guard remains unchanged.

The private canonical certificate directory must be owned by the monitor UID
with no group/other permissions. Its fixed server.crt, server.key and
client-ca.crt files must be regular, private, owned, single-link and at most
64 KiB each. Symlinks and special files are refused. Loading finishes and
closes files before opening the listener. Use dedicated diagnostic certificates,
never product transport or authority keys.

TLS 1.3 verifies the client chain against the explicitly supplied CA and
requires the SHA256 pin of the selected client's DER SubjectPublicKeyInfo.
The client must independently verify the server CA and address. Request-time
certificate validity is rechecked on retained connections. Trust and key changes
require monitor restart; no hot reload or revocation service is supplied.

Addresses are loopback unless -container explicitly permits 0.0.0.0 in the
selected diagnostic container. Four connections, header/read/write/idle
timeouts and the existing 16 KiB response limit bound the endpoint. Unexpected
listener failure is retained independently as metrics_listener_failed;
unauthenticated peer details and keys do not enter normal logs. No source
restart or extra product authority follows from collector failure.

Metrics-only monitoring retains the terminal source observation and periodic
log pruning until cancellation, as the panel does. Listener shutdown is joined
and its errors remain in the command outcome. These connection checks do not
prove Prometheus deployment, backend admission, actual Node integration or
host/power-loss durability.

### Debug mode

Debug mode adds a finite, explicitly selected capture for one local owner:
actual operation stages, context budgets and joined cleanup; goroutine stacks;
CPU, heap, block, mutex and Go execution trace profiles. Show capture duration,
progress, completion, cancellation, overhead settings and failures. Keep raw
artifacts private and summaries separate from raw profile or log access.

Debug mode must not introduce a lawful-interception capability: no content
interception endpoint, decryption-key export, impersonation, protection bypass,
or additional grant to observe another participant's Application data. Node
administration and diagnostic access must not confer those capabilities. Product
payloads, credentials and key material do not belong in normal logs or projected
monitoring output. Explicit local engineering raw captures and memory profiles
can contain sensitive data; private placement is a handling requirement, not
proof that those artifacts contain no secrets. Diagnostic changes must check
these boundaries at their actual producer and consumer seams.

Debug instrumentation must preserve authority, wire behavior, cancellation and
cleanup errors. It cannot make an incomplete operation successful, retry product
operations automatically or weaken the common Route protection baseline.

### Panel and verification

The current saved-run panel is a temporary engineering interface. Its layout
and interaction model are not the design baseline for the future monitoring or
Node administration panel; that interface requires a complete redesign around
operator tasks.

The primary views are Overview, Logs, Metrics, Alerts and Debug. Saved command
runs are supporting evidence within these views. Suggested checks, test recipes
and failure reproduction belong to developer work, not the normal monitoring
workflow. Monitoring observes selected sources and evaluates declared alert
rules; it does not autonomously search for or repair product bugs. Run comparison
belongs in a separate developer tool: name both runs and their conditions,
render units and meaningful differences, and distinguish incomparable conditions
from measured change without presenting a speedup as established. Future Node control actions
require their own existing owner and authorization boundary; monitoring does
not confer permission to change Node configuration or lifecycle.

Verify the system with a running selected source: follow live console and file
logs through rotation and restart; induce sink saturation and full disk;
inspect measured gauge/counter/reset behavior and stale-source gaps; drive an
alert through pending, firing, silence expiry and recovery; cancel a debug
capture and check joined cleanup. Retained original failures must remain
inspectable. A static dashboard or successful command report cannot substitute
for these lifecycle checks.

## Domain observation boundaries

Domain libraries keep their authority and lifecycle results. Command/runtime
composition observes genuine results through the shared catalogue; importing an
SDK into each domain would not establish coverage. No per-Target or per-Route
activity graph is introduced. The boundaries below distinguish observations from
unmeasured internal activity, rather than claiming that every method is traced.

| Domain | Internal measured boundary | Quantity and limit |
|---|---|---|
| Endpoint | Original installed startup through running handoff (or joined refusal) | Active/count/seconds; no invented Endpoint queue or sum of child resources. Permission progress remains a separate command fact. |
| Node | Original role invocation through joined retirement | Active/count/seconds; process inspection keeps its process scope. No phase proves current role readiness. |
| Network | State refresh/fetch verification and actual Source connection handling | Active/count/seconds; no Source identity, profile pin, response body or State readiness label. |
| Admission | Batch import/finalization, token presentation and volatile token stock | Active/count/seconds and actual retained tokens; burn and permission erasure reduce stock. No Credential, recipient/class/hour series or receiving-spend inference. |
| Hosting | Owning transaction, genuinely contended owner gate and confirmed allowance observation | Waiter gauge; transaction/wait seconds; last-confirmed used/reserved/remaining bytes. Not a cross-root/process sum or CPU/RAM attribution. |
| Route | Actual channel queue reservation, frame admission/wait, queued versus outstanding output and active lane credit | Budget-claim bytes (overlapping principal/child claims, **not heap**), child/channel slots, queued/outstanding frames and credit bytes; final returns/Finish retain original semantics. No per-lane/leg/Route series. |
| Execution | Actual worker launch and Supervisor cleanup reservations | Launch active/count/seconds and retained cleanup slots; failed cleanup cannot report released capacity. No Job/principal identity or worker qualification claim. |
| Publication | Actual Publish/Refresh and initial-delivery retention/candidate queue | Active/count/seconds, retained initial slots and queued candidates including stale entries until original removal/compaction. Candidate count is not authenticated readiness. |
| Connection | Actual authentication/read/write, unacknowledged replay and unread bytes | Active/count/seconds; active-stream queue bytes survive physical replacement and duplicate input. Joined stream retirement ends the active queue gauge, not proof of payload erasure or peer delivery. |
| Reachability | Genuine Store Publish/Lookup operations | Active/count/seconds; no new waiting queue or private Target/lookup graph. Proof/history rules keep their authority. |
| Enrollment | Core Endpoint and infrastructure bundle verification | Active/count/seconds; no invented resident queue/resource reservation. Artifact receipts remain separate. |
| Release | Initial joined verification and actual Verifier evaluation | Active/count/seconds; no invented resident queue or authorization from a metric. Retained floors stay with Release. |
| Custody | Actual envelope sealing/opening | Active/count/seconds only in the explicitly selected offline capture. No network exporter, password, record/key/commitment labels or implicit Authority activity log. |

Queue-free verification/codec operations have no queue metric. This is
non-applicability, not measured empty capacity. Actual unobserved instruments
remain named unavailable in the selected run; this table does not claim that
one command exercises all domains or every method is traced.

## Diagnostic coverage by entry point

The production import inventory locates OpenTelemetry SDK and OTLP HTTP exporter
imports in [telemetry](../../internal/diagnostics/telemetry/observation.go).
The [command catalogue](../../internal/diagnostics/runtimeevent/command_report.go)
and [measurement catalogue](../../internal/diagnostics/runtimeevent/measurement.go)
supply the finite local vocabulary. Coverage differs by entry point.

| Entry point | Current source and signal | Coverage limit |
|---|---|---|
| Admission, Issuance and Hosting command adapters | [Admission](../../internal/domain/admission/operator/admission.go), [Issuance](../../internal/domain/admission/operator/issuance.go) and [Hosting](../../cmd/ardents-next/hosting.go) use the shared optional OTLP exporter. | Only registered operations and selected internal measurements reach the configured collector. Early input refusal can precede exporter setup. |
| Endpoint, Node and Source | [Endpoint progress](../../internal/domain/endpoint/command/installed_command_linux.go), [Node role](../../internal/domain/node/command/role_command.go) and [Source reports](../../internal/domain/network/source/command) emit local owner results. The shared timeline and runner project recognized reports. | Runtime lifecycle and resource coverage are the selected observations above. The local report alone supplies no OTLP export or readiness evidence. |
| File and byte-stream commands, Network commands and other registered operations | [Command dispatch](../../cmd/ardents-next/command.go) projects finite completion categories. Domain measurements are available only at the instrumented boundaries above. | CLI stderr and stdout also carry human errors and domain results. The safe projection accepts only its known records. Worker entry points retain fixed protocol I/O and denial messages. |
| Offline Authority Custody | [Custody command](../../internal/domain/custody/command/command.go) writes a finite local report. Envelope measurements are available through selected capture. | The offline command opens no collector connection. |
| Engineering capture and monitor | [Runner](../../internal/diagnostics/runner) uses the common safe projection and serves the opt-in [monitor metrics endpoint](../../internal/diagnostics/runner/monitor_metrics.go). | The endpoint describes the selected local source and collector. Qualification receipts and private profiles have their own scope. |

The in-tree production Go import scan found no second SDK or structured logging
library. The runner uses the standard HTTP server logger with a discard sink.
The remaining gaps are coverage gaps, including operations with only a local
completion and internal phases outside the registered measurements.

## Existing observations and gaps

| Owner | Available evidence | Gap / interpretation |
|---|---|---|
| Current Node role command and `inspect-process` | Bounded local operation/phase/outcome and first/cleanup owner reports; explicit process inspection | Adapted into timeline/collector as finite command reports; not the retained `ardents-node-event-v1` producer. The explicit internal measurement profile supplies owner quantities separately; raw failure-resource fields are not measurements. |
| Current Endpoint command | Local permission-exchange progress and command refusals; original completion stays with the owner | Explicit installed/preparation operation identity and safe permission progress are projected; private role/request-digest details remain outside the common observation. Not the retained headless runtime event producer. |
| Current Source command | Local serving/listening and joined failure-owner reports | Adapted into timeline/collector as finite command reports; not the retained `ardents-source-event-v1` producer. Process survival does not establish current State or Source readiness. |
| `internal/diagnostics/timeline` | Existing safe streaming operator timeline, direct JSON/journal input | Human-readable projection; no resource/time series store. Continue using its existing command for exact timeline semantics. |
| qualification command | Set-wide stream/latency/throughput/resource verdicts and invalidations | Purpose-selected installed environment; Docker fixture results cannot replace its verdicts. |
| Endpoint Role capture tests | Isolated role durable-state observations and Go heap collection | Secret-bearing inputs and outputs retained only in the selected capture profile. |
| Process diagnostics heap-report tests | Offline analysis of receipt-bound heap captures | The source archive must match the receipt. The reports describe the selected point-in-time observations. |
| test/process/race/fuzz owners | Go JSON, timeout stacks, race reports and bounded mutation scenarios | Separate checked profiles; a passing subset is not a full gate. |

Linux retained repair failures use `repair/failed` under the operation of the
selected Node role (`node.forwarding`, `node.join`, `node.descriptor` or
`node.introduction`). Source retained repair failures use `source.serve`.
Both reports use the bounded `first_owner=state` field.

The local collector joins currently available event and numeric resource
observations with independent process-group RSS, threads, FDs, CPU jiffies and
TCP/UDP namespace counters, container cgroup memory/CPU/throttle/OOM and PSI
pressure snapshots. Missing optional observations remain named unavailable. It recognizes Node, Source and Endpoint schemas,
including Go test output and journal MESSAGE wrappers. Only fixed categories
and numeric field names reach the dashboard/metrics; raw identity fields,
addresses, bodies, request/assignment digests and free-form reasons are omitted.
Observed time is collector time; supplied owner UTC remains separate. It does
not create cross-role trace IDs or infer a failing role from network timing.

The former commands exposed Go-runtime counters and profiles through a
private `ARDENTS_DEBUG_SOCKET` listener. That listener retired with those
entrypoints. The diagnostic tools still read captures and bounded Reader
snapshots from the original builds. The timeline reads retained event formats
and registered current command reports; it does not invent a shared event time
or cross-command correlation.

## Diagnostic lifecycle and bounds

1. Explicitly build/install tools and image; inventory actual image ID, tool
   modules/compiler and Debian package versions. Normal checks install nothing.
2. Mount exact source read-only, private evidence outside Git and named caches.
   Record source revision and SHA-256 of actual tree content, including local
   changes, curated environment and time budget. Command arguments are retained
   only with explicit raw capture; otherwise their exact reconstruction remains
   the caller's obligation. Do not pass secrets as command arguments.
3. Create a new evidence directory; never overwrite an earlier failure. Start
   one owned process group and continuously drain both pipes. Snapshot a bounded
   safe event tail and independent observations once per second. The source
   tree hash, not HEAD alone, identifies a modified candidate.
4. Preserve command exit, caller interruption, whole-run timeout and collection
   failure separately. At deadline send TERM to the group, allow three seconds,
   then KILL; terminate remaining descendants and bound output drain. Failure,
   timeout, saturation or incomplete observation cannot become success.
5. Analyze private profiles offline and compare repeated *declared* conditions.
   Keep race and performance runs separate. Delete sensitive evidence explicitly
   after diagnosis according to the local owner's retention decision.

The runner cancels sampling before publishing the leader's exit to group
cleanup. The cancellation check after the live snapshot admits a process scan.
An admitted scan retains its observations and failures even if exit overlaps
the scan. Zombies count toward the scan bound but supply no live measurements.
If only zombies are seen, the waitable zombie leader confirms the end of
sampling without a record or loss. Missing group evidence alone remains a
failure. The runner joins sampling before reaping the leader.

Finite command collector limits: 16 KiB per input line; 256 recent lifecycle/pressure transitions and one latest periodic resource sample; 16 MiB per
raw stream; 4 MiB per event/sample file; 1024 observed group processes; one-second
sampling; maximum caller duration 24 h. Saturation continues pipe draining and
increments independent loss counters. A disk/write failure is retained and makes
the outcome incomplete. No backend exporter queue exists. Each finite command capture is bounded; its saved-run files do not rotate.
The separate `monitor` command owns the live retained log lifecycle. Arbitrary supervised commands and Go
profiles can write additional files: provision a finite filesystem quota for
long or hostile diagnostics. Log limits are not a filesystem quota.

Live Interface: at most four simultaneous clients and one profile/trace request;
fixed runtime fields; profiles capped at 64 MiB; CPU/trace 1РІР‚вЂњ30 seconds; request
read budget 2 s, write 35 s, idle 2 s, shutdown 3 s. Profiling opts into block
sampling at 1 ms and mutex fraction 10 for the diagnostic process lifetime;
CPU/trace only run on request. These costs change timing. Profiles contain
addresses/stacks and potentially sensitive runtime material, so profile capture
requires explicit `-sensitive` and remains private. Private temporary files are unlinked before the first sensitive write; failed
unlink prevents capture, and the first cleanup failure is retained in the
joined terminal outcome. Failed profile writes never return HTTP success. Runtime counters report process health, not product readiness.

## Environment and privilege boundary

Default runner: no external network, read-only source/root filesystem, no Linux
capabilities, 4 GiB memory, four CPU quota, 512 tasks and finite temporary mounts.
The full gate has a separate finite 8 GiB budget: race fixtures reached the
ordinary 4 GiB ceiling without OOM. Samples include memory/pid limits and
`memory.events:max` so pressure at a hard limit is visible before OOM.
The ordinary runner uses UID 10001. The selected gate profile permits the
existing package-e2e sudo prerequisite within a disposable container. KILL
permits that root test owner to signal and join its deliberately dropped-UID
Endpoint child; it grants no host process access.
Online advisory/module access, SYS_PTRACE debugger and NET_ADMIN/NET_RAW network
fault/capture profiles are individually selected. Network capture also grants
CHOWN/SETUID/SETGID for tcpdump to drop to its diagnostic UID. No Docker socket, host PID,
host network, authority root or user credentials are mounted. Debugger/fault
profiles operate only in the disposable container namespace; do not attach a
product installation to them. The dashboard publishes only host 127.0.0.1:8090,
serves projected records, and has no raw file browsing route.

Docker Desktop shares a VM kernel/cgroup and virtual NIC. Namespace TCP/UDP
counters can include every fixture process; they are not per-peer or per-role
counters and do not measure QUIC loss or useful Application throughput. RSS of
a process group sums per-process RSS and can double-count shared pages. CPU jiffies sum the currently living group processes and may decrease when
a child exits; they are not a monotonic counter or normalized percentage.
Container cgroup CPU counters remain separate from that group sum. Short-lived processes may fall
between samples; Go goroutines require runtime observations, not OS thread
counts. Installed worker, permission-hour, real-host pressure and cross-host
privacy/availability gates retain their original prerequisites.

## Further instrumentation boundary

The package deliberately exposes missing observations as gaps. Useful future
signals outside the explicitly enabled Reader capture below include retained queue/credit and
token stock, JOIN pair lifecycle, cleanup outcome and explicit saturation.
Introduce them at their owning module with fixed categories, finite cardinality,
bounded output and adversarial behavior tests. Cross-role identifiers, targets,
peer addresses or token/body tracing need the privacy owner's explicit design;
the local collector cannot invent them or turn them into metric labels.

Recognized owner categories outside the bounded projection are represented as
unclassified/missing, increment a fixed unknown-category counter, and make
evidence incomplete. Their original value is never copied into telemetry.
For a full retained preparation-stage string use the existing private timeline
command; this panel is a bounded projection, not that exact text interface.

At terminal completion the collector rechecks source content within the same
run budget. A changed/unavailable final inventory invalidates the candidate
receipt with a fixed source-change flag. Freeze the source before an accepted
measurement; this comparison is not a transactional filesystem snapshot.

## Local diagnostic assistant

The CLI report and read-only panel use the same report builder over an explicitly
selected private run, with an optional explicitly selected comparison run.
Its Interface separates command outcome from capture validity and current
capability readiness. It returns finite facts, named missing evidence, the first
available explicitly observed failure with a local event ordinal, separate
cleanup observations and a fixed catalogue of manual next-check templates.
It neither executes recommendations nor accepts HTTP path/action selection.

The builder inspects the bounded projected event history rather than inferring
causality from the latest transition tail. Supplied owner UTC stays separate
from collector UTC/order. Malformed/truncated history or terminal count mismatch
invalidates completeness; lost history cannot establish a first overall cause.
A historical READY, a live process or a clean command exit never grants current
product readiness. Cgroup limit/OOM/throttling observations are container facts,
not attribution to one Node or proof of why an operation failed.

Manifest projection admits only exact source/image digest forms, a recognized
compiler/platform, finite time budget, fixed collector mode and explicit test
race/profiling flags. Tool versions are parsed only from fixed known inventory
formats; arbitrary inventory lines remain private. Full workload/environment
identity is absent from existing receipts and is reported as unknown.
Comparisons retain both outcomes, display known condition differences and
supervisor duration separately, and issue no speedup verdict. A duration requires
a valid start and finish, and its difference requires both durations. Missing
durations appear as JSON null or a dash in text. RSS peaks and comparisons
use observed values, including zero; a missing, null or unavailable RSS
leaves other measured facts in the same sample available. These records
are local observations rather than authenticated Release/qualification evidence.

Admission uses a canonical absolute directory and os.Root-confined regular-file
opens with NOFOLLOW/NONBLOCK. Manifest is at most 16 KiB, tool inventory 1 MiB,
each summary/event/sample file 4 MiB, JSON nesting 32, event/sample records 65536
and each record 16 KiB. Object keys must be ASCII; duplicate case aliases are
rejected before decoding so Unicode field aliases cannot override evidence.
At most eight failures are returned with an explicit
truncation notice. Stored fields are projected again for report, summary and
sample routes; unknown strings/maps never become report prose, HTML or labels.
Byte and record limits are not a transactional snapshot, filesystem quota or
protection against root/same-UID evidence modification. Missing terminal files
remain visible; a live snapshot older than ten seconds is stale observation,
not proof the supervised command or product exited.

Report generation success means a complete capture was explained, even when
the command failed; incomplete/unavailable report inputs give a nonzero CLI
result. Original command exit and failed comparison outcomes remain explicit.
Run instructions and exact report/compare examples belong to the README.

### Panel interaction and previewed export

The panel separates outcome, capture validity, observed failures, gaps, manual
checks, resource history and comparison. Its filter applies only to the 32-event
tail; it cannot establish a first overall failure. Pause stops browser polling,
not the collector or supervised command. Manual refresh remains available.
The RSS plot uses at most 1000 maximum-per-bucket points on observed UTC; peak
facts remain over the admitted sample history. The plot is not test timing.

Automatic and manual refresh use one read-only `GET /refresh` request for the
saved runs. Each request reopens the bounded history of the current run. One
pass supplies report facts, the last filtered sample and RSS bucket peaks.
The time axis spans the first and last observed RSS, including zero. The
comparison uses its own assessment at the same reference time. Nothing is
cached across refreshes. A missing or malformed summary does not hide a
readable plot. A truncated history makes the plot unavailable while the
report retains valid observations and marks the gap. A terminal count mismatch
alone does not suppress the plot. The separate `/report`, `/summary` and
`/samples` views remain available. This does not synchronize writes across
files or bind the separate live Connection observation to a saved run.

Export is browser-local and bounded to 256 KiB. The operator must open a visible
JSON preview before download or copying. A browser download request is not
a save receipt; copying the same preview is the fallback. That preview is frozen across automatic refresh;
changing provenance selection invalidates it and requires another preview.
The default projection omits source/image/tool identity and absolute event UTC.
An explicit checkbox includes the already validated conditions. Both compared
outcomes, completeness, gaps, resource facts and fixed manual recommendations
remain present. Raw logs, paths, command arguments, profiles, keys, Names,
Targets and peer histories are not included. No export upload or control route
exists. Even the projected report is private operational metadata; the operator
reviews its visible contents before choosing to share it elsewhere.

### One owned Reader Connection capture

A configured process debug socket additionally exposes read-only GET /connection.
The first eligible Reader Open during the first ten minutes of that process
session claims one capture. It never rearms or selects a Target. The recorder
retains at most 64 fixed-category records in memory; expiration and dropped
records invalidate completeness without stopping product work. With diagnostics
disabled, the nil/zero trace handle returns the original Context and adds no
recording, timers, callbacks or I/O. Recording itself performs bounded memory
updates and inspects at most 64 error-tree nodes.

The claimed Reader also creates one standard Go execution-trace task with the
fixed type `ardents.reader`. Accepted memory records emit fixed `reader.stage`
annotations; supplied Context cancellation emits a separate fixed
`reader.context-stop` annotation. Joined Finish emits the conservative outcome,
marks a lost capture incomplete, and ends the same task once. Expired, dropped,
unclaimed and post-terminal stage records do not generate extra annotations.
No raw error, deadline, identity or Task ID enters normal logs, metrics or the
socket schema. The trace task uses a separate background Context; it cannot
import authority values, cancellation or deadlines into product work.

This does not start execution tracing or CPU profiling. Start a private trace
request before the selected Reader Open and keep it active through joined
cleanup to observe the whole task. A trace window that starts late or ends early
is partial; absent task boundaries do not prove a joined operation. The runtime
Task ID associates these annotations inside that private execution trace only;
it does not associate separate CPU/heap profiles, a saved command, another
process or an installed deployment. Trace scheduling/blocking observations can
help localize waiting but do not establish remote causality.
The production Reader route observes admission, session activation, worker launch
and operation acquisition, the actual bounded worker activation (launch gate,
readiness and Grant binding), Introduction preparation, JOIN (including the separately
observed initial TLS/native Service authentication), fixed request, document
exchange, Service/worker closure, the current-owner check when actually performed,
local response, caller-cancellation join and session release. Nested phases
overlap and their durations must not be summed. Elapsed/duration values use the
process monotonic clock. The inner worker activation observes its actual 15-second
Context and Service authentication observes its actual WorkSafety deadline Context.
The optional remaining budget is an observation of that
stage's supplied Context deadline, not all authorization, token or protocol limits;
an absent deadline is unknown.

Observation handles explicitly cross the worker's Context re-parenting using
diagnostic values only. Existing authority parents, cancellation, leases,
deadlines, outcomes and wire data are preserved. The returned readResult marks
joined completion only after deferred caller join, session release and owner
cleanup, before publishing its joined barrier. Application EOF and native retired
are not substitutes for this ownership boundary.

Error text and remote/local identities never enter the snapshot. Terminal error
classification is conservative: an untyped refusal remains failed even when its
text mentions cancellation. A separately observed context_stop records canceled
or deadline only from the supplied Context; it does not erase additional cleanup
errors or assert their cause.

CLI connection and snapshot -kind connection, and the panel's optional
connection-socket selection use one strict bounded decoder (32 KiB, exact schema,
fixed fields/categories, ordered paired durations). The socket schema is
ardents-reader-trace-v1; CLI/panel projections use the distinct
ardents-reader-observation-v1 schema with derived missing-stage and association facts. Missing/unknown/duplicate
facts cannot become joined or healthy evidence. The panel's live owner snapshot
is independent of the saved command receipt; their association is unproven.
No owner socket is inferred from a stored directory. Reader snapshots are not
included in the existing command-report export. Socket access retains its owner
Unix permissions; opting into the loopback browser panel exposes the projected
timing metadata to other local processes/users able to reach that listener.
Loopback excludes remote binding, not local adversaries or endpoint compromise.
No Network readiness, installed worker qualification or causal diagnosis follows
from a snapshot. Other Reader operations, Publisher telemetry and Node
queue/credit/token gauges remain outside this capture.

### Debugging consumer workflow

The [diagnostic recipes](../../scripts/diagnostics/README.md#agent-workflow-locate-one-failed-reader-operation)
route a debugging implementer from safe events and a selected private Connection
snapshot to an explicit trace covering one authorized operation and its cleanup.
The standard Go trace selected-task page (`/usertask?type=ardents.reader`) avoids
exporting a verbose text dump of every runtime event. It remains a sensitive
process-wide viewer: selecting one task does not make its listener or artifact
safe for monitoring export. Serve only in the explicit private local diagnostic
context and stop it after use.

Require task boundaries, retained capture completeness, stage outcomes, separate
Context-stop observations and the joined final outcome. A task marked complete
by Go can still contain a lost/incomplete Reader capture. Task-stage ordering and
scheduler views localize observed work and waiting; they do not prove a remote
cause or bind separate CPU/heap profiles to the operation. The recipe includes
existing real Open launch-cancellation and Service request-cancellation tests,
with fixture/installation limits stated separately from their observed cleanup.

### Periodic observations and event logs

Normal monitoring routes periodic `resource-sample` observations to retained
`samples` files, separately from the event log tail and console. Status exposes
`total_samples` and `latest_sample`; these are observations, not alert decisions
or a complete metric query interface. Sample and event sequences are independent.
Non-periodic resource transitions remain events. File retention and delivery-loss
budgets remain shared and explicitly reported.

### Evidence for the debugging implementer

The implementer needs inspectable evidence from one reproduction, rather than
screen scraping or an inferred diagnosis. The existing finite report records
source revision/tree, image/tool versions where available, terminal command
outcome, first observed fixed-category failure and collection gaps. The Reader
connection observation exposes bounded stages and explicitly unproven command
association. Selected private runtime profiles remain separate artifacts.
These facilities are not yet a unified incident package.

The next tooling boundary should assemble those existing receipts with explicit
artifact references and availability/loss information. It must preserve unknown
association rather than join records by timestamp as proof of causality. Missing
operation context, error provenance or product instrumentation requires a bounded
change at the current producer owner; the dashboard cannot invent a component,
operation identifier, severity, stack or source-code location. Product payloads,
keys and credentials are not diagnostic correlation fields. Reproduction recipes
and developer checks remain engineering work, separate from normal monitoring.

### Private reproduction package foundation

The engineering `bundle` CLI assembles a new private JSON index from one explicitly
selected completed capture. It preserves the existing report's command outcome,
capture integrity and gaps separately from assembly success. The index includes
the canonical local evidence root and hashes/sizes of the four required report input
files plus the optional `tools.txt` input when present. It is private operational metadata, not a browser export or proof of causal
association. It never overwrites an existing output or alters the selected capture.

Input/output directories must be canonical, private and owned; inventoried files
must be owned private regular single-link files. Each input has a finite read
budget; assessment uses the same opened root as inventory, which is repeated
after all selected reads. Observed content/input-set changes are refused. This is not an atomic filesystem snapshot or a guarantee against a
malicious owner changing and restoring inputs between observations. Output is
bounded to 256 KiB outside the source and selected capture. A failed write may leave
an incomplete file, which is retained and cannot be silently overwritten.

An optional explicitly selected owned private Reader socket uses the existing
strict 32 KiB native decoder and safe projection. Its outcome, records, missing
stages and unproven command association are preserved. `connection_state` states
whether the selected observation could be read; `available` is not operation
success, present readiness or proof that it belongs to the selected command.
With no selection it is `unselected`. Refused/unavailable/invalid Reader evidence
produces a private partial package with `assembly: incomplete` and a fixed failure
category, while retaining valid command evidence and returning the original error.
Invalid initial capture admission or observed mutation refuses package output and
preserves the original inputs.

Up to eight explicitly selected `-artifact` basenames in the selected capture
can index private profiles, traces, the test executable or raw command receipts.
There is no directory walk, extension-based format claim, raw content copy or
artifact execution. `-artifact` explicitly selects an opaque `private-file`;
`-profile` selects `pprof`; `-trace` selects `go-trace`. Required receipts have
kind `report-input`. Selection shares the same eight-file limit. Each selected file is capped at 64 MiB; one inventory pass
is capped at 128 MiB including report inputs. Both inventory passes validate
private regular single-link ownership and observed identity/content stability.
Hash/size identify observed bytes, not a valid profile format, executable match,
operation association or a replayable reproduction. Raw artifacts may contain
sensitive data and remain private.

Explicit pprof/trace selections are parsed offline by prebuilt standard Go parsers,
using an admitted file descriptor, no selected executable or symbolization, and no remote
source or HTTP listener. The parser has a two-second deadline per selection,
64 KiB stderr budget and either 64 KiB pprof table or 64 MiB trace-to-profile
stdout budget. Output is discarded by default. Explicit `-profile-top` requires
at least one `-profile` selection and retains standard offline pprof top tables
for those selections only, at most ten rows and 16 KiB per table. The JSON
`private_pprof_top` field may contain sensitive embedded function names, build
metadata and profile comments: it stays in this private local package and is
never sent to monitoring, HTTP, Loki or a public report. No executable, source
lookup or remote symbolization is added. Trace-derived output is still discarded.
The package's 256 KiB output budget, artifact inventory, identity checks and
parser/assembly deadlines remain in force. Over-budget, empty or invalid UTF-8
top output fails selection; partial text is not presented as a successful table.
A table shows the profile's default sample type, total and flat/cumulative costs;
this does not establish sufficient sampling, operation/build association or a
cause of failure. Embedded symbols are observed profile content, not authenticated
source provenance. `validation: passed` means the
selected parser accepted the observed bytes, not semantic completeness, profile
coverage, performance diagnosis or operation/executable association. Unsuccessful
validation retains a private partial package with `validation: failed`, returning
nonzero; it does not guess whether failure was corruption, tool availability or
resource limits. Opaque artifacts have `validation: not-checked`.

Assembly has an explicit positive `-timeout` up to 30 seconds (default 10),
recorded as `assembly_budget_seconds`. SIGINT/SIGTERM and that deadline propagate
to inventories, Reader requests and parsers. Parser process groups are canceled
and waited; cancellation does not produce a successful package. Regular-file
filesystem calls remain subject to kernel/storage latency: this is a cooperative
deadline, not a hard kernel-I/O latency guarantee. A deadline during output I/O
can leave a file that must be inspected alongside the CLI error; failed writes
are never silently overwritten. The source/output named roots are checked against
the opened directories before output admission. This cannot prevent an owner
changing paths after the final observation.

Known report input schema/record validation gaps produce incomplete assembly and
a nonzero result while retaining the original interpreted command receipt.
An optional explicit `-command` selects one `command-receipt` artifact. It is a
UTF-8 JSON argv array capped at 16 KiB and 256 string entries, with a nonempty
executable entry and no null/non-string/NUL arguments. It is never executed or
copied into the package. `reproduction` records `unselected`, `available`, or
`unavailable`, a relative artifact reference and the number of argv entries
(including the executable) when validated. Availability means a readable typed
receipt, not proof of command/run association or replayability. The environment
remains `not-fully-declared`; exact flags can be read manually from the selected
private receipt. Invalid selected receipts retain a partial package with the
original command outcome and return nonzero.

Public CLI tests exercise kernel file-size write refusal in a separate process,
retained failed output/no overwrite, unsafe file/path/link/permission admission,
individual/total byte limits and cancellation of an actual in-flight Reader HTTP
request. Original captures remain preserved. Full final gates and completed
bounded review still precede integration. No product/wire
identity or interception grant is introduced by its engineering schema.

### Installed parser prerequisites

The selected Go 1.26 toolchain can build its standard pprof/trace tools lazily.
Preparation is not profile parsing and must not consume the two-second capture
parser budget. Explicit `make tools-install` builds `cmd/pprof` and `cmd/trace`
with the selected toolchain into the writable `GOBIN`, or `GOPATH/bin` when
`GOBIN` is unset. `DIAGNOSTIC_PARSERS_ONLY=1` selects only those standard tools;
it installs no third-party module. Put that directory on PATH. Missing binaries
are an invalid diagnostic environment, never a passing skip or an implicit build.
The diagnostic image and selected architecture CI install them before execution.
`doctor` and image inventory retain their compiler/build metadata. Heap-profile
and runtime-trace CLI tests use an empty Go build cache; parsing must not compile
or fetch tools. Process/output/deadline limits remain unchanged.

### Selected backend filesystem budget observation

The retained local observability experiment exposes a private metadata-only
filesystem inventory for an explicitly selected Compose project. It joins only
that container's PID namespace under the same UID, with no added capabilities,
and observes fixed state, temporary and image-declared data roots. It reads no
file contents or profiles. Missing measurements remain unavailable; shared
filesystem quantities are not attributed to a process or Node. Capacity on
unbounded image-created volumes cannot satisfy a selected quota merely because
the configured database path uses another bounded filesystem.

This observer and its bounded experimental mounts are engineering preparation.
They do not select a production storage layout or establish complete disk-budget
coverage. Docker log bytes, external writable evidence and persistence remain
separate obligations. Reproducible invocation belongs to the
[retained experiment recipe](https://github.com/dianabuilds/ardents-network/blob/63e3b4239d9a803ea0af3d74f07c3f24d9ed7303/experiments/r-171-local-observability/README.md#selected-native-filesystem-inventory).

### Collector storage-refusal observation

The local backend experiment has a separate finite minimal-OTel collector-state
exhaustion profile. It uses only its owned64MiB synthetic state tmpfs and new
verified injection/activation files. Existing project containers or selected state/fixture volumes are refused before evidence creation. Generated padding and a brief selected Loki
pause require queue growth; native ENOSPC, refusal/unavailability and the actual
Prometheus/Alertmanager signal must be observed. A full filesystem alone is
insufficient evidence of collector failure. Recovery preserves the original
failure and separately checks queue drain and source sequence delivery; it does
not recreate the checkpoint database. Installed Node and host crash durability
remain outside this experimental acceptance boundary.

The monitoring rule `CollectorLogEnqueueRejected` reports a positive cumulative
native enqueue-refusal count for the current collector session. Receiver retries
may subsequently deliver the record, so this is distinct from terminal exporter
loss. It remains a warning after delivery recovery until the count is reset;
absence is unknown and restart can clear it. This is neither a durable incident
store nor acknowledgement history. Raw collector errors stay private; they do
not enter the safe projected Node event stream or public profile output.
### Private artifact storage observation

The experiment also measures logical file lengths in one explicitly selected,
account-owned external artifact root whose privacy remains an operator prerequisite, not an observation result. A bounded metadata-only double
observation refuses redirects, changes and the selected 128-MiB overrun, retaining
an aggregate private receipt. It does not read payload/profile content. This
snapshot neither enforces a continuous quota nor proves physical allocation;
Docker logs and filesystem metadata remain separate coverage. Invocation and
limits belong to the experiment's private artifact observation recipe.

### Log retention accounting metrics

The selected monitor exports fresh retained payload bytes/file counts and their
configured limits, plus explicit log-storage observation availability. Values
come from the admitted store's bounded in-memory accounting, not a filesystem
walk. File count includes the empty ownership lock. Missing/stale accounting
omits current quantities; impossible counts fail exposition. Configured payload
limits are not filesystem quotas and exclude metadata/status files/Docker logs.
The Node experiment dashboard plots these quantities and intentional expiry
separately from delivery loss. Retained inventory survives reopening; expiry and
loss counters remain session-local, not durable incident history.

Accounting freshness is independent of the supervisor heartbeat: the file
worker updates logs_observed_at only after a completed retained-inventory
observation. Current storage gauges require both observations within three
seconds. A blocked file worker cannot borrow freshness from a live supervisor;
missing or pre-session accounting remains unavailable.

### Local log delivery and accounting alerts

The Node backend recipe checks native rule behavior before container creation.
`NodeLogAccountingUnavailable` requires a successful selected scrape and six
seconds of explicitly unavailable accounting. It resolves on fresh accounting;
a lost scrape is handled separately, and absent accounting does not become zero.
`NodeLocalLogDeliveryLost` warns when any selected session-local queue/file/
console loss counter is positive. Channels are deduplicated by source without
summing them into unique source bytes. Intentional expiry is excluded. The
warning survives resumed delivery within the same session; reset may clear it.
These rules provide no durable acknowledgement or incident history.

### Journal retention and filesystem capacity

Normal monitor defaults retain up to 1 GiB of log payload for at most three days,
with 16-MiB segments, 15-minute rotation and at most 65 files including the empty
ownership lock. The first reached byte, age or file limit removes the oldest
segments. retain-bytes, retain-for, segment-bytes, rotate-after and retain-files
remain explicit overrides; finite test/preview recipes may select smaller limits.
Retention expiry is reported separately from failed delivery. These payload
limits exclude filesystem metadata, status files and backend/Docker journals.

The Linux monitor observes whole-filesystem capacity through the already admitted
log lock descriptor. It exports total and user-available bytes only while both
file accounting and supervisor observations are fresh; syscall failure is an
explicit unavailable observation. This may describe tmpfs or shared storage and
must not be labelled as physical host disk, per-Node allocation or log bytes.
The backend view plots used fraction (1 minus available divided by total), with
warning at 80% and critical at 90%, each sustained for one minute. Recovery clears
the threshold; missing observations cannot be healthy zero. Windows-native
filesystem observation and end-to-end platform qualification remain unverified.
### Debug profile interpretation

The private runtime response reports this diagnostic owner's configured
block_sampling_rate_ns (1000000) and mutex_sampling_fraction (10). These are
process-wide settings while the debug socket is open, not per-operation metrics
or a runtime query proving another profiler has not changed the settings.
Normal operation with an empty socket does not enable them. Existing shutdown
restores the prior mutex fraction and disables this owner's block sampling.

The explicit real-Node debug recipe collects runtime, CPU, heap, allocs,
goroutine, block, mutex and trace sequentially. The private receipt retains
request start/completion UTC and monotonic elapsed time for each artifact;
those bounds include local CLI/transport work and do not prove exact process
capture timestamps. Only CPU and trace have a requested two-second interval.
Allocation, block and mutex profiles are cumulative sampled observations;
heap and goroutine are snapshots. Sampling overlaps the other explicit captures
and can affect scheduling; representative overhead has not been qualified.
A parser pass does not establish useful samples or a cause. Artefact hashes bind
the inspected bytes; the selected build receipt remains separate provenance,
not operation correlation or process attestation. Profiles stay private and are
never served by Grafana/Loki or exported as monitoring labels.
The private runtime response also reads memory_sampling_rate_bytes from
runtime.MemProfileRate; this describes allocation sampling, not a memory limit.

### Persistent backend replacement observation

The explicit R171 `probe-otel-persistent` engineering profile uses five ordinary
local Docker state volumes instead of an active RAM mount anchor. A finite
synthetic source continues while all five backend containers are stopped,
removed and recreated. The oracle checks fixed historical metric/log rows,
retained silence identities, an unprovisioned Grafana database marker and
collector restart/read-position behavior. Provisioned dashboards alone cannot
prove Grafana database persistence. Only empty root-owned volume roots receive
initial UID/GID10001 mode0700 ownership; reopening admitted roots requires no
DAC bypass or recursive changes. Normal backend processes remain unprivileged.

This does not select a production storage layout, qualify a persistent real-Node
journal or prove daemon/host crash durability. Named-volume retention survives
container replacement but is not a filesystem quota. Explicit probe time/TSDB
limits remain distinct from normal monitor log retention. The experiment recipe
owns its actual command and retained failed attempts.

### Persistent real-source monitor observation

The R171 persistent Node preview adds an explicitly admitted sixth volume for
safe monitor journal state. Source-container replacement reopens its retained
segments with normal1GiB/72h/16MiB/65file budgets. Backend retention is independently
configured: Prometheus72h/1GB, Loki72h compaction and Alertmanager72h. Loki eligibility
and asynchronous chunk deletion are not an exact disk-erasure deadline or quota;
compactor state stays in the persistent Loki volume. Manual log deletion is not
exposed by this selected profile. Normal monitoring still has no debug socket.

Its fixed-interval oracle compares historical samples and log-row multiplicities,
checks a separate unprovisioned Grafana database marker and requires a finite
newer monitor session. Sealed safe journal payloads are checked while stopped
and after reopening. Container receipt/setup success alone is not this evidence.
The finite generated product fixture state is recreated separately: this does
not establish supported product State/authority persistence, installed Node
restart, native Windows support or host/daemon crash durability. Disk-budget
admission and full integration remain separate from these observed boundaries.

### Ready-component incident history boundary

R171 now supplies an explicit synthetic Grafana-managed rule trial using the
native annotation database for pending/firing/recovery history and tagged
operator acknowledgement notes. Native expiring silences remain separate.
Age/count budgets and persistent-database replacement are observed separately
from filesystem quotas. This does not implement the normal-Node incident route:
current Node rules are Prometheus-evaluated, and Grafana history applies only to
Grafana-managed rules. A normal-rule migration must preserve source loss,
NoData/query failure, measured-health semantics and notification authority before
that requirement is accepted. The operator-note convention records an action;
it does not change health, assign exclusive incident ownership or deduplicate
operator acknowledgements automatically. Its explicit recipe belongs to the
[retained R171 experiment](https://github.com/dianabuilds/ardents-network/blob/63e3b4239d9a803ea0af3d74f07c3f24d9ed7303/experiments/r-171-local-observability/README.md#native-incident-history-trial).
