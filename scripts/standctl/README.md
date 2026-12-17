# Remote development stands

Use `scripts/standctl/standctl` from the Ardents checkout you want to test. The
client uses Python 3.9 or later, Git, and OpenSSH. Each stand has a single SSH
account shared by the pool, a local Docker socket, the Docker Compose plugin,
and Python with `tarfile.data_filter`. Stands run the Ardents diagnostic image
as described in the [diagnostics guide](../diagnostics/README.md).

## Share one inventory across checkouts

The default inventory is `${XDG_CONFIG_HOME:-$HOME/.config}/standctl/hosts.json`.
Set `STANDCTL_CONFIG` to an absolute path to share an alternate inventory
across directories. An explicit `--config` before the subcommand takes
precedence. Copy the
[example](hosts.example.json) to the user configuration directory for a new
setup. Keep real addresses, SSH identities and host key files outside the
repository. Relative `identity` and `known_hosts` paths are resolved next to
the actual inventory file. Verify the server host keys and give the shared
stand account the public key before its first SSH use.

From any fresh checkout on a machine with pool access:

```sh
scripts/standctl/standctl doctor
scripts/standctl/standctl run --owner smoke -- go version
```

An operator can deploy the matching host handler with
`scripts/standctl/standctl install <stand>`. The handler is addressed by its
content hash, so checkouts that use the same handler share the existing pool.
Deploy a new handler on each affected stand before using a checkout that
changes it. Versions share the same per-host lease state.

## Select and identify a run

Agents resolve the checkout and revision for their own task and run the check
through cleanup. Use the existing shared inventory directly. If the assigned
worktree predates the tool, run the client from a checkout that contains it
and pass the assigned worktree with `--repo`. See the
[agent workflow](../../AGENTS.md#remote-development-stands).

`run` takes the first free stand meeting the selected Compose service
requirements. The host checks those requirements again under the lease lock.
`doctor` shows readiness and lease state separately. Use `--host` to pin a
stand and `--min-cpus` or `--min-memory-gib` for stricter admission. The sample
inventory assigns small hosts a two-CPU cap for `runner` and `online` and
requires four usable CPUs for `gate`.

`run` and `acquire` report the inventory, checkout and exact Git commit on
stderr. By default the caller's current directory selects the Git worktree
and `HEAD` selects the revision. The client archives the entire commit from
the repository root, including when invoked from a subdirectory. The archive
contains committed files. Set `--repo` to choose a checkout from another
location, and `--ref` to select a commit, branch or tag in that checkout.

```sh
/absolute/ardents/scripts/standctl/standctl run --repo /absolute/ardents-other --ref HEAD --owner qa -- go version
scripts/standctl/standctl run --service online -- make build
```

The Docker services share their stand's wall clock. Run checks that use
hourly Admission in a disposable guest with controlled UTC. The standalone
Docker service continues to serve clock-independent build and diagnostic
work. [Guest clock setup](../../docs/development/testing.md#validity-and-reruns).

## Incremental delivery

Each source run reads a fresh `git archive` for the selected commit. One SSH
exchange sends a compressed index with tar headers, paths, links, padding
and SHA-256 digests. The host checks the requested objects and asks for
missing or damaged file bodies once per digest. It verifies each body and the
whole reconstructed archive before filtered extraction and atomic publication.
Each lease gets a fresh tree, with no links to cached bodies. Deletions,
renames, executable bits, export substitutions and exclusions follow the
archive and the existing safe extraction rules. A disconnected upload cannot
publish a partial tree. Release your lease before retrying.

The sync receipt on stderr reports distinct bodies sent, their total
`content_bytes`, bidirectional `control_bytes` for the sync protocol and
`sync_seconds` from indexing to confirmation. Counts precede SSH compression
and exclude SSH framing, admission and release. An unchanged warm snapshot
sends zero file bytes. Eviction or corruption can require retransmission.
The host keeps at most 2 GiB and 32,768 private objects in
`~/.local/share/standctl/objects-v1`, evicting the oldest unused objects
as needed. The archive limit is 1 GiB, with at most 32,768 entries and
32 MiB of metadata including the index.

Use only trusted, reviewed commits and release binaries. Everyone with
access to the shared SSH account has access to retained objects. Keep
credentials, user data, logs and evidence out of both inputs. The handler
rejects known private paths and PEM private key headers. This check cannot
identify arbitrary sensitive bytes. The three published quic-go v0.66.0 test
fixtures require the exact regular file path and digest in `host.py` even on
a cache hit. Review any upstream change against the
[dependency register](../../docs/development/dependencies.md).

### Native leases

Use `acquire --no-source` for a reservation with no upload. To deliver only
prebuilt Linux ELF64 binaries, pass `acquire --artifacts /absolute/manifest.json`.
Both options retain normal host admission, Git revision selection and cleanup.
Choose the build commit with `--ref`.
The manifest must be a nonempty JSON array with at most 256 entries of the form
`{"name":"ardents","sha256":"<64 lowercase hex digits>"}`.
Use distinct simple filenames in the manifest directory. The client verifies
the staged bytes against the pins. An empty manifest path fails before lease
acquisition. Both peers check the little-endian ELF64 header, program table
and a file-backed executable entry point. Check architecture, runtime
compatibility and provenance separately. The handler materializes files
under `~/.local/share/standctl/standctl-<id>/artifacts` using the public ID
from `status`. No adjacent files or manifest are uploaded. Only changed
binary bodies are sent on a warm stand. A separate copy of a kit archive
remains a separate transfer.

These leases reject Compose commands and remain available for normal release.
Use the approved native procedure
under the lease and stop its processes before release. The reservation grants
no additional system privileges or isolation.

### Upgrade and test

Run `install` only on a free host. It takes the shared operation lock and
refuses an existing lease. The previous version stays available. For rollback,
use the previous checkout's client and its corresponding installed handler.
Older checkouts retain their original upload protocol. Finish existing runs
with the same client version. Run `python3.12 -B scripts/standctl/test_sync.py`
on a POSIX development machine with Go for local protocol tests with stand-ins for
SSH and Docker.

## Lease lifecycle

`run` displays the container result, removes resources labelled with its
Compose project and releases the lease after checking cleanup. For an
interactive sequence, use `acquire`, then `up`, `ps`, `exec`, `logs` and
`release` with the returned lease reference. `up` expects a long-lived
service. Agents provide distinct labels with `--owner` or `STANDCTL_OWNER`.

A disconnected SSH client can leave the remote command running. Keep the
lease reference from stderr and use `status` and `logs <lease>` to inspect it.
Use `release <lease>` after a joined operation. For `recovery-required`,
confirm that the previous worker and its Docker operations have stopped
before using `recover <lease> --checked`. Run logs and evidence are retained
under the stand account's `.local/share/standctl/results/<id>` directory.

The Docker pool is for trusted development work. Its readiness checks cover
the Docker environment and the configured resources. Qualification follows
the project's [testing profiles](../../docs/development/testing.md).
