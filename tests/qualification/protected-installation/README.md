# Public initial installation capture

Run the explicit driver on each separately admitted Ubuntu 22.04/systemd 249
or Ubuntu 24.04/systemd 255 x86-64, cgroup-v2 host after preparing the actual public Release, Network,
Source and Custody prerequisites. It installs the fixed resources selected by
the request and starts the actual installed unit. Use dedicated authorized hosts.

```sh
sudo sh tests/qualification/protected-installation/run-ubuntu.sh \
  /absolute/pinned/ardents independently-verified-sha256 \
  /absolute/request.json /absolute/installation-root /absolute/new-evidence
```

The program digest must come from independent artifact verification. The request
must contain genuine current authority inputs; this driver creates no keys,
permissions, test responses or acceptance shortcuts. The product commands own
complete request validation. A missing selected prerequisite is an invalid
environment, never a passing skip.

The new private evidence directory must be outside both the checkout and the
installation root. It retains each stdout, stderr and exit code, plus the
verified program digest and capture scope before the first command. Set
`ARDENTS_INSTALLATION_SOURCE_REVISION` to the program's full source commit when
known; otherwise the record explicitly says `unknown`, never infers identity
from the checkout used to run the driver.
Any failure stops this attempt without retry, reset-failed, cleanup or root/floor
deletion. Explicit recovery is a separate operation with fresh authority.
Captured diagnostics may contain local paths; keep them private.

This captures public provision, installation-check and real system-manager
start. It does **not** establish participant readiness, upgrade/recovery fault
coverage, the two-Endpoint Service journey, namespace/seccomp/cgroup confinement,
joined empty scopes, or restart acceptance. A successful systemctl start for a
Type=exec unit is only manager-start evidence. Docker cannot substitute for the
admitted host. No actual admitted-host execution is claimed by adding this driver.

After the real Reader Endpoint is admitted and ready, capture one public read
with `python3 capture-read.py /absolute/ardents-text program-sha256
/absolute/application.sock /absolute/transferred-link expected-presentation-sha256
/absolute/new-private-evidence`. Supply the independently verified program and
expected digest of the **presented output bytes**, not an assumed document-file
digest. Transfer the actual public Target Link from the Publisher separately.
The driver uses pipes because the text UI refuses regular-file stdout, preserves
the command exit and any timeout, and never retries. Its private output can
contain document content and must not be published. It does not create authority,
establish participant readiness, identify the Carrier, observe Descriptor refresh,
or qualify withdrawal, restart, the two-host journey or confinement. Use the
separately admitted hosts and retain the installation and host observations.

## Offline file measurement rehearsal

From the repository root, run the synthetic check with Python 3.11 or later.

```sh
d=tests/qualification/protected-installation
python3 -I -S "$d/test_measure_file.py" -v
python3 -I -S "$d/test_measure_file.py" --emit | python3 -I -S "$d/measure-file.py"
```

The first command also runs in the architecture tests. The second streams
one synthetic plan and its observations as JSON lines and prints one
diagnostic summary. All inputs are generated locally. Keep the original
input and failures outside the checkout. The reducer refuses incomplete or
extra attempts, mismatched identities, failed outcomes and unstable controls
before printing any summary. Never replace a failed attempt. A failed normal
read has infinite completion time in the
[qualification matrix](../../../docs/development/privacy-qualification.md).
This smaller check stops the comparison on any failure.

### What the existing drivers observe

| Source | Start and end | Limit |
| --- | --- | --- |
| [Latency participant](../../../internal/domain/endpoint/latency_native_linux_test.go) | Before Reader.Open through ReceiveFile, including its terminal and cleanup checks. The additional Close error also fails the attempt. | One dual-role TCP fixture, a short reference document, separate Permission preparation, a primed warm loop and separate fresh cold contexts. No installed 64 KiB pair. |
| [Reader participant](../../e2e/endpointinstalled/journey_participant_native_linux_test.go) and [JourneyTiming](../../e2e/endpoint/journey_stream_linux.go) | NewMeasuredJourneyOutput before stream connect Run, first and last nonempty stdout writes after digest updates, Finish after Run returns with output joined. | Includes local process launch and output handling. The exact authorized request, first wire byte, Terminal instant and kernel exit instant are unavailable here. |
| [Controller](../../../internal/domain/endpoint/endpoint_journey_native_linux_test.go) | Exchange duration includes controller messaging. Direct TCP measures received bytes on an established socket before publication and after transfer and withdrawal in the ordinary file case. | The printed rates and drift are rounded. The log omits single-write timing and the paired controller retains only rates for comparison. Preserve the original proof and timing before reduction. |
| Participant resources | Original Endpoint MainPID VmHWM before and after the batch. | Lifetime peak for one PID. Its difference cannot supply residual RSS, worker memory or CPU. [Idle counters](../../e2e/endpoint/idle_resources_linux.go) read cgroup CPU and memory.current under a stable cohort. The latter includes non-RSS charges. |

The original dev reference `c8d1a113320c9c0c1c3600e732fbf2d8584a4254`
has a TCP-only cross-host file driver and lacks the automatic Admission
case. Keep any unavailable cell explicit. The driver at `53f35f40c`
retains the same timing fields and direct size check as `f8f0ada99`.
It also paces the first 32 MiB of the 64 MiB Service continuation case.
Exclude that case, the paced expiry case, restarts and induced losses from
healthy unpaced throughput. These source comparisons establish no installed
result. No participant, authority, host probe or release runs here.

### Reproducing a comparison

Use the emitted plan as the input example. Freeze the full source revision
and artifact inventory SHA-256 per build. Bind every observation to that
build and the same profile. The manifest SHA-256 must cover host pair and
placement, offered load, direction, unpaced input and output, payload seed,
network conditions and seed, role inventory, sampling cadence, observation
boundaries and settling interval. Use separate plans per Carrier and seed.
The synthetic reducer checks declared identities only. It cannot attest that
a host applied a manifest. Keep raw PairMessage, links, identifiers and
private material out of the projection.

1. For baseline then candidate, record each scheduled pair in order, cold
   then warm, indexed from zero. Use ready Endpoints and an already published
   65,536-byte file. Record bootstrap separately. Cold requires no cached
   destination, token stock or prepared prefix. Preserve durable floors.
   Warm opens a new Connection in the same context 1–30 seconds after that
   verified read, without an open Connection or reserved JOIN. Keep the same
   publication live through both reads. Each outcome covers just the Reader
   exit and its clean Terminal. Only after the warm read does the controller
   withdraw and join, attaching the shared publication result to the warm row.
   The publish command may already have returned while the Publisher remains
   active. Neither withdrawal nor Publisher shutdown precedes the warm read.
   Prove those conditions separately. A repeated CLI invocation alone cannot establish
   temperature. The example's 20 pairs exercise nearest rank. Qualification
   requires 1,000 pairs per run, three declared seeds and the prescribed pacing.
2. For each read project integer nanoseconds and byte counts from JourneyTiming.
   Report separate cold and warm nearest-rank p95 values at rank
   `n - floor(n/20)`. CLI completion sums FirstByte, Elapsed and AfterLast
   on the Reader's monotonic clock. A single write has no body interval.
   Keep this proxy distinct from the [full response limits](../../../docs/product/protected-service-workload.md#acceptance-and-limits)
   of 3 s cold and 1 s warm from an authorized request. The unchanged drivers
   provide neither the required installed 64 KiB series nor that start marker.
3. Follow the pairs with direct TCP before, one protected 33 MiB published
   file and direct TCP after. Use the same generated input (journey seed 3)
   and empty reverse direction. The current direct fixture accepts only
   33 or 64 MiB forward. Never substitute either control for 64 KiB latency.
   Verify exact length and SHA-256 against the independent plan each time.
   Require successful publish and Reader exits, one authenticated clean
   Terminal, joined completion including withdrawal and zero reservations
   from the owning checks. These facts need separate evidence beyond the
   timing records. Missing evidence precludes a comparison.
4. Body MiB/s uses BytesAfterFirst divided by 2²⁰ and Elapsed in seconds.
   Report the longest inter-write pause and preceding byte offset, plus the
   last-write to CLI return delay. Require both direct rates positive and
   `max/min <= 1.10` before dividing protected rate by their arithmetic mean.
   Compare exact fractions before rounding. This diagnostic does not cover
   the separate 60-second direct qualification workload.
5. For that protected file only, bracket work on each host from immediately
   before publication through joined withdrawal and the fixed settling
   interval, excluding both controls. Record ordered start, active and settled
   samples for Reader, Publisher and every other declared role. Retain a
   stable accounting scope per role including workers, helpers and CLI.
   For each transfer use a cohort digest of the fixture host alias and local
   accounting scope identity including its generation, with unambiguous
   encoding. Equal local numbers on different hosts identify different scopes.
   Bind the digest to the scope independently of the role name and counters.
   Reusing a cohort across roles in a transfer always fails. Distinct digests
   cannot prove disjoint processes. Verify membership on the host.
   Sample cumulative CPU microseconds including retired children, and sum
   concurrent process RSS in KiB. Divide CPU delta in seconds by 33 verified
   MiB once. Report initial, maximum sampled and settled absolute RSS.
   Shared pages can count twice and short peaks can be missed. Never sum
   individual lifetime maxima. Missing attribution, reused scopes or absent
   workers invalidate collection. The reducer checks indices, phase, cohort
   digest and counter order. Worker coverage and cadence require independent
   host observation. The current drivers lack those observations.

Only synthetic inputs are supported. No latency verdict, speedup, protocol
acceptance, resource ceiling or two-host qualification follows from this check.
