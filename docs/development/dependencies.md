# Dependency register

## Closed-release Carrier selection and source

[ADR-0136](../adr/0136-return-quic-from-patched-official-source.md) returned
QUIC to the Carrier set of the nearest closed release on 2026-11-28 and
supersedes [ADR-0122](../adr/0122-select-tcp-only-closed-release.md) for the
Carrier set. The return is delivered in stages (#1080, #1081, #1082). The
Carrier selection admits QUIC again through the Route adapter
`internal/domain/route/transport/quic` (#1081); until the both-Carrier
qualification is accepted (#1082), no installed role is qualified on QUIC. Canonical historical identities stay recognizable, and no
fallback between Carriers is selected. Selection is not qualification, and
unverified exclusion is not release admission. A changed graph must pass module
integrity/tidiness, current vulnerability and repository gates.

### Dependency source: quic-go v0.66.0 with the retained reply-budget patch

[ADR-0136](../adr/0136-return-quic-from-patched-official-source.md) selects this
source for the returning Carrier. It is reviewed here on 2026-11-28; the
responsible owner is the Route transport adapter and this register.

- **Identity.** `github.com/quic-go/quic-go` `v0.66.0`, module sum
  `h1:NCsBBGZrI2HZC6aKt4I89T5i4Crt39EYNqkh0w2Wgmg=`, source commit
  `d08d86670a1b480bb81a216fb59f6a2b23e8d444`, rechecked against the Go module
  proxy and checksum database. `go.mod` replaces the module with
  `third_party/quic-go`: the module's root Go files, `go.mod`, `go.sum`,
  `LICENSE`, and the packages `internal`, `qlog`, `qlogwriter`, `quicvarint`
  and `testutils`, byte for byte, with
  `experiments/r-172-quic-return-path/quic-go-v0.66.0-probe-budget.patch`
  (SHA-256 `f5573d4c91a971b46a96135e72cae968f90c8fe18352f38f5da9a62c9dde0b9d`)
  applied. That is 173 production and 157 test Go files. The patch changes
  three production files (`connection.go`, `packet_packer.go`,
  `path_manager.go`) and four test files.
- **Integrity check.** `TestQuicGoSourceIsPublishedModuleWithOnePatch` in
  `internal/architecture` downloads the published archive when the module cache
  is cold, verifies its sum and commit, rebuilds the selected files with the
  patch and fails on any other byte in the directory.
  `TestQuicGoImportsAreRegistered` lets only that directory and the Route QUIC
  adapter `internal/domain/route/transport/quic` import the library. `make
  quic-go-source-test` runs the module's own unit tests inside the copy; it
  belongs to `make quick-check` and `make check`.
- **Why a copy.** No official release carries the correction on this date:
  upstream `master` at `220f6c06007ad87ed8efa7746052f6aab8137fa6` still pads
  every path probe to 1200 bytes. The public fork `qoke/mp-quic-go` fails the
  rule below. ADR-0136 admits the copy as a time-bounded exception to the
  no-vendor-tree rule and to the one-root-module rule.
- **License.** MIT; the module's `LICENSE` file is kept, copyright the quic-go
  authors and Google.
- **Closure.** The copy keeps the published `go.mod`: `x/crypto v0.54.0`,
  `x/net v0.56.0`, `x/sync v0.22.0`, `x/sys v0.47.0`, and `testify`,
  `go.uber.org/mock`, `qpack` and `go-ossfuzz-seeds` for its own tests. The
  root module selects its newer pins. The product imports the module only
  through the Route QUIC adapter (#1081).
- **Exposure.** A UDP transport library: it parses untrusted packets, holds
  session keys and writes to the network. Its production code imports `unsafe`
  in six files, calls `panic` in 41 and defines `init` in nine; it has no cgo.
  It is admitted as third-party code by this review. The first-party rules for
  these constructs, file ownership and package registration do not reach the
  directory: the shared repository walker in `internal/architecture` skips
  `third_party`. The three files under `internal/testdata` are the module's
  public localhost test certificate and key, published in the module archive;
  the key-material patterns of `.gitignore` except exactly that directory for
  them.
- **Vulnerabilities.** The Go vulnerability database lists eight advisories for
  the module; the latest is fixed in v0.59.1, so the version contains every
  published fix. The module keeps its official path, so `govulncheck` maps a
  future advisory to it; each review repeats that check by hand.
- **Update.** On a new upstream release, replace the directory with the
  selected files of that release, apply the patch again with the experiment
  runner's context-exact applier (a conflict fails loudly), update the version,
  sum, commit and selection in this section and the integrity test, then run the
  session test of R-172 and the module's tests.
- **Removal.** On the first official release that carries the correction,
  verified by the session test of R-172, drop the patch and the copy and
  require that release. The module itself leaves after its last maintained
  caller is retired.
- **Invalidation.** A changed patch, a different selection, a new advisory, a
  loss of upstream support or a change to the correction invalidates this
  section.

## Native Source preflight dependency renewal

### Source build and qualification interpreters

The separate JOIN public-plan tool has the same isolated standard-library call
surface and no private signing or runtime use. It consumes the unchanged fixed
Node/Control builder records, including their original
`ardents-forwarding-build-execution-v1` and `ardents-forwarding-build-sbom-v1`
evidence identities. Those records grant no Forwarding or JOIN duty. The JOIN
descriptor, plan and signed pair retain their separate exact purpose. Capture
actual interpreter/package/library integrity with its component receipt under
the same scoped-use rules below; no new module or technology is selected.


The separate Forwarding controlled-build and public initial-plan tools use the
same isolated standard-library interpreter surfaces reviewed here. They build
only the actual Node and Control inventory and retain Forwarding-specific
records; they call no Source preparer or signer. Their additional `stat` use
compares source file modes. No Python package, product runtime, TLS, archive or
private signing dependency is added. Capture the actual interpreter hash and
package integrity with their final build receipt under the same exact-use rule.

Reviewed 2026-10-22. The separate Source build/public-plan tools use only isolated
CPython standard-library mechanisms (`-I -S`), with no pip dependencies or product
Python runtime. The digest-pinned Go image supplies Debian12 Python3.11.2,
`python3.11-minimal` / `libpython3.11-stdlib` `3.11.2-6+deb12u9`; interpreter SHA256
`9bee109da0dce17a7c9eeaca9f420cc6770a9fe143b9382d73bd22fe59b21a5f`.
The build recipe records the actual interpreter version and executable hash.
Source startup qualification uses the separately reviewed Ubuntu3.12.3 `.12`
interpreter below. Both retain PSF/package copyright terms; final receipts must
capture actual interpreter, imported-file and linked-library package integrity.

The [upstream branch policy](https://devguide.python.org/versions/), accessed on
that date, maintains security fixes for3.11 through October2027 and3.12 through
October2028. [Debian's Bookworm LTS handover](https://www.debian.org/News/2026/20260712)
retains distribution support through June2028, with package exclusions requiring
separate checking. Neither policy proves these exact patches fully fixed.
The Bookworm `debian-security-support` `1:12+2026.06.30`
[ended](https://sources.debian.org/src/debian-security-support/1:12%2B2026.06.30/security-support-ended.deb12)
and [limited](https://sources.debian.org/src/debian-security-support/1:12%2B2026.06.30/security-support-limited)
lists, accessed on that date, contain no Python3.11, OpenSSL or glibc exception.
This distribution support is distinct from upstream patch currency. Its limited
binutils support requires trusted build inputs; the selected no-cgo product build
uses the pinned Go toolchain and verified source/modules, with no supplied native
object or archive input. Explicit race-test C/compiler use remains a separately
inventoried tool surface; it does not enter the distributed product.

The [Debian3.11 tracker](https://security-tracker.debian.org/tracker/source-package/python3.11),
accessed on that date, retains open findings in TemporaryDirectory cleanup
(CVE-2026-12345), tarfile (-11972, -11940), XML (-7210, -6879), base64 decoding
(-3446, CVE-2025-12781), configparser (-0864), POP/IMAP
(CVE-2025-15367, -15366), plus the in-tree interpreter layout (-12003) and
pkgutil resource lookup (-3479). These scripts call none of those affected APIs.
The installed Linux interpreter/stdlib is a trusted, package-owned fixed layout;
the build consumes a read-only source snapshot, not a supplied Python tree.
No severity or tracker disposition supplies an exemption.

The startup observer compares canonical encoding of its independently pinned
expected bundle; it never decodes the peer's base64. Python performs no TLS,
HTTP, mail, XML, HTML, archive extraction/decompression or credential protocol.
Actual Source TLS remains in the Go command. The newer
[Ubuntu USN-8744-1](https://lists.ubuntu.com/archives/ubuntu-security-announce/2026-September/011170.html)
fixes cookie, Expat, tar extraction and HTML paths, likewise outside this use.
The earlier interpreter review below still applies to its other excluded APIs.

The build interpreter's `_hashlib` links Debian `libssl3` `3.0.22-1~deb12u1`;
its SHA256-only use supplies no OpenSSL TLS or certificate consumer. The
[OpenSSL package tracker](https://security-tracker.debian.org/tracker/source-package/openssl),
accessed on that date, still lists DTLS (-84782, -75806), SM2 (-77696), CMP
(-75805), elliptic-curve multiplication (-54872), CRL distribution points
(-35189), all CVE-2026, and PowerPC CVE-2025-27587. None is a SHA256 path;
this selected image is amd64. Record actual library/package integrity with the
closure; current package version alone is not a fix or broad OpenSSL approval.

The same exact-use review covers the mapped Expat, zlib and libc libraries.
Capture package copyright, file hashes/modes, empty package-integrity results,
non-set-id interpreter and `AT_SECURE=0`, and absence of loader/crypto injection
environment variables. Both interpreters use trusted installed layouts; product
Go artifacts have cgo disabled. Primary sources below were accessed 2026-10-22;
their open findings remain open rather than being accepted by severity:

| Mapped dependency and current finding | Selected interpreter use |
|---|---|
| [Expat tracker](https://security-tracker.debian.org/tracker/source-package/expat): CVE-2026-102633, -77214, -56132, -41080, CVE-2025-66382 and CVE-2023-52426 | No XML, DTD/entity parsing or xmlwf consumer. Check complete calls and imported modules separately from the mapped-library inventory |
| [zlib tracker](https://security-tracker.debian.org/tracker/source-package/zlib): CVE-2026-85091, -27171 and CVE-2023-45853; [Ubuntu USN-8706-1](https://ubuntu.com/security/notices/USN-8706-1) | No gz/MiniZip, archive decompression or CRC-combine call/input. Keep the tracker findings even where version applicability is disputed; that dispute is not the exclusion |
| [glibc tracker](https://security-tracker.debian.org/tracker/source-package/glibc): CVE-2026-97399, -95818, -86805, -89092, -80489, -77117, -19542, -19499, -18374, -8674, -6791, -6368, -6238, -5928, -5450 and -5435 | Power8 is outside amd64; the two loader cases require set-id/AT_SECURE execution. No nscd, legacy iconv, deep tdelete, strfmon, fopen ccs extension, DNS, shell wordexp, wide-character ungetwc or scanf input is supplied. No ctypes/plugin or libc regex/glob consumer is admitted. Native manager/NSS use needs its separate receipt |
| [Ubuntu OpenSSL USN-8847-1](https://ubuntu.com/security/notices/USN-8847-1), Noble fix `.16` versus mapped `.9`; [USN-8861-1](https://lists.ubuntu.com/archives/ubuntu-security-announce/2026-October/011328.html) | SHA256-only use excludes CRL, EC/SM2, CMP, DTLS/TLS and QUIC paths. The latter notice additionally concerns26.04 QUIC. No Python protocol/certificate consumer is created |

Actual mapped build versions are Expat `2.5.0-1+deb12u4`, zlib
`1:1.2.13.dfsg-1` and libc `2.36-9+deb12u14`; native versions are Expat
`2.6.1-2ubuntu0.4`, zlib `1:1.3.dfsg-3.1ubuntu2.1`, libc
`2.39-0ubuntu8.7` and OpenSSL `3.0.13-0ubuntu3.9`. Package integrity and these
API/input exclusions supply no fully patched or general host claim.

Reproduce the scoped check by loading each selected script with `runpy.run_path`
under `-I -S` without `__main__`, recording every file-backed imported module and
its SHA256, and inspecting the complete source call surface. Exercise the actual
offline build/plan chain separately; before PO acceptance, startup checks are
syntax and natural invalid-environment refusal only. Sampled imports alone do
not establish non-applicability. Final native/build receipts must bind their
exact source, OS packages/libraries, current advisories and support exclusions;
this registration does not qualify an installed run. Renew on any changed input,
call surface, interpreter, library or advisory. The Product Owner and Codex own
renewal through the existing explicit tools-install workflow.

### Offline initial Source Release producer

Canonical Control's separate fixed Source signing purpose directly uses the
already registered go-tuf/v2 metadata and Sigstore signature implementations,
with standard-library Ed25519/PKCS#8. It admits only the initial Node/Source
target pair, the exact selected Source template and a static Linux-amd64
`ardents-node` program; it does not extend the Endpoint-only signer or import its
runtime owner. Five distinct protected private keys and ordinary three-signature
roles remain unchanged. New Release independently verifies the exact generated
pair under one fresh diagnostic history before public metadata output; keys
remain in command composition through original input checks and joined Close.
No module version or cryptographic primitive changes. This new caller requires
its own final source/binary vulnerability and imported-closure receipt; earlier
verification-only or Endpoint-signing findings do not qualify it. Project-owned
keys/rebuild records supply no independent custody or builder claim, and signing
supplies neither the exact PO bootstrap acceptance nor installed qualification.

### Initial stopped Source mutation applicability

Reviewed 2026-10-21 for the separate bounded initial stopped transition. This
adds one fixed `useradd` invocation and original-manager D-Bus `Reload` and
fixed Source `LoadUnit`/complete property observations. The previous read-only
receipt is not acceptance of these mutations. No Go module version changes.
The existing godbus v5.2.4 bounded decoder/private transport, same unique owner,
original caller cancellation and joined Close remain required. SourceStopped
has no arbitrary method/unit selector, reconnect, Start, Stop or enable API.
The [systemd manager contract](https://www.freedesktop.org/software/systemd/man/255/org.freedesktop.systemd1.html),
accessed 2026-10-21, distinguishes daemon `Reload` from service reload/restart
and `LoadUnit` from Start. Actual systemd255 facts must verify the distinction.

The native [Ubuntu Noble useradd contract](https://manpages.ubuntu.com/manpages/noble/man8/useradd.8.html),
accessed 2026-10-21, defines system-account creation, locked default password,
explicit numeric UID, user group, no home and no log initialization. System
accounts do not allocate subordinate IDs without `-F`. This consumer additionally
fixes gid range, nologin/home/comment, disables mail spool, refuses local account
hooks and nonempty supplementary defaults, and checks exact database preimages
and its resulting locked identity. The original fixed helper is joined under
its creating locked OS thread, a new PID namespace and parent-death SIGKILL.
The helper is namespace PID1; kernel teardown joins its descendants before init
reap. Existing nscd/SSSD cache helper binaries refuse: the reviewed shadow
[nscd](https://github.com/shadow-maint/shadow/blob/4.13/lib/nscd.c) and
[SSSD](https://github.com/shadow-maint/shadow/blob/4.13/lib/sssd.c) mechanisms can
spawn those fixed commands, whose cache mutations are outside this finite
local-files account contract. Hook-directory absence/original inode/access and
emptiness are reobserved before helper admission and through final custody.
Native helper failure
is retained uncertainty, never adoption or permission to repeat a birth.

`passwd`/shadow, login, libc/NSS, libaudit, libcrypt, PAM and SELinux helper
dependencies belong to Ubuntu's signed native packages; they are not a new Go
runtime dependency or identity authority. Their license/support and current
security acceptance require the actual stand package inventory, binary/library
closure, package-integrity/security-update and scoped advisory evidence with
each final native receipt. [Ubuntu's package inventory](https://packages.ubuntu.com/noble/passwd)
identifies that native closure; release support alone or a module-only Go scan
cannot qualify it. Existing scoped OpenPGP non-applicability likewise supplies
no native-mutation exemption. Native/race and vulnerability results remain
acceptance evidence in the selected issue; this registration is not a PASS.

The exact-use native renewal retains Ubuntu `passwd`/login
`1:4.13+dfsg1-4ubuntu3.2`, libc `2.39-0ubuntu8.7`, systemd/libnss-systemd
`255.4-1ubuntu8.14` and dbus `1.14.10-4ubuntu4.1`. These are not claimed as the
latest available patches. Capture actual linked-library/file/package integrity,
native configuration, disabled services and tool source/binary closure with
each final receipt. Reproduce the following scoped applicability; no severity
or empty scanner result substitutes for it:

| Known native finding / primary source accessed 2026-10-21 | Bounded stopped-transition applicability |
|---|---|
| [shadow CVE-2024-56433](https://ubuntu.com/security/CVE-2024-56433), subordinate-ID defaults | Fixed `--system` without `-F` bypasses subordinate-ID allocation in the reviewed useradd source. No subuid/subgid file is opened for mutation; no user namespace mapping helper is invoked |
| [shadow CVE-2019-19882](https://ubuntu.com/security/CVE-2019-19882), setuid account tools | Ubuntu explicitly compiles with `--disable-account-tools-setuid`. Original helper is root-controlled and set-id files refuse. No arbitrary user authentication/PAM ceremony is selected |
| [systemd USN-8119-1](https://ubuntu.com/security/notices/USN-8119-1) | Installed `.14` contains the cgroup-path and udev security fixes. New Source operations retain fixed original manager/path and never supply an arbitrary cgroup path |
| [systemd CVE-2026-40226](https://lists.ubuntu.com/archives/noble-changes/2026-June/056564.html), fixed in `.16` | In the stopped-transition stand systemd-nspawn is absent and never used; it uses original unshare/chroot and a separately verified private rootfs/namespace/cgroup, with no nspawn settings, BindUser, Ephemeral or pivot_root input. The separate #391 S2.1 platform-led pair qualification uses systemd-nspawn on patched host systemd at or above `.16` (scoped below) |
| [systemd USN-8626-1](https://ubuntu.com/security/notices/USN-8626-1), newer `.17` | Affected homed/oomd and the newer-release machined paths are not started or consumed. The private minimal target starts only its manager/system bus; NSS admits only files/systemd with no homed/userdb service. No home records, login, polkit operation or pressure-kill IPC is selected |
| [glibc USN-8611-1](https://ubuntu.com/security/notices/USN-8611-1): CVE-2026-4046, -4437, -4438, -5435, -5450, -5928, -6238 | IBM iconv conversions, DNS/reverse-DNS/debug-print records, wide-character ungetwc and scanf `%mc` with width greater than1024 are outside this finite call/input contract. Native arguments/configuration are fixed ASCII; useradd uses C locale, NSS contains no DNS backend, and the stand has private network with no external protocol input. Verify original helper/configuration and dynamic closure; product commands are Go no-cgo. This does not qualify general host libc use |
| [PAM USN-8601-1](https://lists.ubuntu.com/archives/ubuntu-security-announce/2026-July/010963.html), CVE-2026-54411 | No PAM userdb/password comparison or repeated authentication is invoked. Source is never started, useradd's Ubuntu account-tools build omits that setuid/PAM path, and the private target supplies no login/PAM service |

### Scoped systemd-nspawn use: #391 S2.1 two-manager platform-led qualification

Reviewed 2026-11-18. The `endpoint_pair_native` qualification controller
(`tests/e2e/endpointinstalled/endpoint_pair_native_linux_test.go`) uses `systemd-nspawn` as a
qualification-environment tool to provision two separately admitted Ubuntu/systemd
managers on the Product Owner host. It is not a product runtime dependency and
adds no `go.mod` entry. Bounded applicability for the native findings above:

- Host manager (the nspawn binary's own systemd): `255.4-1ubuntu8.18`
  (`dpkg -l systemd`, accessed 2026-11-18), at or above the CVE-2026-40226 `.16`
  fix and the USN-8626-1 `.17` path. The controller refuses a host without
  `systemd-nspawn`/`machinectl`/`debootstrap` and cgroup v2.
- Guest managers: a cached debootstrapped noble rootfs whose systemd is upgraded
  via `apt-get --only-upgrade systemd systemd-sysv libnss-systemd dbus` to the
  current patched noble release before any guest is cloned; the controller asserts
  each guest's systemd package version is at or above `.16` and refuses an
  unpatched manager as an invalid environment. debootstrap's release snapshot
  (`.8`) alone is not admitted.
- Each guest is a fresh private rootfs with its own PID-1 systemd and separate
  PID/mount/cgroup namespaces and pivoted root, sharing only the host network
  namespace (fixture loopback). No `BindUser`, `Ephemeral`, `--private-users`
  mapping or arbitrary cgroup path is supplied; the private minimal target starts
  only its manager/system bus. No homed/userdb, login/PAM, polkit operation or
  external protocol input is selected; fixture authority is local and signed.
- This is component/acceptance evidence with fixture authority, not whole-host
  privacy qualification. Capture the actual host/guest systemd package versions
  and namespace identities with each final receipt; a passing run alone does not
  establish ongoing patch currency.

Actual useradd ELF linkage is libaudit, libselinux, libsemanage, libc, libcap-ng,
PCRE2, libsepol, bzip2 and the original loader; it has no direct PAM dependency.
The broader manager/bus/interpreter closure does link PAM, cryptographic,
compression, XML and protection libraries, so it must be inventoried separately.
Those links grant no use of their unselected protocols or inputs. Native
package integrity covers every owner of the actual linked files, not merely
the useradd package or a nominal dependency list. Preserve exact hashes,
versions, copyright files and excluded-helper observations with that receipt.

The shadow and ordinary Ubuntu native-library licenses remain those of their
package-owned copyright files; record the actual files with the closure rather
than assuming one license for the whole passwd package. These are existing OS
prerequisites, not vendored or newly distributed Go libraries. The Product Owner
and Codex own renewal before a changed native surface, configuration or advisory.
Any operational/full-host use needs its own current patch acceptance; this review
admits only the declared isolated stopped-transition profile.

Reviewed 2026-10-21 before changing the module graph. The Source read-only
preflight adds a third narrow consumer of the existing private godbus mechanism,
`installation/systemd/source_preflight_linux.go` at that revision. It uses only fixed read-only
manager/namespace calls on the original root Unix connection, retains its unique
owner, and joins original I/O and cancellation through Close. Existing bounded
frame validation remains mandatory; no reconnect, address discovery, FD passing,
exported object or mutation is added.

The [upstream policy](https://raw.githubusercontent.com/godbus/dbus/master/SECURITY.md)
supports security fixes only in the latest release. The
[release inventory](https://github.com/godbus/dbus/releases), accessed 2026-10-21,
now names **v5.2.4** (2026-10-13). Select that maintained patch instead of the
previous v5.2.2. The intervening
[v5.2.3 release](https://github.com/godbus/dbus/releases/tag/v5.2.3) fixes decoder
allocation from untrusted lengths and a read-error panic, alongside reflection,
CI and optional transport changes. v5.2.4 fixes default system-bus error
reporting across OSes. Ardents still supplies its fixed original transport and
does not select TCP discovery or any optional new transport. The
[module declaration](https://raw.githubusercontent.com/godbus/dbus/v5.2.4/go.mod)
retains Go1.20 and x/sys v0.27.0 minimums, compatible with the already selected
Go1.27.3/x/sys v0.48.0. The authenticated tag is commit
`4e46d5eb6d1926b98ce405d4909cf3588698ace5`, module sum
`h1:F2gUCy++NMIxGmo9J+z5le/+ZC8W1OgeR51P4i9ZB/U=` and go.mod sum
`h1:3AAv2+hPq5rdnr5txxxRwiGjPXamgoIHgz9FPBfOp3c=`. The BSD-2-Clause license and volunteer support limitations
remain. Fresh source/binary scans, exact-source native/race and existing Endpoint
mechanism regression are required; selecting a maintained version is not PASS.

Source preflight additionally invokes the existing Ubuntu `/usr/bin/getent`
mechanism with only `passwd ardents-source` and `group ardents-source`. The
original root-controlled binary and local NSS configuration are retained and
reobserved; files/systemd are the only admitted NSS modules. Only exit2 proves
absence for these bounded queries; output supplies no authority. Each helper
has a three-second original-caller deadline and actual Run/join under its
creating locked OS thread with parent-death SIGKILL. Ubuntu's signed libc/NSS
packages remain a native stand dependency, not a new Go module or identity
service. [Ubuntu's release policy](https://ubuntu.com/about/release-cycle),
accessed 2026-10-21, retains 24.04 LTS standard security maintenance through
May2029. Actual package versions/security updates must be recorded with each
native stand; release support alone does not prove patch currency. The getent/libc mechanism
retains its GNU LGPL-2.1-or-later license.

### Native Forwarding principal verification tool

Reviewed 2026-10-29 for two isolated component verification profiles. Ubuntu's
root-controlled `/usr/bin/setpriv` reduces the helper to the genuine stopped
Forwarding binding's numeric system UID/GID before the same process executes
its fixed ordinary Go test. It creates no account, installed invocation,
Startup permission or runtime Node role. The original private namespace,
supervisor and helper users must join through their existing owners.

The finite argv is `--reuid=<uid> --regid=<gid> --clear-groups
--inh-caps=-all --ambient-caps=-all --bounding-set=-all --no-new-privs --`,
followed only by the pinned Python interpreter/helper and selected test artifact.
The [upstream implementation](https://raw.githubusercontent.com/util-linux/util-linux/v2.39.3/sys-utils/setpriv.c)
sets real/effective/saved IDs, clears supplementary groups and applies the
requested capability and no-new-privileges changes before exec. The independent
child verifies all three IDs, no groups, all five capability sets zero,
`NoNewPrivs=1`, its original mount namespace and the exact artifact before Go exec.
Those measured conditions are mandatory; successful helper exit alone is not
principal or installed-process evidence. Name-based group initialization,
environment reset, PAM/login, LSM/securebits selection and arbitrary executables
are outside this use.

The observed tool is util-linux `2.39.3-9ubuntu6.5`, root0755 without set-id,
SHA256 `96b083b79c32fd2f0c29657e88e20c7495839349fc64ad5d0503f32d26bf8733`.
Its ELF closure is `libcap-ng.so.0`, libc and the original loader, not libmount
or libblkid. Observed libcap-ng is `0.8.4-2build2`; libc remains the separately
registered `2.39-0ubuntu8.7`. Preserve actual library/file hashes, package owners,
copyrights, package-integrity checks and private native configuration with each
receipt. Setpriv is GPL-2.0-or-later; the installed libcap-ng library copyright
declares LGPL-2.1-or-later. These are existing OS tools, not distributed Go
runtime additions. Ubuntu distribution maintenance does not imply this patch
contains every security fix.

| Primary finding, accessed 2026-10-29 | Exact bounded applicability |
|---|---|
| [USN-8091-1](https://ubuntu.com/security/notices/USN-8091-1) | Installed `.6.5` meets Noble's listed fix. The selected tool is setpriv, not the affected su/pty path |
| [USN-8702-1](https://raw.githubusercontent.com/canonical/ubuntu-security-notices/main/osv/usn/USN-8702-1.json), CVE-2026-13595 and -53615 | Installed `.6.5` predates `.6.6`; no blanket patched claim. Neither setpriv nor the fixed bind/remount recipe probes partition tables or crafted block images |
| Same notice, CVE-2026-27456 | No loop device setup or block-image input is selected |
| Same notice, CVE-2026-3184 | No login `-h` input is selected; the notice identifies the affected newer Ubuntu release separately |
| Same notice, CVE-2026-53612 and -53613 | Root-only private bind/remount uses fixed original root-controlled paths, without ownership/mode hooks or an unprivileged source/ancestor writer |
| Same notice, CVE-2026-53614 | No restricted SUID mount invocation or unprivileged mount environment is admitted |
| [GHSA-m25x-3hj9-m26f](https://github.com/util-linux/util-linux/security/advisories/GHSA-m25x-3hj9-m26f) | No external mount helper, X-mount idmap or ownership post-hook is selected; helper failure still stops the profile |
| [GHSA-rh77-686x-2f2m](https://github.com/util-linux/util-linux/security/advisories/GHSA-rh77-686x-2f2m) | No restricted-user fstab route or X-mount ownership hook; private source/ancestors remain original and root-controlled |

The [Ubuntu libcap-ng query](https://ubuntu.com/security/cves?package=libcap-ng)
returned no matching CVE at access; that is not proof of absence or continued
support. Existing libc/interpreter/manager dispositions remain independently
required. Renew this exact-use assessment on changed sources, flags, inputs,
privileges, package/library bytes or advisories. The Product Owner and Codex own
renewal; unsupported or applicable unresolved findings block changed use.
This registration supplies no full-host, installed, independent-security or
anonymity qualification.

## Go 1.27.5 and HTTP dependency renewal

The [Go 1.27.5 release of 2026-12-08](https://go.dev/doc/devel/release#go1.27.5)
and [x/net v0.64.0](https://proxy.golang.org/golang.org/x/net/@v/v0.64.0.info)
supersede the November pins. The source scan (`govulncheck ./...`) found
GO-2026-7052 and GO-2026-7051 in both the Go standard library and x/net.
It also reported GO-2026-7049, GO-2026-7039, GO-2026-7038 and GO-2026-7037
in the standard library. The original [Quality run](https://github.com/dianabuilds/ardents-network/actions/runs/48719069178)
retains the affected versions and call paths.

Verified on 2026-12-11 against the [official download inventory](https://go.dev/dl/?mode=json&include=all)
and [official Bookworm image](https://hub.docker.com/_/golang).
The Linux/amd64 SDK archive has SHA-256
`174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91`.
The Bookworm OCI index digest is
`sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f`.
Its Linux/amd64 manifest digest is
`sha256:98a349c745bacbe5a9d82c4bdf1547eae9ce476a7e40a950b9b3fde86dc958f4`
and its docker-library/golang revision is `6a281cfd65917e30ce60ab1398cf98e1e661c124`.
Comparison with the previous SDK found identical source for the Linux
os.File, internal/poll, internal/abi and internal/runtime/cgroup implementation
used by native observers. The Windows internal/poll implementation changed.
Rebuild tools and binaries and repeat the applicable native and portable checks.

The upstream x/net tag resolves to `65c284c7f939c05cc59a39ffb1ce2d420c74c273`.
Its [module file](https://proxy.golang.org/golang.org/x/net/@v/v0.64.0.mod)
requires [x/crypto v0.60.0](https://proxy.golang.org/golang.org/x/crypto/@v/v0.60.0.info),
revision `988db5b9fb6ef97414c924ef49936378bcf0ca9c`. The root already selects
the required x/sys v0.50.0, x/term v0.48.0 and x/text v0.44.0.
The Go checksum database authenticates both module downloads as recorded in
`go.sum`. Both BSD licenses and the x/crypto Argon2 implementation match the
previous selections byte for byte. The Go project's support and vulnerability
reporting policies apply. Existing signed artifacts retain their original
compiler and dependency evidence. On macOS/arm64 with the selected SDK,
`go mod verify` passed, and govulncheck v1.8.0 found no vulnerabilities
with either `govulncheck ./...` or `govulncheck -test ./...`.

The [Go TLS change](https://go.googlesource.com/go/+/9d5807a09a78d0e3f106055885b77e65f80f7af4)
puts P-384 in the default first ClientHello. The upstream quic-go v0.66.0
HelloRetryRequest fixture has a P-384-only server and asserts a second
ClientHello. Its dedicated test process uses `tlsdemote256ecc=0` to
supply the initial key shares expected by that fixture, following Go's own
BoGo retry test. The remainder of the upstream test inventory runs with
the ordinary SDK settings. Review this fixture selection on upstream renewal.

## Go standard-library security renewal

Reviewed 2026-11-12 after the normal vulnerability gate reported
[GO-2026-6859](https://pkg.go.dev/vuln/GO-2026-6859) in the selected Go1.27.3
standard library. Select **Go1.27.4**, released 2026-11-10, rather than waive the
finding. This supersedes the compiler and container patch selections below;
no runtime module, protocol, permission, resource bound or platform is added.

Primary sources accessed 2026-11-12: the [official release history](https://go.dev/doc/devel/release#go1.27.4),
[download inventory](https://go.dev/dl/?mode=json),
[security policy](https://go.dev/security/policy),
[release support policy](https://go.dev/doc/devel/release#policy),
[BSD license](https://github.com/golang/go/blob/go1.27.4/LICENSE),
and [official container index](https://registry-1.docker.io/v2/library/golang/manifests/1.27.4-bookworm).
The release includes security fixes in cgo, the go command, compiler, linker and
net/http, as well as other compiler/runtime/TLS fixes. The existing Go1.27 branch
remains within upstream's two-current-major support policy; the Product Owner
and Codex retain responsibility for subsequent advisories and patch renewal.
The inherited BSD license and upstream private reporting/fix path remain.
No passing scanner is a continuing-support or independent-security claim.

The official Linux-amd64 SDK archive SHA256 is
`7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840`.
The official `golang:1.27.4-bookworm` OCI index digest is
`sha256:4fa7c968ba93f1635670522dbb01a2c78150443e1385746924566079f36570ea`;
its Linux-amd64 manifest is
`sha256:fb7cceb528b47141eccd9b60bf3cbd27d5ef5f8cf5b7d338bec866da495b50dc`.
The index binds the Bookworm Dockerfile to docker-library/golang commit
`6aa5c5f09346fb65fdefa941a23eb3cb25ba7b1a`. Image contents and installed OS packages
still require their applicable integrity/support review; a new digest alone
supplies no full image or installed qualification.

Update the root module, CI, exact tool-build checks, public build recipes,
active profile prerequisites and diagnostic image together. Rebuild tools only
through explicit `make tools-install`; normal gates retain `GOTOOLCHAIN=local`
and install nothing. Tool source selections and reviewed overrides are unchanged.
Native observers still require an exact compiler check and derive actual
os.File/poll offsets from that compiler; review the selected SDK's ABI, file and
cgroup sources before renewing those controls. Compiler changes invalidate
applicable executable receipts: repeat affected native/race and normal gates.
Earlier source/compiler/artifact receipts and failures remain historical evidence,
not qualification of the rebuilt candidate or permission to replay a whole
installed campaign without a corresponding requirement.

## Go X.509 security renewal

Reviewed 2026-10-21 after the normal vulnerability gate reported
[GO-2026-6809](https://pkg.go.dev/vuln/GO-2026-6809) / CVE-2026-111943 in
Go 1.27.2. Select the fixing **Go 1.27.3** patch before integration. This
supersedes the compiler/container patch below; earlier receipts retain their
actual compiler and do not qualify rebuilt artifacts. No new runtime module,
protocol, trust authority or native platform policy is selected.

Primary evidence accessed 2026-10-21: [Go release history](https://go.dev/doc/devel/release#go1.27.3),
[reviewed Go advisory](https://github.com/golang/vulndb/blob/master/data/osv/GO-2026-6809.json),
and the [upstream patch comparison](https://github.com/golang/go/compare/go1.27.2...go1.27.3).
The four-file patch changes VERSION and crypto/x509's Go, Windows and Darwin
verification paths to refuse chains containing distrusted SPKI hashes. The
advisory fixes 1.27 at 1.27.3 and the preceding supported branch at 1.26.10.
The current TLS caller closure reaches Certificate.Verify; private fixture CAs
or leaf pins alone do not establish whole-build non-applicability. Use the
maintained fix rather than suppressing or reclassifying the scanner result.
The Go 1.27 branch retains its existing BSD license, security reporting/fix path
and two-most-recent-major-branches support policy.

The official 1.27.3 Bookworm image index is
`sha256:21ade014faf952365b9ecbd8dbdb87176fbacb82fac9fb132d9f2a7b8cc3f132`;
its Linux amd64 manifest is
`sha256:fea12ba16096adec0f699ce1c4da2154d320450e56c1f63671f95d2a3551c77b`.
The [official image inventory](https://github.com/docker-library/official-images/blob/master/library/golang)
binds its Bookworm Dockerfile to docker-library/golang commit
`41d9b4da70324ae7b6461ac2cc401b06719ff57d`. CI, profile prerequisites and the
diagnostic build follow this patch. Bootstrap/rebuild tools only through
explicit `make tools-install GOTOOLCHAIN=go1.27.3`; normal checks keep local
toolchain selection and install nothing. Existing analyzer sources and reviewed
dependency overrides remain unchanged, with their build compiler renewed.
Fresh source/artifact scans, normal gates and applicable native/race checks
must qualify each changed candidate. Earlier failed attempts remain evidence;
patch selection alone is not acceptance or renewed installed qualification.

## Go and HTTP security renewal

Reviewed 2026-10-09 after the fresh repository vulnerability gate found the
2026-10-08 advisories in Go 1.27.1 and x/net v0.59.0. Select the fixing Go
1.27.2 patch and x/net v0.60.0 before further integration. This supersedes the
current compiler/container pins below, while historical receipts retain their
actual compiler. It changes no domain authority, native platform admission,
Carrier set or persisted grammar. The earlier Installation process-cut receipts
are evidence of their original artifacts; renewed artifacts require fresh gates
and native evidence before candidate acceptance.

Primary sources accessed 2026-10-09: [Go release history](https://go.dev/doc/devel/release#go1.27.0),
[Go security policy](https://go.dev/doc/security/policy),
[x/net source](https://go.googlesource.com/net/+/refs/tags/v0.60.0),
and the reviewed Go database records
[GO-2026-6617](https://pkg.go.dev/vuln/GO-2026-6617),
[GO-2026-6613](https://pkg.go.dev/vuln/GO-2026-6613),
[GO-2026-6612](https://pkg.go.dev/vuln/GO-2026-6612),
[GO-2026-6611](https://pkg.go.dev/vuln/GO-2026-6611),
[GO-2026-6610](https://pkg.go.dev/vuln/GO-2026-6610),
[GO-2026-6608](https://pkg.go.dev/vuln/GO-2026-6608),
[GO-2026-6607](https://pkg.go.dev/vuln/GO-2026-6607),
[GO-2026-6605](https://pkg.go.dev/vuln/GO-2026-6605),
[GO-2026-6604](https://pkg.go.dev/vuln/GO-2026-6604), and
[GO-2026-6603](https://pkg.go.dev/vuln/GO-2026-6603).
Their affected ranges name Go 1.27.2 and, where applicable, x/net v0.60.0 as
fixing versions. These findings are fixed by version selection rather than
waived on severity or conservative call-graph traces. Other imported-package,
module-only and build/tool findings still require their own current assessment.

Go's supported 1.27 branch retains its BSD license and security fix path;
upstream supports the two most recent major branches. x/net retains its
Go-authors BSD license and the same Go security reporting/fix path. Existing
HTTP/TLS consumers keep ownership; engineering owns compiler and tool renewal.
The x/net fixing tag is
commit `18ece0ce30bc35fa81fe72028bf309bb3ff3f4a5`, with module sum
`h1:79p50tfZlm0J9YfoDsSi639qSXNGVwEzOPLCxM2FsYU=` and go.mod sum
`h1:2DA/G1UfVbCpQPeWTmMPGY7Cs2PkBkwu743bVX5PIVg=`. Its Go 1.26 minimum and
x/crypto v0.57.0, x/sys v0.48.0, x/term v0.46.0 and x/text v0.42.0 requirements
match the existing graph; no new runtime module or HTTP protocol is selected.
Public module downloads retain proxy and sum.golang.org authentication.

The official Go 1.27.2 Bookworm image index is
`sha256:5cf287a799e6b94384bad13d16b14904c531f51ba65792237e122ce42b392f61`;
its Linux amd64 manifest is
`sha256:55395706e9703db746cc507abfc4eb2aea75918f8a8024e4848e2cb81004f5ad`,
from docker-library/golang commit
`8380885ec449224702b989d8792d2e1470a46e89`. Exact compiler, OS packages,
module/cache integrity and artifact scans remain build evidence. CI, registered
profile prerequisites, diagnostics image and tool-build guards follow this
patch. Install/rebuild quality and diagnostic parser tools only through explicit
`make tools-install`; its `GOTOOLCHAIN=go1.27.2` bootstrap uses the authenticated
Go toolchain mechanism. Normal checks keep `GOTOOLCHAIN=local` and install nothing.
The renewed candidate must reproduce support/closure review, source and binary
scans, full regression and applicable native startup/recovery; selection alone
does not make those checks pass. The failed fresh gate remains retained.


### Staticcheck compiler-format compatibility candidate

Reviewed 2026-10-09 after the Go 1.27.2 full gate reproduced
[upstream issue 1832](https://github.com/dominikh/go-tools/issues/1832).
Rebuilding Staticcheck 2026.2.1 with the new compiler does not update its
x/tools decoder, which accepts export versions only through 4; Go 1.27.2 emits
version 5. The required check remains enabled and its failure is retained.

Select a bounded development-tool compatibility candidate from
[upstream PR 1834](https://github.com/dominikh/go-tools/pull/1834), accessed
2026-10-09: `github.com/stefanb/go-tools` revision
`a0a7f6a7b6af6eaa66e22ff3a5f78725e27decf2`, authenticated module version
`v0.7.0-0.dev.0.20261008215554-a0a7f6a7b6af`, sum
`h1:3rKlGcVFB2S4ULUqeV8rT12r7zFyZiWuuN8QTDTXOsg=` and go.mod sum
`h1:xG1Q4n+mg3bKZrO6RWFA9jFlkqplflmDRHGeuexiLDs=`. This is an open
upstream proposal, not a released or upstream-accepted Staticcheck version.
The ten-file delta from v0.8.1 includes the already upstream nilness fixes and
their regression inputs, devel version metadata, CI, x/tools v0.51.0,
x/mod v0.41.0, x/sync v0.23.0 and the explicit local call classification that
replaces removed internal linknames. The decoder supports version 5. The
remaining source and BSD license are unchanged; source comparison and actual
analyzer tests, scans and both-platform gates must qualify this candidate.

Engineering owns this temporary downstream tool build and its replacement.
Build it only through explicit `make tools-install`, with its generated build
module and all caches outside the repository. The product module is unchanged.
The normal guard requires the exact replacement module/version/sum, x/tools
version and fixing compiler; a released v0.8.1 binary cannot satisfy that guard.
Retain actual build metadata, source checksums, behavior and vulnerability
receipts. Replace the candidate with an authenticated upstream fixing release
once reviewed; if this source cannot be maintained or qualified, it remains an
unfinished gate prerequisite. No analyzer disablement, older vulnerable compiler,
severity waiver or claimed independent validation is selected.

### Errcheck compiler-format compatibility build

Reviewed 2026-10-09 after the rebuilt diagnostic image's version-only doctor
passed but its actual errcheck invocation refused even an imported `fmt` package.
The selected upstream v1.20.0 and current upstream main still select x/tools
v0.44.0, whose export decoder supports only versions through 4. The fixing
compiler emits version 5; preserve that failed operational receipt.

Keep the unchanged MIT-licensed [errcheck v1.20.0 source](https://github.com/kisielk/errcheck/tree/v1.20.0),
module sum `h1:9rwHBNKzd4wkDWcROy3DvFGNqEPlkxBg305rvk7HabI=` and go.mod sum
`h1:O+f80MKNwX8Oor2jwgpeQ9An7uJm+hRSgT+h22knRJU=`. Build its diagnostic
command in a separate external module selecting the already reviewed x/tools
v0.51.0, with its x/mod v0.41.0 and x/sync v0.23.0 graph. This changes tool
dependencies, not errcheck source, its error-checking policy or product go.mod.
It is an engineering-owned compatibility build, not an upstream errcheck release.
Only explicit `make tools-install DIAGNOSTIC_TOOLS=1` installs it. The same
closed analyzer builder installs Staticcheck and errcheck; callers choose one
of those exact reviewed definitions, never an arbitrary module or command.

Require exact source/compiler/dependency metadata, upstream behavior tests,
actual positive and refusal invocations, current vulnerability review and the
real rebuilt image/doctor before acceptance. Diagnostic-tool guard must reject
the earlier v0.44.0 build. Replace the override with a reviewed upstream fixing
release when available; do not disable the analyzer or downgrade the compiler.

The unchanged upstream test suite also fails under Go 1.27.2: one failure-message
format uses `%q` for integer exit status, and the analyzer matrix requests the
removed `gotypesalias=0` setting. Preserve that failure. An independently compared
external source copy changes only that message to `%v` and runs all existing
analyzer fixtures with the selected compiler's default alias implementation;
production source and assertions remain unchanged. Its full race suite and
module verification pass. This is adapted upstream test evidence, not a pass of
the unchanged suite or qualification of the unavailable legacy alias mode.
Actual CLI controls separately accept checked errors and detect an unchecked
error, blank error assignment and unchecked type assertion. The rebuilt image's
eight Go tool binaries have current no-finding scan receipts; source integrity,
continued maintenance and the temporary override's removal remain separate
obligations. See [Go's GODEBUG history](https://go.dev/doc/godebug#go-127).

## Installation retained system-manager connection

Reviewed 2026-10-08 for the native Installation owner. Select
`github.com/godbus/dbus/v5` v5.2.2 (BSD-2-Clause) as the private D-Bus client
mechanism for an original Endpoint unit reference. Short-lived `busctl` clients
cannot retain that reference across fixed-file replacement: an inactive unit
can be collected and its new file loaded before the explicit daemon reload.
This library implements the already selected system-bus mechanism; it selects
no new manager profile, authority, runtime, or public protocol.
The same pinned client serves fresh read-only Startup observations of the fixed
Endpoint and activation objects. Each call owns a new bounded connection and
pins the unique manager before and after the six fixed interface reads; it neither retains
accepting facts nor reconnects. A separate closed property-reply admission
checks every nested length and duplicate key before decoding. The unit-reference
client keeps its preceding scalar-only vocabulary. Property projection consumes
decoded original variants directly: the client's map Store conversion recreates
variants from reflected values and can change an ExecStartEx struct signature.
Native comparison with independent busctl facts is the compatibility oracle.
An original bus request interrupted by its own canceled context can receive
either the native socket's closed error or godbus's exact `dbus.ErrClosed`
sentinel. The private adapter retains that original context cause for either
form only when its own interruption is recorded. A live or foreign close,
same-text substitute, EOF, protocol error, joined independent failure and actual
Close failure remain failures; this never supplies a successful manager fact.
The v5.2.2 message decoder reads final header padding outside its internal
panic-to-error boundary. Closing between header decoding and padding therefore
panics if the transport refuses every remaining read. The private transport
allows only the remainder of its already fully validated bounded frame to drain
from memory after physical Close; it never reads another frame or borrows the
closed descriptor. Original cancellation and final owner checks still refuse
the observation. A causal native Unix transport test covers the exact header
padding boundary alongside joined read/write and malformed-frame controls;
a separate source-matched upstream decoder reproduction confirms the panic.

Primary evidence, accessed 2026-10-08: [upstream release](https://github.com/godbus/dbus/releases/tag/v5.2.2),
[security policy](https://github.com/godbus/dbus/blob/master/SECURITY.md),
[license](https://github.com/godbus/dbus/blob/v5.2.2/LICENSE), and
[source](https://github.com/godbus/dbus/tree/v5.2.2). Upstream supports security
fixes only in its latest release; the module proxy's `latest` query returned
v5.2.2. Maintenance and private reporting are on a volunteer best-effort basis,
with no separate support term for older patches. Recheck the latest supported
release and advisories at integration and replace an unsupported client.

The downloaded tag identifies commit
`a8ac15ba63645f02ffd57f4b443203279ab40b30`, module sum
`h1:TUR3TgtSVDmjiXOgAAyaZbYmIeP3DPkld3jgKGV8mXQ=`, and go.mod sum
`h1:3AAv2+hPq5rdnr5txxxRwiGjPXamgoIHgz9FPBfOp3c=`. Its Go 1.20 minimum fits
the selected toolchain. Its module graph requires x/sys v0.27.0; Ardents keeps
its existing reviewed v0.48.0. External Linux/Windows amd64 candidate probes
with Go 1.27.1 found no known vulnerability in their scanned package closure.
These probes are dependency-review evidence, not product binary or integration
acceptance; the complete owning artifact and repository gates remain required.

Owner: `internal/host/systemd`, through one private fixed-address connection
and the original manager's unique bus identity. No shared singleton, environment
address discovery, cookie authentication, reconnect, exported object, or Unix
FD negotiation is selected. Root privileges permit the fixed RefUnit/UnrefUnit
operation; no credential, permission, plan or artifact bytes enter this client.
Endpoint launch retains generation and protection checks, Release proofs,
original caller and process quiescence. A unit reference grants no start or readiness.

Source review shows that client Close interrupts the connection but exposes no
reader join. The owning implementation must therefore bound authentication and
messages, own and join original transport I/O and cancellation, retain uncertain
reference acquisition through cleanup, and reject manager replacement and late
results. Closing a context alone is not accepted physical completion.

The pinned decoder allocates string and array storage from their inner declared
length before it has verified the remaining message bytes. Bounding only the
outer message is insufficient. The selected transport validates the complete
finite frame before exposing any bytes to that decoder: exact scalar header
variants, bounded scalar lengths within their original envelope, only empty or
single-string bodies, and no nested values or method calls. Native negative
controls include a small frame with a maximum inner string length, an array
variant and a declared oversized outer body. This is a scoped mitigation for
the selected private connection, not a claim that the upstream decoder is safe
for arbitrary peer messages or that vulnerability scanning proves it safe.

Alternatives: retaining a Python helper would introduce another product runtime;
a private D-Bus implementation would add protocol maintenance; accepting an
unexpected candidate configuration would change phase admission. The selected
client is confined behind systemd's native lifetime Interface. Removing it
requires replacing that physical mechanism and rechecking its lifecycle tests,
not changing Installation's journal, Release, or manager-profile contract.

## Successor finite inspection OpenTelemetry selection

Reviewed 2026-10-02 for issue 478. Select OpenTelemetry Go v1.47.0 API,
trace/metric APIs, SDK and SDK metric plus official OTLP HTTP trace/metric
exporters (Apache-2.0). Owner: `internal/diagnostics/telemetry`, used by command composition; Admission's ledger
imports only its public issuerprofile contract and the standard library.
Need: actual vendor-neutral traces and metrics with
one explicitly selected local Collector. No logs SDK, auto-instrumentation,
global propagation or remote export is selected. Resource attributes are fixed;
no host/environment resource detection. Instrument values have finite outcome
categories; permission/participant bytes never reach exporters.

Primary evidence, accessed 2026-10-02:
[v1.47.0 release](https://github.com/open-telemetry/opentelemetry-go/releases/tag/v1.47.0)
and [upstream security policy](https://github.com/open-telemetry/opentelemetry-go/security/policy),
plus [official Go exporters](https://opentelemetry.io/docs/languages/go/exporters/).
Upstream supports only its latest minor version. v1.47.0 adds a maintained
HTTP response-size option, fixes metric aggregation precision and a periodic
reader race, and retains the Go 1.25 minimum compatible with this toolchain.
No periodic reader is selected. Exact module checksums, source use, full transitive
closure and vulnerability checks remain required before candidate acceptance.

Alternative: a private telemetry encoding would create protocol maintenance;
backend-specific instrumentation would couple the product to storage. Selected
official SDK/exporters avoid both. Removal: the telemetry package owns the OTel SDK and exporter imports. It can
replace the exporter without changing permission verification.
Export must be bounded and explicitly loopback-local; failure must not change
inspection outcome. No network/privacy qualification follows from selection.

Selected module inventory (Go module sums are pinned in go.sum):

| Module | Version | Use |
|---|---|---|
| `go.opentelemetry.io/otel` | v1.47.0 | Attribute API and API foundation |
| `go.opentelemetry.io/otel/metric` | v1.47.0 | Counter and histogram API |
| `go.opentelemetry.io/otel/trace` | v1.47.0 | Trace timestamps for validated, completed observations (direct API import) |
| `go.opentelemetry.io/otel/log` | v1.47.0 | API foundation closure; no log SDK or log exporter selected |
| `go.opentelemetry.io/otel/sdk` | v1.47.0 | Explicit resource and trace provider |
| `go.opentelemetry.io/otel/sdk/metric` | v1.47.0 | Manual metric collection |
| `go.opentelemetry.io/otel/exporters/otlp/otlptrace` | v1.47.0 | Trace export foundation |
| `go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp` | v1.47.0 | Bounded HTTP trace export |
| `go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp` | v1.47.0 | Bounded HTTP metric export |
| `go.opentelemetry.io/proto/otlp` | v1.11.1 | OTLP schema and test packet decoding |
| `go.opentelemetry.io/auto/sdk` | v1.2.1 | API transitive closure; no instrumentation selected |
| `github.com/cenkalti/backoff/v5` | v5.0.3 | Exporter retry implementation; retry disabled |
| `github.com/cespare/xxhash/v2` | v2.3.0 | SDK attribute grouping |
| `github.com/go-logr/logr` | v1.4.4 | OTel diagnostic closure |
| `github.com/go-logr/stdr` | v1.2.2 | OTel diagnostic adapter closure |
| `github.com/google/uuid` | v1.6.0 | Resource SDK closure |
| `github.com/grpc-ecosystem/grpc-gateway/v2` | v2.31.0 | Generated OTLP schema closure |
| `google.golang.org/genproto/googleapis/rpc` | v0.0.0-20260928230214-8a89bd6388cc | Generated RPC messages |
| `google.golang.org/grpc` | v1.84.0 | Generated OTLP service closure; no gRPC transport selected |

This inventory does not replace source, license and advisory acceptance. The
HTTP exporters' generated schema includes gRPC dependencies even though this
command uses HTTP only; removing them requires changing the selected exporter,
not pretending the transitive dependency is absent.

The initial closure scan found package advisory GO-2026-6443 in gRPC 1.83.1.
Select the fixing 1.83.2 patch before acceptance rather than waive the finding:
[Go advisory](https://pkg.go.dev/vuln/GO-2026-6443) and
[upstream release](https://github.com/grpc/grpc-go/releases/tag/v1.83.2), accessed
2026-10-02. The module-only x/crypto OpenPGP finding GO-2026-5932 remains subject
to the existing scoped non-applicability record; it is not introduced by OTel.

Reassessment on 2026-10-03: the current Go advisory still reports gRPC v1.84.0
under GO-2026-6443. Do not infer clearance from the earlier patch selection.
`govulncheck -show verbose ./...` finds no reachable affected symbol; binary
scans of canonical Windows/Linux amd64 `ardents-next` do retain
`transport.http2Server.HandleStreams` and exit 3. Those failed scans are retained.
The [advisory](https://pkg.go.dev/vuln/GO-2026-6443), accessed 2026-10-03, requires
xDS server routing. The selected command has only outgoing OTLP HTTP exporters;
`go list -deps -test ./cmd/ardents-next` under Windows/Linux amd64, each with
CGO_ENABLED=0/1, includes neither gRPC xDS nor OpenPGP. No maintained first-party
source imports gRPC or constructs a gRPC server. The exact command import gate
and real HTTP exporter tests constrain this use. This is scoped non-applicability
for those four command closures, not a clean artifact scan or a general gRPC
safety claim. Reassess on an exporter, import, target, toolchain or module change.
`go mod verify` passed; the selected `internal/transport/http2_server.go` also
contains an early missing-authority rejection (SHA256
`6ff2da17e276ba22a782dffe467ec32b664895d12faccfbb5fc1ec40d59dcf6c`).
Reproduce with the closure command above, canonical `go build -trimpath
-buildvcs=false`, and `govulncheck -mode=binary -show verbose` on each artifact;
keep complete logs and artifact/source hashes outside Git.

Reassessment on 2026-10-09 preserves those earlier failed binary receipts.
The current [GO-2026-6443 record](https://pkg.go.dev/vuln/GO-2026-6443), modified
2026-10-06, closes its 1.84 development interval at
`1.84.0-dev.0.20260825144003-d5a41119e0e3`; selected release v1.84.0 is outside
every current affected interval. The new canonical Go1.27.2 participant and
tagged startup binaries still retain `http2Server.HandleStreams`, but current
verbose binary scans report no affected symbols or imported packages. Their
module-only OpenPGP finding remains separate: complete Linux/amd64
`text_worker_installed` (now `document_worker_installed`) dependency/test
closures with CGO off/on have no OpenPGP
or gRPC xDS imports and no package/dependency errors. Normal-tag Windows/Linux
closures were separately rechecked. This establishes scoped advisory
applicability for those exact artifacts and closures, not general dependency
safety or installed qualification; changed source, tags, compiler, versions or
advisory ranges require renewed assessment.

Updated closure releases were inspected on 2026-10-02:
[OTLP schema v1.11.1](https://github.com/open-telemetry/opentelemetry-proto-go/releases/tag/v1.11.1),
[gRPC v1.84.0](https://github.com/grpc/grpc-go/releases/tag/v1.84.0),
[gateway v2.31.0](https://github.com/grpc-ecosystem/grpc-gateway/releases/tag/v2.31.0).
Downloaded immutable module source licenses identify OTel, auto/sdk, generated
Google messages, gRPC and stdr as Apache-2.0; backoff and xxhash as MIT; UUID and
grpc-gateway as BSD-3-Clause. Module integrity is checked with `go mod verify`;
version and source sums belong to go.mod/go.sum. Quiet stable stdr, UUID and
xxhash versions remain the latest available versions in `go list -m -u`; this
does not assert a separately guaranteed support term. The composition owner
rechecks upstream fixes and advisories at integration and replaces the exporter
if this closure becomes unmaintained. None of these modules receives permission
bytes, authority material or user-selected file paths through instrumentation.

Every runtime dependency must be entered here before it is added to `go.mod`.
The entry must name the need, owner, exact module, reviewed version, license,
maintenance and security evidence, alternatives considered, and removal plan.
Existing entries are subject to the same continuing review as new selections.

## Review decisions and evidence reuse

Keep three decisions distinct. **Investigation** permits a bounded research
probe with declared inputs, privileges and external evidence; it grants no
maintained runtime use. **Design selection** fixes the exact component, use,
configuration and replacement path after source/support/advisory review and
architecture-sensitive checks. It is sufficient to specify implementation
tasks. **Candidate admission** additionally requires the actual changed source,
build/test closure, artifacts and relevant integration evidence. A selected
library is not an already qualified implementation. These are review terms,
not runtime identities or an additional issue-status system.

The design assistant owns the selection record; the implementing change owns
its exact closure and candidate checks. The Product Owner and Codex are the
available reviewers. Independent review is a separate claim-specific release
gate, never an assumed member of this workflow.

Reuse a previous source, license, support or non-applicability assessment only
when its source identity, supported branch, use, targets, privileges and stated
invalidation conditions still match. Link that evidence and inspect changes;
do not repeat a historical research campaign just because its identifier is
in this register. Recheck advisories for each integration or qualification
candidate and reassess changed facts. A document-only change that cannot alter
the build, behavior, dependency closure or an acceptance decision needs document
validation, not an unrelated execution campaign.

Evidence must be readable and reproducible. Record the exact command, outcome,
source/build identity, tool/database identity and scope. A missing temporary
capture cannot support a new admission by its former filename alone; recover
it from the declared evidence store or reproduce it. A policy review does not
start an automation or promise continuous staffed monitoring.

## Maintenance and vulnerability acceptance

[NET-30](../product/functional-map.md#common-protection-requirement) requires
maintained dependencies and no known exploitable vulnerability in admitted use.
This covers direct and transitive dependencies, the Go toolchain and standard
library, and build, release, CI and test tools. Selected native libraries,
operating-system packages and container inputs belong in the relevant build or
environment inventory with the same review. A test-only dependency has a
different exposure and authority boundary; absence from product binaries does
not exempt the environment that executes it.

### Evidence for continued support

Each selection or renewal records dated primary evidence from upstream for
the project and the exact chosen release or supported branch: maintenance
status, security reporting and fix delivery, applicable end-of-support policy,
compatibility with our toolchain and targets, and material unresolved security
findings. A maintained project does not automatically support every old version.
A quiet stable library is not automatically abandoned; popularity, recent
commits or the absence of a security-policy file alone do not settle the review.
The selected version need not be the newest when its branch remains supported
and the relevant fixes are available in that version. Inspect newer patches
on that branch before selecting a new candidate; explain retention of an older
patch when the changes can affect the admitted use. An upstream project or
major branch being supported does not mean every superseded patch receives
separate fixes.

Record exact source identity and integrity checks, license, full dependency
closure, actual imports or executable inputs, privileges and exposed data,
the responsible Ardents owner, review date and update/removal path. Review
upstream and advisory evidence for the packages we use, including compiler and
build-time exposure that a runtime call graph cannot represent. A replacement
or supported fork requires the normal dependency and architecture review;
maintaining a private cryptographic fork is not an assumed team capability.

### Known vulnerabilities and applicability

Assess every known advisory or discovered security finding for the admitted
versions and uses, regardless of severity. Each finding must be either fixed
in the selected version or supported by a reviewed non-applicability argument:
the version is outside the affected range, the affected code is absent from
the applicable build/execution closure, or the exploit prerequisites are
enforceably impossible throughout the supported use being assessed.

For each non-applicability decision, record:

- advisory/finding ID, primary source and review date, exact component version,
  source/build identity and responsible owner;
- affected code and attack prerequisites, our import/call/input/privilege paths,
  and the specific boundary that prevents exploitation;
- all covered platforms, architecture, build tags, toolchain, configuration and
  runtime or build/test roles; any uncovered case remains unresolved;
- reproducible inspection and, where prevention depends on our behavior, a
  regression test of the enforcing boundary, with analysis limitations;
- invalidation conditions, including a dependency, import, feature, privilege,
  configuration, platform or advisory change.

A default-disabled feature, the lack of a public exploit, a low severity score,
an upstream issue marked closed or a clean scanner result is insufficient
evidence by itself. In particular, an attacker must not be able to enable or
reach a supposedly excluded path. Reachability analysis can miss dynamic
behavior; examine the affected mechanism and the scanner's limits.

An exploitable finding or unresolved applicability blocks integration and
release qualification of the affected use. A component without a credible
maintenance and security-fix path also fails admission, even if no advisory is
listed. Update, replace or remove the dependency and its affected functionality
through the responsible owner, then repeat the relevant qualification. A
non-applicability record is not permission to suppress or bypass a failing
repository check. Security response and owner-controlled adoption retain their
existing authority boundaries; this rule creates no remote shutdown power.

### Revalidation through delivery

Establish the dependency inventory and support evidence during the protection
workstream, and maintain them with ordinary changes. Before integration,
admission of a system-test candidate and release qualification, recheck the
exact closure against current advisory data and the applicable support
evidence. Record the scan time, database source/freshness, tool versions,
build configuration, inspected findings and evidence location. An unavailable
database or cache of unestablished freshness is not a passing fresh check.

A new advisory, loss of upstream support or change to a decision's assumptions
requires reassessment even when `go.mod` is unchanged. The responsible owner
tracks remediation through the existing issue ledger. Its priority reflects
exposure and impact; severity does not waive the acceptance condition. The
one-human-and-Codex team must be able to sustain this update and replacement
work; dependency selection cannot assume another maintenance or audit team.

The existing `make vuln` and `make check` provide the configured Go
reachability gate. The broader support, applicability, build/tool and artifact
reviews above are required evidence, not a claim that all are already automated
or complete. The successor
[dependency disposition map](privacy-anonymity-map.md#dependency-disposition-map)
covers retained pins, selected closed uses and their update/removal obligations.
Design selection does not replace actual candidate admission. [Testing policy](testing.md#dependency-security-evidence) owns how
their coverage is stated. Historical selection receipts and a successful scan
do not establish the absence of unknown vulnerabilities or future safety.

`govulncheck -json` is evidence input: inspect the complete findings and scanner
configuration, not only its exit code. A successful JSON-mode exit may include
findings. Source-with-tests, cross-target source inspection and binary scans
have different coverage; none substitutes for execution on a required platform.
Known imported-package or module-only findings still receive the scoped
applicability decision above. Preserve unsuccessful attempts and corrections.

## Selected successor design uses

ADR-0078/0081 and the current [Admission contract](../technical/private-admission.md)
select the closed token construction. CIRCL ordinary blindrsa uses only
SHA384PSSDeterministic at its exact registered holder/receiver/issuer owners;
opaque blinding State is never serialized and no other CIRCL scheme or private
cryptographic fork is admitted. Route capsule uses the selected standard-library
HPKE mechanism; it does not restore the removed OHTTP/Naming importer.

The current compiler is Go 1.27.5, with the x/net v0.64.0 closure and
exact compatibility tool builds specified above. Sigstore v1.11.0 and
go-containerregistry v0.22.1 replace their earlier selections. `go.mod` and
`go.sum` pin the full present closure; table entries below identify the same
versions, never an alternate build baseline. Changed artifacts need fresh
support, source/tool/binary scan and applicable native/profile evidence.
Version selection and a successful scanner exit do not grant integration or
qualification.

Go 1.26.8/1.27.1 inventories, removed Naming/OHTTP call paths and their dated
scan results are retained in the [earlier register](https://github.com/dianabuilds/ardents-network/blob/c58268d72f1eaeae173144e76d32d50986de2a77/docs/archive/development/dependencies-before-consolidation.md).
They cannot qualify today's compiler, imports, tools or artifacts. Current
scoped advisory evidence and all failed receipts remain with their exact source
identities above and at the unresolved finding boundary below.

## Current runtime dependencies

The module pins in this register describe the current root `go.mod`; they do
not themselves prove dependency admission or ongoing support. New use and any
version/import/configuration change retain the full acceptance rule above.
The removed OHTTP/Naming tree has no maintained accepting caller. OTel is a
separately reviewed finite command-composition use; it is not restored by that
historical dependency chain.

Candidate review 2026-11-23: the official Go module proxy identifies
`golang.org/x/net v0.62.0` at upstream commit
`3de643db506517b3e652a13cc0b56034cea6b8e6` and requires Go 1.26 or newer.
Its module file requires `x/crypto v0.58.0`, `x/sys v0.49.0`,
`x/term v0.47.0` and `x/text v0.43.0`; these are a single candidate closure,
not independent version choices. Upstream advisories GO-2026-6866 and
GO-2026-6860 identify v0.62.0 as the first release fixing both HTML findings.
Candidate integration remains subject to fresh dependency, vulnerability,
platform and test evidence; the prior v0.60.0 applicability receipt below
does not qualify the updated closure.
The subsequent Go advisory scan identified module-only GO-2026-5932 in
`x/crypto v0.58.0`. The official module proxy identifies the fixing
`x/crypto v0.59.0` tag at commit `6c966a7517bfc4fa0f268afb1fe663013ed932a5`;
its module requires `x/sys v0.50.0`, `x/term v0.48.0` and `x/text v0.44.0`.
The selected root module graph also contains `x/mod v0.42.0`,
`x/sync v0.25.0` and `x/tools v0.52.0`; independently installed quality tools
remain subject to their own pinned versions and admission rules.

On 2026-11-23 at 21:47:40 UTC+05:30, `govulncheck v1.8.0 -json -test ./...`
using Go 1.27.4 and `https://vuln.go.dev` reported no findings on macOS/arm64.
The database reported its last modification as 2026-11-11T02:51:11Z. The
scanned module-file SHA-256 values are `c547e67c324e0e90aa6cb3ebcc558bbbcecbc8730b92260d319c1f3f27c65b6c`
for `go.mod` and `02b78ed728f9e19b3e1c74a131d5e51e64187fef0fb15b5725a48b75395e8fd2`
for `go.sum`. This source-with-tests scan does not cover other build targets,
native execution, or delivered artifacts; it does not qualify a release.

Reviewed 2026-10-29 against the upstream Go advisory records
[GO-2026-6866](https://github.com/golang/vulndb/blob/master/data/osv/GO-2026-6866.json)
and [GO-2026-6860](https://github.com/golang/vulndb/blob/master/data/osv/GO-2026-6860.json).
Both affect `golang.org/x/net/html` before v0.62.0. The earlier v0.60.0 pin did
not contain those HTML fixes. Its then-admitted network/HTTP use had no
affected package: actual `go list -deps -test` closures for `./cmd/...`,
`./internal/...` and `./tests/...` exclude `x/net/html` and its children on
Windows/amd64 with CGO0/1 and Linux/amd64 with CGO0/1. Native Linux CGO1 also
checks the selected `network_signing_native` and `installation_native` tags.
The same inspection renews the OpenPGP package exclusion recorded below.
That earlier verbose source scan reported these three module findings and no affected
imported package or symbol. This is package-absence evidence for the exact
source/configurations, not a severity waiver or blanket safety claim. Retain
the package lists, source/tool identities and original advisory observations;
repeat final artifact scans before installed admission. A changed dependency,
import, tag, platform or advisory invalidates this disposition. Any new HTML
use requires the fixing release and normal dependency admission first.

| Module | Present pin | Owned use / admission boundary |
|---|---|---|
| `github.com/cloudflare/circl` | `v1.6.5` | BSD-3-Clause; exact reviewed blindrsa token mechanisms, separate holder/receiver/issuer owners |
| `github.com/godbus/dbus/v5` | `v5.2.4` | BSD-2-Clause; private original system-manager connection, reviewed above |
| `github.com/quic-go/quic-go` | `v0.66.0` | MIT; the Carrier QUIC adapter of ADR-0136, built from the dependency source `third_party/quic-go` with the retained reply-budget patch; reviewed above |
| `golang.org/x/crypto` | `v0.60.0` | BSD-3-Clause; selected support closure and purpose-scoped Custody Argon2 |
| `golang.org/x/sys` | `v0.50.0` | BSD-3-Clause; native platform observations, ACL/locking and atomic file mechanisms |
| `golang.org/x/term` | `v0.48.0` | BSD-3-Clause; separate interactive no-echo Custody adapter |
| `golang.org/x/net` | `v0.64.0` | BSD-3-Clause; reviewed network/HTTP support closure, fixing renewal and exact source identities above |
| `golang.org/x/text` | `v0.44.0` | BSD-3-Clause; transitive Go text support in the reviewed library graph; version required by the current x/net closure |

The former quic-go v0.63.0 pin and runtime adapters were removed under ADR-0122.
ADR-0136 selects v0.66.0 with the retained patch as the source of the returning
Carrier; the adapter returns with #1081. Until then current release admission
requires actual source and delivered-artifact exclusion of QUIC, not an
assumption based on module removal or a quiet scanner. The earlier v0.62.0
finding below stays the historical observation.
The separately reviewed OTel, Release, test-only PTY and development tool
closures are enumerated at their owners below/above.

**Linux Source transition controller:** only Installation Infrastructure's
`source_transition_scope_linux.go` uses the already selected
`golang.org/x/sys v0.50.0/unix` for integer-only subreaper setup, from-birth
pidfd signalling, non-reaping stop observations and polling. No first-party
unsafe, cgo, primitive or dependency/version change is introduced. The dedicated
canonical process has no other children and retains the launching thread until
its original coordinator and adopted descendants have physically joined.
This native mechanism is not recovery authority or installed qualification.

**Forwarding installed QA:** only the new-command test owner
`cmd/ardents-next/forwarding_installed_native_linux_test.go` additionally uses
already selected `golang.org/x/sys v0.50.0/unix` for integer-only original pidfd
acquisition, polling and close. This test-only mechanism grants no production
Forwarding import, native Start, bootstrap acceptance or installed qualification.
No dependency version, first-party unsafe or cgo is introduced.

**Unix-family inspection port (#850):** only the shared `internal/host/durablefile`
mechanism leaf (`relative_open_unix.go`, Linux and macOS) uses the already
selected `golang.org/x/sys v0.50.0/unix` for the directory-relative `Openat`
the durable-store inspection idiom requires. The port normalizes the two
Stat_t change/modification time field spellings at that boundary and keeps the
exact inode-identity, root-custody, mode-bit and single-link semantics of its
consumers. No dependency version, first-party unsafe or cgo is introduced; this
is a capability port under ADR-0125/ADR-0129, not a new platform commitment.

**Windows platform use:** current platform-specific owners use
`golang.org/x/sys/windows` on Windows to create owner-only roots and files
with explicit security descriptors and to inspect existing roots and files by
handle. The shared `internal/host/durablefile` mechanism (`owner_root_windows.go`,
`root_creation_windows.go` and `owner_file_windows.go`) is consumed by
`internal/domain/route/selection` and `internal/domain/network/duty`; their
Windows lease owners retain their own lock handles. Existing security descriptors
are checked without mutation.
The module is a direct platform-specific product dependency. It avoids a child
PowerShell process and avoids first-party `unsafe`. Unix builds retain the
standard-library permission implementation.
`x/sys` is the Go project's maintained, tagged operating-system support module;
the selected version has the existing checksum/license review, passes the
repository's offline build/tests and reachable vulnerability scan, and the
remaining callers use no cgo or first-party `unsafe`.

**Maintenance and security review:** exact current source, import, tool and
artifact closures require their own dated support/advisory assessment.
Earlier OHTTP and Go/compiler scan snapshots remain provenance in the archive.
CIRCL's optimized assembly behind portable APIs does not select custom
cryptography. First-party cgo and `unsafe` remain forbidden by project policy.

**Returning QUIC use:** ADR-0136 returned QUIC to the nearest closed release.
Historical QUIC records remain recognizable. Until the Carrier selection admits
QUIC (#1081), it is still refused before selected-role, socket, output or token
effects, with no fallback. The use is qualified per Carrier by
source/artifact-matched hostile-network, lifetime and resource evidence (#1082).
Earlier v0.61.0/v0.62.0 trials and the removed v0.63.0 pin qualify no
replacement. The local finding below retains its original observations and
limits.

### Existing QUIC finding: return-path reply budget

**Finding ID:** `ARDENTS-QUIC-2026-09-21-RETURN-PATH-REPLY-BUDGET`.
This is a locally recorded component observation, not a CVE, GHSA, upstream
report, proof of novelty, or demonstrated attack against an Ardents deployment.
It concerns `quic-go v0.62.0`, with module checksum
`h1:ZHDjCk5OacATwGvs8PWE97CTvX7AqZiVoW7++ZOXTf8=` and `go.mod` checksum
`h1:RAro2j2yN9a9EiPACLHT9IB2NXCvGQmmo/alT0yYI0w=`. The upstream source
identity is immutable release tag `v0.62.0`, annotated-tag object
`738877626f361538cf07bc4c40cef79483a3ddbf`, peeled commit
`793f74d8e03368c5aded128af6f48d21dbb47f73`; the release and source were
rechecked on 2026-09-23.

**Observed evidence and limit:** retained Windows and Linux loopback,
user-space NAT-mapping probes on Go 1.26.8 report a 32-byte inbound event and
a 1200-byte path-probe reply while the old mapping is retained. Their original
nonzero exits remain evidence rather than being converted into passes. The
evidence establishes that result for the probe fixture and source inspection;
it does not establish kernel-NAT behavior, source-address spoofing,
third-party reflection, sustained rate or lifetime, a CVE-class exploit, or
behavior in the exact Ardents TLS/ALPN/listener profile. In particular, the
actual Linux OOB send path and the full admitted profile combination were not
measured.

The local evidence is retained outside Git at
`C:\Users\vitek\AppData\Local\Temp\ardents-handover-model-11a26ed48d104b1a826aa64fd2e1ea9c`.
It is identified, rather than replaced by an inference, by:

- `quic-applicability-note.md` SHA-256
  `9890cd1a2fc3eca600e557d216ea002c60aa8aaefae7d0e63641d49feca94cf7`;
- `finding-disposition-and-g10-lanes.md` SHA-256
  `6226691653199302de7551d0b5f7ad413b6d3928fa1168855f0766436753bbd6`;
- `quic-nat-probe/inputs.json` SHA-256
  `b04da0ed3675d31184e2564a8ae37981dbd37264add8bea2e7f9204309bdc42c`,
  with retained Windows result SHA-256
  `0a2539282e89204a01735aa3da7fdba96738080ba6e153677abcf9877b73b97b`
  and Linux old-map-dropped result SHA-256
  `0eeb48547b21cbcd91f38a89f0d5884fb0976c09c29d4063e659513a57cfa3f0`;
- `quic-egress-probe/inputs.json` SHA-256
  `892ceb4fc280634bc40f81b70bb6d8647ca3b21dd7fd17e0066aea13b04c592d`.

These hashes and the pinned module/source identities make the repository
record independently inspectable; the temporary directory is not the only
basis for this disposition. Its raw captures are provenance, not a current
qualification result.

**Admitted-use disposition at `dev@6134408ff561db83ff4f98f2aad2f1ef11198701`:**
the affected server use remains unresolved. `ListenClosedSharedCarrier` is
selected by the forwarding, resolution, introduction, join, and issuer Node
listeners; `ListenClosedRoleCarrier` is selected by the credential token
listener. When either selects QUIC, it is the server-side path covered by this
finding's source inspection. The live server callers and the three route
adapter files were checked at that commit; their SHA-256 identities are
recorded in the issue evidence.

`OpenClosedNodeCarrier` and `OpenClosedRoleCarrier` are outgoing-only uses.
For this finding's claimed reflector role, source inspection supports a
bounded non-applicability argument: the observed new-remote-address handling
is server-side. It does not qualify client receive accounting, general QUIC
safety, or a future client migration feature. TCP/TLS selections do not
execute the QUIC path. QUIC fixture tests exercise the adapters but neither
turn the server disposition into qualified use nor replace the missing
profile-specific measurement. The removed `ListenNodeCarrier` is not a current
server caller.

**Current disposition, 2026-11-28:** the library defect is corrected by the
retained patch on official v0.66.0, measured in
[R-172](../research/records/r-172-quic-return-path-budget.md) and recorded at
the top of this register, and exercised by the required session test on the
production listener and client. The affected QUIC server use executes again
through the returned adapter (#1081); the installed both-Carrier qualification
(#1082) and the R-172 rows that are still unmeasured stay open. The fork
`qoke/mp-quic-go` is rejected. Removing a historical caller, a quiet advisory
scan, or passing adapter tests does not close those steps. A private report to
the upstream project is drafted and not yet submitted.

**Upstream/advisory review (accessed 2026-09-23):** the official release and
GitHub advisory records were checked. The published identifiers
`GHSA-vvgj-x9jq-8cj9`/`CVE-2026-40898`, `GHSA-g754-hx8w-x2g6`/`CVE-2025-64702`,
`GHSA-47m2-4cr7-mhcw`/`CVE-2025-59530`, and
`GHSA-j972-j939-p2v3`/`CVE-2025-29785` describe other defects and their
published affected ranges end before v0.62.0. They do not identify this local
finding. This review is not an assertion that no other advisory exists or that
the component is free of vulnerabilities.

**Candidate review (accessed 2026-11-28):** the public fork
`github.com/qoke/mp-quic-go v0.3.1`
(`h1:dz9LkG+QZr2DY/voKFZuNdlmDY4HbrKHrg2jA5DGiNM=`) answers a 32-byte packet
from an unvalidated address with 96 bytes in live sessions that use the current
Node TLS profile, on macOS arm64 and the Linux x86-64 stands, where official
quic-go v0.62.0, v0.63.0 and v0.66.0 answer with 1200 bytes.
[R-172](../research/records/r-172-quic-return-path-budget.md) holds the
measurements, the controls and their limits. It is not an admitted fix. The tag
is one unsigned merge commit by a single author in a fork of a fork. Upstream is
284 commits ahead of its base, including transport security corrections. Its
own module requires an `x/net` version affected by GO-2026-5026, and its
scheduled vulnerability workflow has failed every day since 2026-11-24 without
a fix. The Go vulnerability database keys advisories to the upstream module
path, so no scanner would report a future quic-go advisory against it. It fails
the maintenance and security-fix condition below. The same correction is
retained as `quic-go-v0.66.0-probe-budget.patch`, three production files on
official v0.66.0, and passes the same session test and upstream's own tests on
macOS arm64 and the Linux x86-64 stands. ADR-0136 selects that patched official
release as the dependency source, recorded at the top of this register.

The disposition must be revisited if the module, checksum, source, Go version,
QUIC configuration, server caller, path-migration behavior, platform/backend,
or an upstream/advisory record changes. Closure requires preserved evidence
covering every admitted QUIC server listener on its supported platform and
TLS/ALPN/configuration, demonstrating a supported fix or enforceable reviewed
non-applicability and the relevant bounded-rate/lifetime and cleanup result.
The Product Owner's 2026-10-15 methodology decision permits the
[composite proof](testing.md#quic-return-path-reply-budget-evidence) described
in the testing owner instead of requiring active native/OOB reproduction as
the only admissible method. It combines actual maintained-component causal
regression, exact source/module/build/artifact correspondence, complete
caller/config/backend and output-accounting closure, and ordinary native
both-Carrier/owner-lifetime/Service controls. Equivalent callers may share a
mechanism proof only under that owner's exact grouping rules; uncovered cases
remain unresolved. Missing direct wire/OOB measurements remain explicitly
missing, not inferred from another layer's success. This decision preserves
the historical finding, the RFC 9000 bound and both selected Carriers; it does
not admit the current candidate or weaken the general acceptance rule. A
subsequent dependency or architecture decision must still satisfy this
document's normal review and qualification requirements.

**Offline supply:** an explicit preparation step runs `go mod download` and
`go mod verify` outside the repository, then supplies a temporary vendor context
to a Docker build with `--network=none`. No module cache, generated dependency,
or Gateway key is committed. The dependency source `third_party/quic-go` is the
one committed source copy (ADR-0136); its preparation additionally downloads
the published `github.com/quic-go/quic-go@v0.66.0` archive for the integrity
test and the modules of its own tests with `go mod download` inside the copy.

**Removal plan:** a dependency leaves after its last maintained caller and
registered-use obligation are retired or replaced. ADR-0122 retired the QUIC
runtime obligation; ADR-0136 returns it from the patched official source, and
the copy leaves with the first official release that carries the correction.
The module is removed after its last maintained import; actual release closure
remains independently checked. A changed version or dependency graph repeats the affected current-owner checks. An exploitable or unresolved
vulnerability of any severity, loss of support, unacceptable license,
offline-build failure or broken role split stops admission under the
[acceptance rule](#maintenance-and-vulnerability-acceptance). The selection
does not authorize a first-party fork.

## Current release-verifier closure

Status: **current maintained dependency.** R-049 selected the following exact
reviewed module closure. The maintained `internal/domain/release` verifier consumes these mechanisms
under its own behavior tests, callers and exact package-map imports.

| Module | Present pin | License | Purpose |
|---|---:|---|---|
| `github.com/theupdateframework/go-tuf/v2` | `v2.4.2`, commit `f5edbde31e5507f46db2069402dc38903fe6d9d4` | Apache-2.0 | TUF metadata and trusted-metadata workflow |
| `github.com/cenkalti/backoff/v5` | `v5.0.3` | MIT | transitive go-tuf module dependency; absent from the maintained package import path |
| `github.com/google/go-containerregistry` | `v0.22.1` | Apache-2.0 | signature/key conversion closure |
| `github.com/opencontainers/go-digest` | `v1.0.0` | Apache-2.0 | digest conversion closure |
| `github.com/secure-systems-lab/go-securesystemslib` | `v0.11.1` | MIT | maintained signing-verification support used by go-tuf metadata |
| `github.com/sigstore/protobuf-specs` | `v0.5.2` | Apache-2.0 | signature verification type closure |
| `github.com/sigstore/sigstore` | `v1.11.0` | Apache-2.0 | public-key verification adapter used by maintained Release verification and its behavior fixtures |
| `github.com/youmark/pkcs8` | `v0.0.0-20240726163527-a2c0da244d78` | MIT | PKCS#8 parsing closure required by Sigstore |
| `golang.org/x/crypto` | `v0.60.0` | BSD-3-Clause | raised cryptographic support closure |
| `golang.org/x/sys` | `v0.50.0` | BSD-3-Clause | raised platform support closure; already selected elsewhere |
| `golang.org/x/term` | `v0.48.0` | BSD-3-Clause | no-echo terminal secret input for `cmd/ardents-custody`; also present in the reviewed sigstore closure |
| `google.golang.org/genproto/googleapis/api` | `v0.0.0-20260928230214-8a89bd6388cc` | Apache-2.0 | protobuf API type closure |
| `google.golang.org/protobuf` | `v1.36.12` | BSD-3-Clause | signature protobuf runtime |

**Need and owner:** the Release Decision Module owns verification.
The maintained verification path imports go-tuf `metadata` and
`trustedmetadata`. The broader reviewed
updater closure remains the removal/review boundary but is not imported by
other production code. Release Decision receives bounded bytes, trusted root, exact target
identity, and artifact bytes. It constructs one trusted set, assigns the one
captured UTC `RefTime` before the first expiry check, then executes the standard
consecutive root, timestamp, snapshot, and top-level targets update methods.
The Module owns neither network
retrieval nor persistent cache, general repository/signing administration,
multi-repository maps, delegated targets, installation, or activation.
Ardents-owned durable `version + digest` floors for root, timestamp, snapshot,
and top-level targets are mandatory inputs. Before `release-accepted`, the owner
atomically publishes the candidate-verified consecutive root chain and floor
successors. No go-tuf cache or updater is constructed, so candidate cache remains
absent and can never become a watermark.

**Review evidence:** the completed selection measured exact source identities,
`108/108` TUF conformance, Windows/Linux
upstream tests, ten-run no-cgo resource tests, permissive-license inventory,
and the reachable scan. The raised three-module set preserved upstream and
profile tests. `govulncheck` reported no symbol or imported-package
vulnerability; its remaining module-only finding is the unimported and
unmaintained `x/crypto/openpgp` package. This is dated selection evidence;
[the 2026-09-07 source check](https://github.com/dianabuilds/ardents-network/blob/c58268d72f1eaeae173144e76d32d50986de2a77/docs/archive/research/records/r-150-common-protection-baseline.md#dependency-baseline-observation)
records its current bounded applicability result. Integration repeats the
applicable scans and support review. Any exploitable or unresolved advisory,
regardless of severity, fails the
[acceptance rule](#maintenance-and-vulnerability-acceptance).

**Alternatives and removal:** the DataDog legacy fork failed the reproducible
maintenance/conformance criterion; first-party TUF or cryptographic primitives,
distributor authority, and a hand-built generic threshold workflow are rejected.
The closure is removed with the Release Decision Module. A version, module,
surface, role, delegation, cache, or multi-repository change requires a new
dependency review and applicable ADR analysis.

**Offline supply:** integration adds checksums only after review, prepares the
module cache outside Git, verifies it online, and proves an offline no-cgo
build. No module cache, vendor tree, generated repository, key, or binary
belongs in the repository.

## Current Authority custody dependencies

Status: **current maintained dependency under ADR-0021.** Password-derived
Authority Custody uses `golang.org/x/crypto/argon2` from module
`golang.org/x/crypto v0.60.0` (BSD-3-Clause). Other maintained cryptographic
owners select the same module version; integration must produce one shared
exact root-module version, never parallel copies.

`internal/domain/custody/canonical_envelope.go` (new encrypted-record/Admission/Service owner) is the exact maintained Argon2 caller. It uses only
`argon2.IDKey` with the fixed v1 profile and passes the derived
32-byte key to the selected Go standard-library `crypto/aes` and
`cipher.NewGCMWithRandomNonce`. No other
Argon2 variant, dynamic parameter negotiation, signing primitive, password
store, DPAPI/Secret Service wrapper, cgo, or `unsafe` is selected. The current
[release, update, and Authority Custody reference](../technical/release-update-custody.md)
owns the maintained boundary.

`cmd/ardents-custody` is the separate interactive Adapter. It imports only
`golang.org/x/term v0.48.0` to reject non-terminals and retain/restore terminal
mode. Exact Linux `terminal_line_linux.go` uses reviewed `x/sys v0.50.0/unix`
Poll/Read for bounded original input; Windows `terminal_line_windows.go` uses
`x/sys/windows` console modes and original-thread CancelSynchronousIo, with
standard-library Unicode console reading. Both disable echo before showing the
password prompt, bound input, preserve cancellation/restore/close errors and
join physical reads before returning. These are existing exact root-module
versions, with no new dependency or public platform support selection. It accepts no
password from arguments, environment, configuration, nor a stream shared with
Application data; it exposes no decrypted material.

Source/license review accessed 2026-10-11: [official exact `x/crypto v0.57.0` Argon2 source/tests](https://pkg.go.dev/golang.org/x/crypto@v0.57.0/argon2)
and its BSD-3-Clause LICENSE, exact `x/term v0.46.0`
Windows/Unix terminal mechanisms and `x/sys v0.48.0` native APIs. The selected
Go standard library supplies AES-GCM and Ed25519; no primitive is implemented
locally. Official Argon2 SSE4/generic vectors and an independently constructed
fixed-profile AES-GCM vector are checked by the native lane. [Microsoft CancelSynchronousIo documentation](https://learn.microsoft.com/en-us/windows/win32/api/ioapiset/nf-ioapiset-cancelsynchronousio) requires original-thread retention and notes
that cancellation is a request: the command waits for actual read completion,
retires the interrupt handle and joins that original locked thread. Native
race/filesystem/PTY execution is development evidence; source/advisory review
and `go mod verify`/`make vuln` repeat for final-source integration.

The 2026-10-11 verbose scan retains module-only
[GO-2026-5932](https://pkg.go.dev/vuln/GO-2026-5932), whose affected packages are
`golang.org/x/crypto/openpgp` and children, then without a fixed version. Custody imports
only `argon2` from that module. `go list -deps -test ./cmd/... ./internal/...
./tests/...` under Windows and Linux and the canonical Custody binary scan
reproduce exclusion of every affected package; the whole source scan reports
zero affected imported packages/symbols. This is scoped non-applicability,
not a severity waiver or permission to import OpenPGP. A changed closure or
advisory invalidates it and requires the same explicit acceptance rule.

Before a supported custody handoff,
integration must run official exact-version Argon2id vectors, the fixed 256 MiB
resource profile, license/source identity, and reachable-advisory checks.
Weakest-native-host performance remains a separate Qualification gate. Removing
password-derived custody removes these callers. A version/profile/surface change
requires a new dependency review and applicable ADR analysis. ADR-0067 retires
the former release-seed and fixed State-genesis Argon2 callers as historical
ceremony implementations.

## Current qualification-only dependencies

Status: **test-only; absent from every product binary and enrollment
inventory.** The artifact-native custody process test imports one PTY harness
so it can drive the real terminal-only `ardents-custody` executable on Windows
and Unix without adding a password flag, environment variable, shared input
stream, first-party `unsafe`, or fixture custody command.

| Module | Reviewed version | License | Purpose |
|---|---:|---|---|
| `github.com/aymanbagabas/go-pty` | `v0.2.3`, commit `b1081175e7d78aa5e2fd02f88bcbc0af4e280039` | MIT | Cross-platform test PTY; Windows uses the native ConPTY API and Unix uses a normal PTY |
| `github.com/creack/pty` | `v1.1.24` | MIT | Unix-only transitive PTY implementation |
| `github.com/u-root/u-root` | `v0.16.0` | BSD-3-Clause | Declared transitive terminal support closure; not imported by the Windows process-test build |

**Need and owner:** `tests/e2e/service` owns the dependency. The Node process tests and the explicitly tagged installed Endpoint qualification also use this test-only terminal ceremony to invoke the real Custody command; no maintained runtime imports it. The supported
custody product deliberately accepts secrets only from a real no-echo terminal,
while Windows `os/exec` cannot attach a native child to ConPTY through its
portable public API. `go-pty` exposes one `io.ReadWriteCloser` plus an
`exec.Cmd`-like command boundary on both selected development platforms. The
test waits for each exact custody prompt before writing a fixed test-only
password and asserts that the terminal transcript never contains that secret.
It executes the exact built product commands, including `ardents-custody`,
`ardents` and the new Instance consumer `ardents-next`; it neither imports a
Custody backend nor constructs a credential response itself.

**Maintenance, security, and distribution review:** the current tagged
`v0.2.3` release was published on 2026-05-17 from a GitHub-verified commit; its
repository has current Windows-specific fixes and documents Windows ConPTY and
Unix PTY support. The selected use is confined to the terminal test harness;
no runtime owner needs it. Its pre-v1 API and absence of a dedicated published
security policy require review of its actual maintenance/fix path, not an
automatic supported or abandoned verdict. It is not accepted into a runtime
or shipped artifact. Its first-party test
caller imports no `unsafe` or cgo; the dependency's platform implementation may
use operating-system primitives internally. MIT and BSD-3-Clause permit the
test-only source dependency. `go mod verify`, the exact process test, Windows
package dependency inspection, `govulncheck`, and artifact dependency checks
must pass before integration. Product manifests and archives must prove that
none of these modules contributes a file or import edge to a shipped binary.

**Alternatives and removal:** an ordinary pipe is intentionally rejected by
the custody binary and would weaken the product contract. The available MSYS
`script` PTY is not a Windows console handle, while combining unrelated MSYS
and Git-for-Windows `winpty` runtimes did not provide a stable native terminal.
A first-party ConPTY wrapper would require forbidden `unsafe`; the lower-level
Windows-only `github.com/UserExistsError/conpty` would still need a separate
Unix dependency and more local process orchestration. Remove `go-pty` when Go's
standard `os/exec` exposes a supported cross-platform PTY/ConPTY attachment or
when the exact terminal ceremony is moved to an equally reproducible external
artifact qualification runner. Any version or runtime use repeats this review.

## Development tools

The manual Ubuntu candidate workflow uses GitHub's
[upload-artifact v7.0.2](https://github.com/actions/upload-artifact/releases/tag/v7.0.2)
at `cf430e030ddbb5b0abf93d22962f4752f3646cd9` to retain the public
build inputs for seven days. The job has read-only repository access and no
Release keys. Review the upstream action and its runtime before changing the pin.

| Tool | Version | Purpose |
|---|---:|---|
| Go | 1.27.5 | compiler, formatter, tests, vet |
| Staticcheck | v0.8.1 with exact PR1834 compatibility source above | additional correctness analysis; temporary reviewed build candidate |
| govulncheck | v1.8.0 | reachable Go vulnerability analysis |
| deadcode | v0.50.0 (`golang.org/x/tools`) | reachability analysis for reviewed production code and test-only code |

`make tools-install` is the only documented installation command. Normal build
and quick-check targets never install or upgrade tools implicitly.

### Controlled UTC test guests

The test-only Ubuntu guest runner uses QEMU and qemu-img from the same
maintained vendor build, the Ubuntu cloud image pinned by an independently
authenticated SHA-256, and xorriso on Ubuntu or the OS-supplied hdiutil on
macOS. It builds a local read-only seed, starts a fresh qcow2 overlay without
host filesystem or device sharing, and uses a restricted user network.
The fixture has no runtime dependency or product privilege. GitHub-hosted
guest clock setup uses the runner's maintained Python and OS clock tools.
Use a supported Python 3 release with current vendor security fixes.

`make tools-install TEST_VM_TOOLS_ONLY=1` is the explicit Ubuntu amd64 stand
bootstrap. The installer takes exact candidates from the configured
authenticated Ubuntu archive and refuses removals and upgrades. On a leased
Noble lab stand, `ARDENTS_TEST_VM_AGENT_UPDATE=1` explicitly permits the one
matching `qemu-guest-agent` dependency update. The installer verifies that
the service state agrees before and after installation. Capture the selected host packages, guest image pin
and exact artifacts with the receipt. Apply vendor fixes and reassess current
advisories before treating a host version as supported. An earlier QEMU run
records the exact tools exercised.

Primary sources checked 2026-12-10 include
[QEMU stable releases](https://www.qemu.org/download/),
[Ubuntu QEMU security maintenance](https://ubuntu.com/security/notices/USN-8161-1),
[Ubuntu xorriso](https://packages.ubuntu.com/noble/xorriso),
[Python support status](https://devguide.python.org/versions/) and
[GitHub-hosted guest privileges](https://docs.github.com/en/enterprise-cloud@latest/actions/reference/runners/github-hosted-runners#administrative-privileges).

The bounded Ubuntu 24.04 amd64 native Node driver may bootstrap its missing
GNU Make through `make tools-install NODE_NATIVE_HOST_TOOLS_ONLY=1`. A Windows
invocation uses the existing `Ubuntu-24.04` WSL distribution; a Linux invocation
requires that exact release/account environment. It installs only authenticated
Noble `make=4.3-4.1build2`, with no new repository, unauthenticated package,
removal or host upgrade. An existing different version refuses rather than
downgrading. This is an explicit development tool, never a product dependency.
Actual package/version and native candidate digests remain in the local receipt.
The reviewed installation simulation adds one package and no dependency upgrade.
If the native host cannot reach its repository, `NODE_NATIVE_MAKE_PACKAGE` may
name an absolute native path to that exact external `.deb`; the installer checks
the independent authenticated APT SHA-256
`1fe6a815b56c7b6e9ce4086a363f09444bbd0a0d30e230c453d0b78e44b57a99`
before local APT installation. A missing or different package refuses.

Primary sources accessed 2026-10-12: [Ubuntu Noble package](https://packages.ubuntu.com/noble/make)
and [Ubuntu security update mechanism](https://documentation.ubuntu.com/security/security-updates/).
Noble's distribution maintenance supplies the update path; its package version
is not evidence of perpetual safety. Reassess advisories and the exact package
before renewing this environment. The installer runs only the trusted repository
Makefile; it accepts no downloaded Makefile, plugin or dynamic extension. Normal
gates never call this bootstrap. Failed primary CVE-page retrieval is not a
passing vulnerability scan or independent security validation.

## Local diagnostic tools

### Native QA archive and case-retention tools

Reviewed 2026-10-29. The separate `scripts/node` input-pack, archive, duplicate
disposition and case-finalization tools use root CPython3.12 `-I -S` on the
declared Ubuntu24.04 development stand. They are private QA tools, not
product runtime or installation authority. The runner-only exclusions below
do not grant these additional archive APIs. No pip or Go dependency is added.
The Product Owner and Codex own renewal through the explicit tools workflow.

The exercised interpreter remains Ubuntu `3.12.3-1ubuntu0.12`, with the same
executable hash recorded below. Its closure includes `zlib1g`
`1:1.3.dfsg-3.1ubuntu2.1`, `libbz2-1.0` `1.0.8-5.1build0.1` and `liblzma5`
`5.6.1+really5.4.5-1ubuntu0.2`; earlier libc, Expat and OpenSSL versions remain
unchanged. The retained receipt inventories actual module/library hashes and
owning packages, empty `dpkg -V` results, non-set-id interpreter, `AT_SECURE=0`
and absent loader/crypto injection. CPython retains PSF terms, bzip2 its BSD
variant and the selected liblzma library public-domain terms. Installed package
copyright files are authoritative. These host libraries are not distributed
with the no-cgo Go artifacts.

Primary sources accessed on the review date: Python security releases
[3.12.13](https://www.python.org/downloads/release/python-31213/),
[3.12.14](https://www.python.org/downloads/release/python-31214/),
[3.12.15](https://www.python.org/downloads/release/python-31215/) and
[3.12.16](https://www.python.org/downloads/release/python-31216/).
The branch receives security fixes through October2028; the older installed
patch is not claimed fully fixed. Exact-use admission is limited as follows:

| Affected path | Required exclusion or native condition |
|---|---|
| ZIP memory exhaustion [CVE-2026-15310](https://github.com/python/cpython/issues/156002) and decompressor lifetime [CVE-2026-6100](https://github.com/python/cpython/issues/148395) | All QA readers check every member method/encryption flag before opening payloads. Only unencrypted STORED/DEFLATE is admitted; other methods refuse even with a matching pin. Actual DEFLATE uses `zlib.decompressobj`, not the affected internal `_ZlibDecompressor`. Bzip2/LZMA modules may be imported but their decompressors receive no input. Native controls prove refusal before decompressor selection |
| Temporary-directory cleanup race [gh-157579](https://github.com/python/cpython/issues/157579) | Restore copies use original root-owned 0700 private temporary directories, no lent descriptors or concurrent untrusted writers, and actual descriptor-based symlink-resistant `rmtree`. Lower-privilege actors cannot replace their children. Qualified QA cases have joined before archival. Root compromise is excluded by this local-integrity condition, not repaired by these tools |
| zlib [CVE-2026-85091](https://security-tracker.debian.org/tracker/CVE-2026-85091), [CVE-2026-27171](https://security-tracker.debian.org/tracker/CVE-2026-27171), MiniZip and `untgz` | Raw DEFLATE and ordinary `crc32` only; no gz/nonblocking writes, CRC-combine, MiniZip or `untgz`. Version disputes and severity supply no exemption |
| [bzip2recover](https://security-tracker.debian.org/tracker/source-package/bzip2) and [XZ decoder/utility findings](https://security-tracker.debian.org/tracker/source-package/xz-utils) | No recovery utility, XZ command, decoder or reset-after-allocation-failure path is used. [Ubuntu's CVE-2024-3094 record](https://ubuntu.com/security/CVE-2024-3094) excludes the released Noble package; import safety and decoder-input exclusion remain separate checks |
| SSL/TLS, HTTP/cookies/email, XML/Expat/plist, tar extraction, Windows mimetypes and StringPrep | No such parser/protocol receives input. Python performs no network exchange. Base64 is output encoding only. Prior SHA256-only OpenSSL and excluded libc/Expat call conditions remain; mapped libraries grant no additional API use |

Payload names are generated SHA256 names. Bytes come from exact private inputs
and complete known-ended QA under verified archive/manifest pins. Restoration
uses explicit owned paths, never `extract`, `extractall` or `zipfile.Path`.
Required private-directory, package, source and input conditions must be checked
anew; missing evidence retains the case instead of admitting disposition.
Reproduce with the native conformance fixture and full module/package/library
inventory, including copyright hashes and actual filesystem/private-directory
facts. Inspect complete call surfaces too: sampled imports and passing fixtures
alone do not establish general security or platform qualification.

### Native development runner interpreter

Review date: 2026-10-20. `scripts/node/run-development.py` uses CPython3.12
(PSF license), a development/test dependency only. Invoke it with **`-I -S`**;
the entry point refuses other branches or non-isolated/site-enabled invocation.
Ubuntu24.04's signed security packages supply the native interpreter; the
existing MSYS2 UCRT Python supplies Windows serialization only. No installation
occurs in a normal gate. The Product Owner and Codex own renewal through the
explicit tools-install workflow; remove this requirement with the runner.

The reviewed native installation is Python3.12.3, Ubuntu
`python3.12`, `python3.12-minimal`, `libpython3.12-minimal` and
`libpython3.12-stdlib` **3.12.3-1ubuntu0.12**; `dpkg -V` of those packages
reported no changes. Interpreter SHA256:
`8295ee25cfdb239f3e165afceda7f46de73e2b606ff0e2e3d8623e3facd30acc`.
Windows `mingw-w64-ucrt-x86_64-python` **3.12.12-1** has 8421 package files,
zero altered files under `pacman -Qkk`, and interpreter SHA256
`b5c33df60c2a8421dcf8117a67e848436b5d395c71ec1c0dfd96bad10f441d7f`.
These are exact-use reviews, not approval of every Python3.12 patch or the host.

Primary sources accessed on that date: upstream security release notes
[3.12.13](https://www.python.org/downloads/release/python-31213/),
[3.12.14](https://www.python.org/downloads/release/python-31214/),
[3.12.15](https://www.python.org/downloads/release/python-31215/),
[Ubuntu USN-8509-1](https://lists.ubuntu.com/archives/ubuntu-security-announce/2026-July/010856.html)
and the [exact Ubuntu .12 source change](https://lists.ubuntu.com/archives/noble-changes/2026-March/054032.html).
The branch receives security fixes until October2028; upstream3.12.15 and
Ubuntu .15 contain newer fixes. The older installed patches are **not** claimed
fully fixed. Their admission is confined to the following reproducible
non-applicability, rather than severity or an empty scanner result:

| Reviewed affected paths | Exact runner applicability |
|---|---|
| TLS/SSL, HTTP/cookies/WSGI, email/HTML, FTP/IMAP, URL credentials/data URLs and browser launching | Neither imported nor called. This includes the reverted IMAP fixes in Ubuntu .12. Python performs no network protocol operation; native manager facts come from fixed local subprocesses |
| XML/Expat/plist parsing; tar/ZIP extraction and compression/decompression; Unicode normalization/StringPrep; Windows asyncio | Neither imported nor called. The runner hashes opaque artifact bytes, parses independently pinned local JSON and fixed local manager JSON; it does not extract archives or normalize protocol text |
| `os.path.expandvars` (gh-136065) | Never called; no variable-expansion parser accepts input |
| Sourceless bytecode audit bypass, CVE-2026-2297 | No audit hook is used as a security boundary. `-I -S` excludes user/site/PYTHONPATH injection; interpreter and standard library are trusted package-owned inputs, not supplied plugins or untrusted bytecode |
| Float formatting precision near INT_MAX (gh-158446) | No input-controlled precision. The only numeric presentation uses fixed rounding to three places and JSON indentation two |

To reproduce the closure check, load the selected script with `runpy.run_path`
under `python3 -I -S`, exercise `native_facts` on the native stand and `exclusive`
with a fixed no-op child, then inventory `sys.modules` file paths and SHA256s.
The inspected Linux/Windows closures contained 63/68 file-backed modules;
none of the affected module groups above was loaded. Compare the actual script
calls too: absence from one sampled import list alone cannot establish an
unreachable call. Keep that inventory, interpreter/package integrity output and
source digest with the execution receipt. This review includes every security
item in the linked release/Ubuntu notices by affected path; it grants no use of
those excluded APIs. Renew on any source/import/input/privilege/interpreter or
advisory change. A different interpreter requires its own exact-use review
before accepting its run. The continuing native preflight retains the original
interpreter identity; it does not claim an ongoing host vulnerability scan.

The engineering diagnostics owner is [local-diagnostics.md](local-diagnostics.md).
The image uses Go 1.27.5 and the digest-pinned official Debian Bookworm Go image
`sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f`.
The existing accepted quality tools retain their reviewed pins; normal gates do
not install additional tools. Explicit `make tools-install DIAGNOSTIC_TOOLS=1`
adds **Delve v1.27.2**, module `github.com/go-delve/delve/cmd/dlv`, MIT, solely
inside the local development environment. It is not a product import or shipped
artifact. Standard Go runtime profiles/traces and a stdlib-only private Unix
Interface avoid a new runtime SDK, telemetry exporter or backend dependency.

Primary review accessed 2026-09-30:
[Delve immutable v1.27.2 release](https://github.com/go-delve/delve/releases/tag/v1.27.2),
[upstream changelog](https://github.com/go-delve/delve/blob/master/CHANGELOG.md),
[MIT license](https://github.com/go-delve/delve/blob/v1.27.2/LICENSE),
[Go diagnostics](https://go.dev/doc/diagnostics), and
[Docker service limits](https://docs.docker.com/reference/compose-file/services/).
The upstream release and follow-up activity provide a maintained update path;
release notes/changelog cover Go 1.26 module-data support and subsequent debugger
fixes. This is not a claim that an old patch has independent long-term support.
Reassess new release fixes and advisories before renewing the image. Delve can
read/write target memory and ptrace; run only in the explicitly selected isolated
profile without host PID/network, credentials or production authority roots.
Debugger TCP serving is not selected. Go/Delve telemetry is disabled in the image.

Debian-installed strace, iproute2 (ss/tc), tcpdump, procps and Graphviz provide
syscalls, namespace socket/fault/packet evidence and local profile rendering.
Use Debian's signed security repositories; actual versions and full native
package closure are captured by `dpkg-query -W` inside the image inventory.
That build is identified by its actual image ID, because package updates make
a rebuild a distinct environment. Tool module closure/compiler is captured
with `go version -m`; module integrity is checked during build. Before admission,
run the relevant behavior/race tests and vulnerability inspection of the exact
tool artifact; retain findings and any scoped non-applicability evidence. Image
presence or a clean scanner alone does not establish continued upstream support.

The Product Owner and Codex maintain this local tool environment. Update via an
explicit reviewed image rebuild and the installation target. Remove Delve when
interactive source/memory debugging is no longer needed; remove native tools
when their recipes are retired. Prefer standard Go pprof/trace/objdump for
ordinary diagnosis; GDB/eBPF/kernel instrumentation is not selected merely
because it could be useful. No new dependency enters the root product module.

The same explicit diagnostics installation adds **errcheck v1.20.0**, module
`github.com/kisielk/errcheck`, MIT, as an advisory unchecked-error/type-assertion
analyzer. Primary [release notes](https://github.com/kisielk/errcheck/releases/tag/v1.20.0)
and [source/license](https://github.com/kisielk/errcheck/tree/v1.20.0), accessed
2026-09-30, identify its maintained update path and Go >=1.25/tooling update.
Its actual binary/compiler/module closure is inventoried and inspected with
Delve. The static diagnostic operation retains findings and a failing exit;
findings require owner/call-path review and are not automatically product bugs.
It neither replaces official gates nor becomes a runtime import. Remove it if
Staticcheck/vet cover its needed checks. Explicit rebuild/update ownership is
the same local tool owner as Delve.

The first inspected Delve 1.27.0 candidate was rejected after binary analysis
reported GO-2026-6238 in cilium/ebpf 0.11.0. The selected upstream Delve 1.27.2
source `d116177dd925e085ba5dd340f8c644f4a1501a3b` raises that dependency to the
fixed 0.22.0; module integrity is `h1:dhcjFjiVoQI53uwsG7EqYiMhdvFuywsBZx4KDOK+sYE=`.
See the [upstream fixing release](https://github.com/go-delve/delve/releases/tag/v1.27.2)
and [Go advisory](https://pkg.go.dev/vuln/GO-2026-6238), accessed 2026-09-30.
Keep the rejected scan with the corrected candidate evidence; no exemption is
used for its presence in the earlier artifact.

Exact errcheck 1.20.0 binary review reported module-only GO-2026-6180 and
GO-2026-6179 for x/mod 0.35.0, with no affected imported packages or symbols.
The vulnerable packages are x/mod/sumdb and x/mod/sumdb/tlog; inspect the exact
source closure with `go list -deps .` inside errcheck's pinned module, and the
binary with `go tool nm /go/bin/errcheck`. Neither package participates in this
analyzer executable. That older binary's subprocess used Go 1.26.8; this is historical evidence,
not admission of the current compatibility build. The current exact compiler
and analyzer dependency closure are specified above and require renewed scans. This scoped
non-applicability is invalidated by a changed tool version, imported closure,
Go toolchain, or invocation that admits a sumdb implementation. Retain verbose
binary scan and closure evidence; module-only findings are not erased by a
successful scanner exit.

The explicit Linux tool installation also installs PowerShell 7.6.6 (MIT)
from the [upstream immutable release](https://github.com/PowerShell/PowerShell/releases/tag/v7.6.6),
accessed 2026-09-30, using SHA256
`ddbc4a2d113bbd46d283cfedcbcd117a70caefd7673f41f2b4e0000badf103bc`.
It supplies the maintained architecture script tests, not a product dependency.
For native macOS developer checks, the same explicit installation command accepts
`ARDENTS_POWERSHELL_ROOT` as a fresh absolute directory outside the repository;
add its `bin` directory to the check's PATH. It never replaces an existing tool
or installs into a system directory. Upstream release hashes, accessed 2026-11-14,
pin `powershell-7.6.6-osx-arm64.tar.gz` to
`6df833d094ebac1c1a74340d7b3437f4aaf5e03ce640484a1c4359f3ce8b3db1`
and `powershell-7.6.6-osx-x64.tar.gz` to
`e325ed9f666894eb39a5ea52800b602da2fb4242bbe9747ceddb39cdc66de805`.
These are the same MIT-licensed, self-contained release's native distributions;
the actual architecture helper tests qualify the host invocation, not product
macOS support. Tool-only XDG paths remain inside that external installation.
The release uses .NET 10.0.401; Debian native dependencies and Python 3 come
from signed security repositories and are included in the environment inventory.
Rebuild on upstream/security fixes; validate the actual required scripts.

### Prebuilt standard Go diagnostic parsers

The local diagnostics owner uses the selected Go 1.27.5 source packages
`cmd/pprof` and `cmd/trace`, with the Go distribution license, to parse explicitly
selected private profiles offline. Explicit `make tools-install` builds them into
`GOBIN` or `GOPATH/bin`; `DIAGNOSTIC_PARSERS_ONLY=1` installs only this pair. They
are not new module imports, product binaries or a separate upstream selection.
Their source/support/security owner is the existing pinned Go toolchain above;
rebuild and revalidate both on each toolchain change. The image/doctor inventory
records actual compiler/build metadata. Remove this installation when private
bundle format validation is retired. No symbolization, selected executable,
remote URL, HTTP parser service or artifact execution is enabled by this use.
Per-file deadline, process-group cancellation and discarded-output caps belong
to the local diagnostics owner. Native/parser prerequisite failure blocks that
profile instead of triggering implicit compilation or a passing skip.

Successor `admission/issuance` consumes the same reviewed CIRCL v1.6.5 Blind RSA signer
through its sole additional import blindsign/blindrsa. Admission confirmations
gate private use; journal reopen rechecks stored responses with that signer.
No scheme, version, opaque blinding-state serialization or private fork changes.
Acceptance repeats client finalize/stdlib PSS verification and current gates.

Successor `admission/issuerprofile/signing` and signed issuer-profile provisioning add no third-party
runtime dependencies. Ed25519 and PKCS#8 parsing use the selected Go standard
library; existing CIRCL token signing version and scheme remain unchanged.
