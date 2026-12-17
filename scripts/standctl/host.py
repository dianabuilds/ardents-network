"""Standctl host commands. One SSH account and local Docker daemon per host."""

import contextlib
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import stat
import struct
import subprocess
import sys
import tarfile
import tempfile
import zlib

ROOT = Path.home() / ".local/share/standctl"
STATE = ROOT / "lease.json"
TOKEN = re.compile(r"[0-9a-f]{32}")
DAEMON = ["docker", "--host", "unix://" + str(Path.home() / ".local/share/standctl/docker.sock")]
UNREADY = 69
BUSY = 75
GIB = 1024**3


class StandError(Exception):
    pass


@contextlib.contextmanager
def lock():
    import fcntl

    with (ROOT / "operation.lock").open("ab") as file:
        try:
            fcntl.flock(file, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            yield None
        else:
            yield file.fileno()


def load():
    try:
        return json.loads(STATE.read_text())
    except FileNotFoundError:
        return None


def save(lease):
    stage = STATE.with_suffix(".writing")
    with stage.open("w") as file:
        json.dump(lease, file)
        file.flush()
        os.fsync(file.fileno())
    stage.replace(STATE)
    sync_root()


def sync_root():
    descriptor = os.open(ROOT, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)


def docker(*args, **kwargs):
    # The socket is set explicitly at install time and shared by every lease.
    env = {
        key: value for key, value in os.environ.items()
        if not key.startswith(("COMPOSE_", "DOCKER_"))
    }
    env.update(kwargs.pop("env", {}))
    return subprocess.run([*DAEMON, *args], env=env, **kwargs)


def capture(*args, stderr=None):
    command = docker(*args, check=True, stdout=subprocess.PIPE, stderr=stderr, text=True, timeout=30)
    return command.stdout.strip()


def daemon_id():
    return capture("info", "--format", "{{.ID}}")


def project(lease):
    return "standctl-" + lease["id"]


def directory(lease):
    return ROOT / project(lease)


def digest(token):
    if not TOKEN.fullmatch(token):
        raise StandError("invalid lease token")
    return hashlib.sha256(token.encode()).hexdigest()


def readiness(request):
    required = request.get("requirements", {})
    result = {"issues": []}
    issues = result["issues"]
    if not hasattr(tarfile, "data_filter"):
        issues.append("Python tarfile data extraction filter is required")
    try:
        info = json.loads(capture("info", "--format", "{{json .}}", stderr=subprocess.PIPE))
    except (OSError, subprocess.SubprocessError):
        issues.append("Docker daemon unavailable")
        return result
    if not info["ID"]:
        issues.append("Docker daemon ID is empty")
    cpus = info["NCPU"]
    compose_cpus = request.get("compose_cpus") or cpus
    cpu_limit = request.get("cpu_limits", {}).get(request.get("service"), compose_cpus)
    memory = info["MemTotal"]
    result.update(cpus=cpus, effective_cpus=min(cpus, cpu_limit), memory_bytes=memory)
    if cpu_limit > cpus:
        issues.append(f"configured CPU limit {cpu_limit:g} exceeds host {cpus}")
    if result["effective_cpus"] < required.get("cpus", 0):
        issues.append(f"requires {required['cpus']} CPUs")
    if memory < required.get("memory_gib", 0) * GIB:
        issues.append(f"requires {required['memory_gib']} GiB RAM")
    if required.get("cpus") and not info.get("CpuCfsQuota"):
        issues.append("Docker CPU quota unavailable")
    if required.get("memory_gib") and not info.get("MemoryLimit"):
        issues.append("Docker memory limit unavailable")
    try:
        result["compose"] = capture("compose", "version", "--short", stderr=subprocess.PIPE)
    except (OSError, subprocess.SubprocessError):
        issues.append("Docker Compose unavailable")
    image = required.get("image")
    if image:
        try:
            result["image_id"] = capture("image", "inspect", "--format", "{{.Id}}", image, stderr=subprocess.PIPE)
        except (OSError, subprocess.SubprocessError):
            issues.append(f"local image missing or unreadable: {image}")
    result["daemon"] = info["ID"]
    return result


def acquire(request):
    token_hash = digest(request["token"])
    lease = load()
    if lease:
        return 0 if lease["token_hash"] == token_hash else BUSY
    result = readiness(request)
    if result["issues"]:
        print(", ".join(result["issues"]), file=sys.stderr)
        return UNREADY
    lease = {
        "id": token_hash[:24],
        "token_hash": token_hash,
        "owner": request["owner"],
        "commit": request["commit"],
        "compose": request["compose"],
        "cpu_limits": request.get("cpu_limits", {}),
        "daemon": result["daemon"],
        "since": datetime.now(timezone.utc).isoformat(timespec="seconds"),
        "phase": "leased",
    }
    # A native lease also gets a private, empty working directory.
    base = directory(lease)
    save(lease)
    base.mkdir()
    evidence = base / "evidence"
    evidence.mkdir(exist_ok=True)
    evidence.chmod(0o777)  # UID inside the rootless Docker mount differs.
    return 0


def stand_state():
    with lock() as descriptor:
        lease = load()
        if lease is None:
            return {"state": "busy" if descriptor is None else "free"}
        phase = lease["phase"]
        state = "busy" if descriptor is None else (
            "leased" if phase == "leased" else "recovery-required"
        )
        public = {key: lease[key] for key in ("id", "owner", "commit", "since")}
        return dict(public, state=state, phase=phase)


def owned(token):
    lease = load()
    if lease is None or digest(token) != lease["token_hash"]:
        raise StandError("lease is no longer held by this token")
    return lease


SHA = re.compile(r"[a-f0-9]{64}")
CACHE_BYTES = 2 * GIB
CACHE_FILES = 32768
PLAN_BYTES = 32 * 1024**2
BLOCK = 256 * 1024

# Published quic-go v0.66.0 test vectors. Neither the names nor the hashes
# alone authorize reuse. In particular a renamed copy must fail even on a hit.
TEST_VECTORS = {
    "third_party/quic-go/internal/testdata/priv.key":
        "1a0066fcd8be2b1397002fe040bb28c221c539ef44d165556d56eb107f78c4c2",
    "third_party/quic-go/internal/testdata/ca.pem":
        "1dabfeda5e2efd6c2e08c0fc296751e85343e07be2bbef62f228c931bca3a7c4",
    "third_party/quic-go/internal/testdata/cert.pem":
        "546bbd701cdad4976baafcee284e2609974d1b0f3b70ebdea000b959f389e9ba",
}


def check_name(member, key, kind):
    name = member.name
    parts = name.split("/")
    if (not name or name.startswith("/")
            or any(p in ("", ".", "..") for p in parts)):
        raise StandError("unsafe snapshot path")
    if not (member.isfile() or member.isdir() or member.issym()) or member.issparse():
        raise StandError("unsupported archive entry")
    if member.issym() and (not member.linkname or member.linkname.startswith("/")):
        raise StandError("unsafe link target")
    if kind == "artifacts" and not (
        member.isfile() and member.size and re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.-]*", name)
        and member.mode == 0o755
    ):
        raise StandError("invalid artifact entry")
    if name in TEST_VECTORS or key in TEST_VECTORS.values():
        if not member.isfile() or not key or TEST_VECTORS.get(name) != key:
            raise StandError("unrecognized test vector")
        return
    leaf = parts[-1].lower()
    if (any(p.lower() in {".ssh", ".git", "keys", "secrets", "logs", "credentials",
                          "userdata", "user-data", "evidence"} for p in parts)
            or leaf.startswith((".env", "id_rsa", "id_ed25519", "id_ecdsa"))
            or leaf.endswith((".pem", ".key", ".p12", ".pfx", ".log", ".sqlite", ".db"))
            or leaf in {"authorized_keys", "known_hosts", "hosts.json", "credentials.json"}):
        raise StandError("private data is not eligible for snapshot sync")


def copy_exact(source, target, size):
    digest = hashlib.sha256()
    while size:
        chunk = source.read(min(BLOCK, size))
        if not chunk:
            raise StandError("incomplete snapshot")
        digest.update(chunk)
        if target is not None:
            target.write(chunk)
        size -= len(chunk)
    return digest.hexdigest()


def read_plan(request, stream, archive):
    size, length = request["size"], request["plan_size"]
    if (type(size) is not int or not 0 < size <= GIB
            or type(length) is not int or not 0 < length <= PLAN_BYTES
            or request["kind"] not in ("source", "artifacts")
            or not SHA.fullmatch(request["sha256"])):
        raise StandError("invalid snapshot bounds")
    decoder = zlib.decompressobj()
    compressed = stream.read(length)
    if len(compressed) != length:
        raise StandError("incomplete plan")
    plan = decoder.decompress(compressed, PLAN_BYTES + 1)
    if len(plan) > PLAN_BYTES or not decoder.eof or decoder.unused_data:
        raise StandError("invalid snapshot plan")
    index, separator, metadata = plan.partition(b"\n")
    entries = json.loads(index)
    if not separator or not isinstance(entries, list) or len(entries) > CACHE_FILES:
        raise StandError("invalid file index")

    # Reconstruct a sparse tar, initially leaving holes for all regular bodies.
    cursor = 0
    blocks = {}
    for offset, count, key in entries:
        if (type(offset) is not int or type(count) is not int or not SHA.fullmatch(key)
                or offset < archive.tell() or count <= 0 or offset + count > size):
            raise StandError("invalid archive span")
        end = cursor + offset - archive.tell()
        if end > len(metadata):
            raise StandError("missing archive metadata")
        archive.write(metadata[cursor:end])
        cursor = end
        archive.seek(offset + count)
        previous, offsets = blocks.setdefault(key, (count, []))
        if previous != count:
            raise StandError("conflicting file sizes")
        offsets.append(offset)
    archive.write(metadata[cursor:])
    if archive.tell() != size:
        raise StandError("invalid archive size")
    archive.truncate(size)
    archive.seek(0)

    # Only actual regular-file spans may be filled, never tar control bytes.
    seen = {}
    index = 0
    with tarfile.open(fileobj=archive, mode="r:") as bundle:
        for member in bundle:
            if len(seen) >= CACHE_FILES or member.name in seen:
                raise StandError("duplicate or excessive archive entries")
            seen[member.name] = member.isdir()
            key = None
            if member.isfile() and member.size:
                if (index >= len(entries)
                        or entries[index][:2] != [member.offset_data, member.size]):
                    raise StandError("archive entry does not match index")
                key = entries[index][2]
                index += 1
            check_name(member, key, request["kind"])
    if request["kind"] == "artifacts" and not 1 <= len(seen) <= 256:
        raise StandError("invalid artifact count")
    for name in seen:
        if any(not seen.get(str(parent), True) for parent in Path(name).parents):
            raise StandError("archive parent is not a directory")
    if index != len(entries):
        raise StandError("extra file spans")
    return blocks


def cache_hit(path, count):
    try:
        info = path.lstat()
        if (info.st_uid != os.getuid() or not stat.S_ISREG(info.st_mode) or info.st_nlink != 1
                or info.st_size != count or stat.S_IMODE(info.st_mode) != 0o600):
            return False
        with path.open("rb") as file:
            return copy_exact(file, None, count) == path.name
    except (FileNotFoundError, PermissionError, StandError):
        return False


def receive_files(archive, blocks, cache, stream):
    missing = [key for key, (count, _) in blocks.items() if not cache_hit(cache / key, count)]
    print(json.dumps(missing, separators=(",", ":")), flush=True)
    pending = set(missing)
    for key, (count, offsets) in blocks.items():
        if key in pending:
            archive.seek(offsets[0])
            if copy_exact(stream, archive, count) != key:
                raise StandError("file checksum mismatch")
        else:
            with (cache / key).open("rb") as file:
                archive.seek(offsets[0])
                if copy_exact(file, archive, count) != key:
                    raise StandError("cache changed during sync")
        for offset in offsets[1:]:
            # Copy within the private tar; never link a writable tree to the cache.
            for pos in range(0, count, BLOCK):
                archive.seek(offsets[0] + pos)
                chunk = archive.read(min(BLOCK, count - pos))
                archive.seek(offset + pos)
                archive.write(chunk)
    if stream.read(1):
        raise StandError("unexpected snapshot data")
    return pending


def valid_elf(file, size):
    """Check the ELF64 envelope and executable entry, without running the file."""
    start = file.tell()
    if size < 64:
        return False
    header = file.read(64)
    if len(header) != 64 or header[:7] != b"\x7fELF\x02\x01\x01" or header[7] not in (0, 3):
        return False
    kind, machine, version, entry, table, _, _, width, stride, count = struct.unpack_from(
        "<HHIQQQIHHH", header, 16,
    )
    if (kind not in (2, 3) or not machine or version != 1 or width != 64
            or stride != 56 or not 1 <= count <= 1024 or table < width
            or table + count * stride > size):
        return False
    file.seek(start + table)
    executable = False
    for _ in range(count):
        segment = file.read(stride)
        if len(segment) != stride:
            return False
        tag, flags, offset, address, _, length, memory, _ = struct.unpack("<IIQQQQQQ", segment)
        if tag == 1:  # PT_LOAD
            if length > memory or offset + length > size:
                return False
            if flags & 1 and address <= entry < address + length:
                executable = True
    return executable


def check_payloads(archive, blocks, kind):
    for key, (count, offsets) in blocks.items():
        if key in TEST_VECTORS.values():
            continue
        archive.seek(offsets[0])
        if kind == "artifacts":
            if not valid_elf(archive, count):
                raise StandError("invalid native executable")
            archive.seek(offsets[0])
        tail = b""
        while count:
            chunk = archive.read(min(count, BLOCK))
            if not chunk:
                raise StandError("incomplete file")
            window = tail + chunk
            if re.search(rb"(?m)^-----BEGIN [A-Z0-9 ]{0,64}PRIVATE KEY-----", window):
                raise StandError("private keys cannot enter the cache")
            tail = window[-128:]
            count -= len(chunk)


def retain(cache, archive, blocks, pending):
    # The lease lock serializes all writers. Reserve space for the complete
    # working set before adding any files, including after a killed transfer.
    spare = []
    total = sum(count for count, _ in blocks.values())
    for path in cache.iterdir():
        if not SHA.fullmatch(path.name):
            raise StandError("unexpected cache entry")
        if path.name not in blocks:
            info = path.lstat()
            total += info.st_size
            spare.append((info.st_mtime_ns, path, info.st_size))
    spare.sort(reverse=True)
    while total > CACHE_BYTES or len(spare) + len(blocks) > CACHE_FILES:
        if not spare:
            raise StandError("snapshot exceeds cache bounds")
        _, path, size = spare.pop()
        path.unlink()
        total -= size
    for key, (count, offsets) in blocks.items():
        target = cache / key
        if key in pending:
            archive.seek(offsets[0])
            stage = Path(archive.name).parent / "blob"
            with stage.open("xb") as file:
                copy_exact(archive, file, count)
            stage.replace(target)
        else:
            os.utime(target, follow_symlinks=False)


def upload(lease, request):
    if not hasattr(tarfile, "data_filter"):
        raise StandError("Python tarfile data extraction filter is required")
    base = directory(lease)
    if request["kind"] not in ("source", "artifacts"):
        raise StandError("invalid snapshot kind")
    target = base / request["kind"]
    if target.exists():
        raise StandError("invalid or already published snapshot")
    base.mkdir(exist_ok=True)
    cache = ROOT / "objects-v1"
    cache.mkdir(mode=0o700, exist_ok=True)
    if cache.is_symlink() or cache.stat().st_uid != os.getuid():
        raise StandError("unsafe cache root")
    cache.chmod(0o700)
    with tempfile.TemporaryDirectory(dir=base) as temporary:
        stage = Path(temporary) / "tree"
        stage.mkdir()
        with (Path(temporary) / "archive").open("w+b") as archive:
            blocks = read_plan(request, sys.stdin.buffer, archive)
            pending = receive_files(archive, blocks, cache, sys.stdin.buffer)
            archive.seek(0)
            if copy_exact(archive, None, request["size"]) != request["sha256"]:
                raise StandError("archive checksum mismatch")
            check_payloads(archive, blocks, request["kind"])
            archive.seek(0)
            with tarfile.open(fileobj=archive, mode="r:") as bundle:
                bundle.extractall(stage, filter="data")
            if request["kind"] == "source":
                compose_file = (stage / lease["compose"]).resolve()
                if not compose_file.is_relative_to(stage.resolve()) or not compose_file.is_file():
                    raise StandError("Compose file must be inside the uploaded revision")
            for parent, _, _ in os.walk(stage):
                Path(parent).chmod(0o755)
            retain(cache, archive, blocks, pending)
        stage.rename(target)
    print(json.dumps(request["sha256"]), flush=True)


def compose(lease, args, descriptor):
    base = directory(lease)
    source = base / "source"
    files = ["--file", str(source / lease["compose"])]
    limits = lease.get("cpu_limits", {})
    if limits:
        override = base / "compose-override.json"
        override.write_text(json.dumps({
            "services": {service: {"cpus": cpus} for service, cpus in limits.items()},
        }))
        files.extend(["--file", str(override)])
    return docker(
        "compose", "--project-directory", str(source), "--project-name", project(lease),
        *files, *args,
        cwd=source, pass_fds=(descriptor,), env={
            "ARDENTS_DIAGNOSTIC_SOURCE": str(source),
            "ARDENTS_DIAGNOSTIC_EVIDENCE": str(base / "evidence"),
            "ARDENTS_DIAGNOSTIC_SOURCE_SHA": lease["commit"],
        },
    ).returncode


def resources(lease, kind):
    label = "label=com.docker.compose.project=" + project(lease)
    args = ["--quiet", "--filter", label]
    if kind == "container":
        args.insert(0, "--all")
    return capture(kind, "ls", *args).splitlines()


def cleanup(lease, descriptor):
    for kind in ("container", "network", "volume"):
        for resource in resources(lease, kind):
            flags = ["--force"] if kind == "container" else []
            docker(kind, "rm", *flags, resource, check=True, pass_fds=(descriptor,))
    if any(resources(lease, kind) for kind in ("container", "network", "volume")):
        raise StandError("Docker resources remain after cleanup")
    base = directory(lease)
    if base.exists():
        results = ROOT / "results" / lease["id"]
        results.mkdir(parents=True, exist_ok=True)
        for name in ("operations.log", "evidence"):
            artifact = base / name
            if artifact.exists():
                artifact.rename(results / name)
        shutil.rmtree(base)
    STATE.unlink()
    sync_root()
    return 0


def worker(descriptor, request):
    lease = owned(request["token"])
    action = request["action"]
    if daemon_id() != lease["daemon"]:
        raise StandError("Docker daemon changed")
    if action in ("release", "recover"):
        return cleanup(lease, descriptor)
    code = compose(lease, request["args"], descriptor)
    lease["phase"] = "leased"
    lease["exit_code"] = code
    save(lease)
    return 0


def start_worker(descriptor, lease, request):
    base = directory(lease)
    base.mkdir(exist_ok=True)
    action = request["action"]
    lease["phase"] = action
    save(lease)
    log = base / "operations.log"
    with log.open("ab") as output:
        output.write(("\n--- " + action + " ---\n").encode())
        output.flush()
        return subprocess.Popen(
            [sys.executable, __file__, "_worker", str(descriptor), json.dumps(request)],
            stdin=subprocess.DEVNULL, stdout=output, stderr=output,
            start_new_session=True, pass_fds=(descriptor,),
        )


def dispatch(request):
    action = request["action"]
    if action == "status":
        print(json.dumps(stand_state()))
        return 0
    if action == "doctor":
        result = readiness(request)
        result.pop("daemon", None)
        result.update(stand_state())
        print(json.dumps(result))
        return 0
    if action == "probe":
        if not daemon_id():
            raise StandError("Docker daemon ID is empty")
        print(capture("compose", "version", "--short"))
        if not hasattr(tarfile, "data_filter"):
            raise StandError("Python tarfile data extraction filter is required")
        return 0
    if action == "logs":
        lease_id = digest(request["token"])[:24]
        paths = (
            ROOT / ("standctl-" + lease_id) / "operations.log",
            ROOT / "results" / lease_id / "operations.log",
        )
        for log in paths:
            try:
                file = log.open("rb")
            except FileNotFoundError:
                continue
            with file:
                shutil.copyfileobj(file, sys.stdout.buffer)
            return 0
        lease = load()
        if lease is None or lease["token_hash"] != digest(request["token"]):
            raise StandError("no logs for this lease")
        return 0
    with lock() as descriptor:
        if descriptor is None:
            return BUSY
        if action == "acquire":
            return acquire(request)
        lease = owned(request["token"])
        if lease["phase"] != "leased" and action != "recover":
            raise StandError("lease needs recovery; inspect operations.log first")
        if action == "sync":
            upload(lease, request)
            return 0
        if action not in ("compose", "release", "recover"):
            raise StandError("unknown action")
        if action == "compose" and not (directory(lease) / "source").is_dir():
            raise StandError("Compose requires a source lease")
        process = start_worker(descriptor, lease, request)
        # The worker keeps the same flock while this SSH request waits. If the
        # request dies, the worker retains the lock and its output stays on disk.
        code = process.wait()
        if code:
            raise StandError("host operation interrupted or failed; inspect logs")
        if action == "compose":
            print(json.dumps({"exit_code": owned(request["token"])["exit_code"]}))
        return 0


def main():
    os.umask(0o077)
    if len(sys.argv) > 1 and sys.argv[1] == "_worker":
        return worker(int(sys.argv[2]), json.loads(sys.argv[3]))
    return dispatch(json.loads(sys.stdin.buffer.readline(65537)))


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (StandError, OSError, ValueError, KeyError, TypeError, zlib.error,
            tarfile.TarError, subprocess.SubprocessError) as error:
        print(f"standctl host: {error}", file=sys.stderr)
        sys.exit(1)
