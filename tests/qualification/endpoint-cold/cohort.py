"""Start a shard of independent cold Endpoint pairs. No shared guest network."""
import argparse
import concurrent.futures
import contextlib
import os
from pathlib import Path
import re
import runpy
import secrets
import shutil
import socket
import subprocess
import tempfile
import time

HERE = Path(__file__).resolve().parent
VM = runpy.run_path(str(HERE.parents[2] / "scripts/test-ubuntu-vm.py"))
IMAGE = "ce8aacfc51dca2628edf87901336f21d0443bb9961d8523e727f33d76c2c77e2"


def stop(process):
    if process.poll() is None:
        process.kill()
    process.wait()
    process.stdin.close()


def launch(stack, root, slot, link, args):
    folder = root / str(slot)
    folder.mkdir()
    payload = folder / "payload"
    if slot == 1:
        shutil.copytree(args.build, payload)
        shutil.copy(HERE / "align.py", payload)
        shutil.copy(root / "access", payload)
        (payload / "carrier").write_text(args.carrier)
    else:
        payload.mkdir()
        shutil.copy(root / "access.pub", payload)
    shutil.copy(HERE / "run.sh", payload)
    (payload / "slot").write_text(str(slot))
    seed = folder / "seed"
    seed.mkdir()
    marker = "ARDENTS_VM_RESULT_" + secrets.token_hex(12)
    VM["seed_guest"](seed, payload, VM["utc_time"]("2026-12-15T08:03:00Z"), marker)
    iso = folder / "seed.iso"
    VM["make_seed"](seed, iso)
    disk = folder / "guest.qcow2"
    subprocess.run(["qemu-img", "create", "-q", "-f", "qcow2", "-F", "qcow2",
                    "-b", str(args.image.resolve()), str(disk)], check=True)
    serial = folder / "driver"
    fd = link.fileno()
    command = [
        "qemu-system-x86_64", "-machine", "q35", "-accel", args.accel,
        "-m", "1536", "-smp", "2", "-display", "none", "-monitor", "none",
        "-serial", "file:" + str(folder / "boot"), "-serial", "stdio", "-no-reboot",
        "-rtc", "base=2026-12-15T06:03:00,clock=rt",
        "-smbios", "type=1,product=Ardents UTC test guest,serial=ds=nocloud",
        "-drive", f"file={disk},format=qcow2,if=virtio",
        "-drive", f"file={iso},format=raw,if=virtio,readonly=on",
        "-nic", "user,restrict=on,model=virtio-net-pci",
        "-netdev", f"socket,id=line,fd={fd}",
        "-device", f"virtio-net-pci,netdev=line,mac=52:54:00:11:22:0{slot}",
    ]
    if args.accel == "kvm":
        command.extend(["-cpu", "host"])
        if os.geteuid() == 0:
            raise RuntimeError("unprivileged guest launcher required")
        # The runner can lose its device ACL between successive VMs.
        # Recheck at each launch, before any guest process is created.
        if not os.access("/dev/kvm", os.R_OK | os.W_OK):
            if args.runner_acl and os.getenv("GITHUB_ACTIONS") == "true":
                print("COLD device_access_lost=1", flush=True)
                subprocess.run(["sudo", "-n", "setfacl", "-m",
                                f"u:{os.getuid()}:rw", "/dev/kvm"], check=True)
            if not os.access("/dev/kvm", os.R_OK | os.W_OK):
                raise RuntimeError("invalid KVM access")
    with serial.open("xb") as log:
        process = subprocess.Popen(command, pass_fds=(fd,), stdin=subprocess.PIPE,
                                   stdout=log, stderr=subprocess.STDOUT)
    stack.callback(stop, process)
    link.close()
    return process, serial, marker


def reported(job, timeout):
    process, serial, marker = job
    status = process.wait(timeout=timeout)
    body = serial.read_text(errors="replace")
    if status or re.findall("^" + marker + r"=(\d+)$", body, re.M) != ["0"]:
        raise RuntimeError("guest completion failed")
    return body


def progress(job):
    if not job:
        return "absent"
    process, serial, marker = job
    body = serial.read_text(errors="replace")
    boot = (serial.parent / "boot")
    flags = ("VM_PAYLOAD_LOAD_START", "VM_PAYLOAD_LOAD_READY", "PAIR_DRIVER",
             "PAIR_NETWORK", "PAIR_HASHES", "PAIR_CONNECTED", "READER_READY",
             "PUBLISHER_READY", "COLD_START", "guest clocks not aligned",
             "Permission denied", "Connection refused", "No route to host",
             "KVM: entry failed", "No space left", "I/O error")
    mask = sum(1 << index for index, item in enumerate(flags) if item in body)
    if process.poll() is not None and (not boot.exists() or not boot.stat().st_size):
        # Only name known host resources. Never export native messages.
        resources = ("kvm", "KVM", "qcow2", "seed.iso", "backing file",
                     "lock", "-netdev", "stdio", "socket", "chardev",
                     "serial", "failed to initialize", "failed to open",
                     "create VM", "memory", "vfio", "drive", "accel")
        print("COLD resource_mask=" + str(sum(1 << i for i, key in enumerate(resources)
                                              if key in body)), flush=True)
    errors = re.findall(r"^PAIR_ERROR (\d+) (\d+)$", body, re.M)
    line, code = errors[-1] if errors else (0, 0)
    result = re.findall("^" + marker + r"=(\d+)$", body, re.M)
    return (f"{mask}/{line}/{code}/{process.poll()}/{result[-1] if result else 'none'}"
            f"/{boot.stat().st_size if boot.exists() else 0}")


def interrupted(body):
    # Only report finite local categories and numeric observations.
    reasons = ("application stream failed", "authenticated stream did not complete",
               "local stream admission failed", "could not open the selected target",
               "recovery bound", "control budget", "forward budget", "admission",
               "lifetime expired", "transport deadline", "truncated", "integrity",
               "original join terminal", "terminal completion", "cleanup failed",
               "context cancelled", "retirement failed", "capacity",
               "lost local admission", "unavailable", "reset", "broken pipe",
               "timed out", "unexpected eof", "attachment", "refused")
    text = body.lower()
    mask = sum(1 << i for i, reason in enumerate(reasons) if reason in text)
    transfer = re.search(r"cold transfer received=(\d+) admitted=(\d+) refilled=(\d+) batches=(\d+)", text)
    if transfer:
        received, admitted, refilled, batches = map(int, transfer.groups())
        print(f"COLD received={received} admitted={admitted} refilled={refilled} "
              f"batches={batches} reason_mask={mask}", flush=True)


def pair(args):
    stage = "prepare"
    reader = publisher = None
    with tempfile.TemporaryDirectory() as work, contextlib.ExitStack() as stack:
        try:
            root = Path(work)
            subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "",
                            "-C", "guest", "-f", str(root / "access")], check=True)
            left, right = socket.socketpair()
            stack.enter_context(left)
            stack.enter_context(right)
            stage = "publisher-create"
            publisher = launch(stack, root, 2, left, args)
            stage = "reader-create"
            reader = launch(stack, root, 1, right, args)
            stage = "publisher-boot"
            deadline = time.monotonic() + 300
            for job, ready in [(publisher, b"PUBLISHER_READY"), (reader, b"READER_READY")]:
                if job is reader:
                    stage = "reader-boot"
                while ready not in job[1].read_bytes().splitlines():
                    if reader[0].poll() is not None:
                        stage = "reader-exit"
                        raise RuntimeError("reader unavailable")
                    if time.monotonic() >= deadline or job[0].poll() is not None:
                        raise RuntimeError("guest unavailable")
                    time.sleep(0.5)
            stage = "barrier"
            delay = args.start - time.time()
            if args.start and not 0 < delay <= 840:
                raise RuntimeError("missed start")
            if args.start:
                time.sleep(delay)
            reader[0].stdin.write(b"launch\n")
            reader[0].stdin.flush()
            stage = "launch"
            limit = args.start + 2 if args.start else time.time() + 10
            while True:
                seen = b"COLD_START" in reader[1].read_bytes().splitlines()
                observed = time.time()
                if observed > limit or reader[0].poll() is not None:
                    raise RuntimeError("unconfirmed start")
                if seen:
                    break
                time.sleep(0.01)
            lag = int((observed - args.start) * 1000) if args.start else 0
            stage = "journey"
            body = reported(reader, 1500)
            stage = "publisher"
            reported(publisher, 90)
            stage = "proof"
            proof = re.findall(r"original JOIN admissions=2, accepted JOIN refills=(\d+), "
                               r"JOIN Hosting used bytes=(\d+), retained reserve bytes=0$", body, re.M)
            batches = re.findall(r"Forward batches issued with paid successor Permissions on the original JOIN: (\d+)$", body, re.M)
            required = ["signed Authorization listening under its service UID after restart with the post-issuance enrollment checkpoint",
                        "two real admitted host managers verified 34603008 published bytes and 0 reply bytes",
                        "--- PASS: TestNativeInstalledAutomaticAdmissionFile/ardents-carrier-" + args.carrier + "-v2 "]
            if len(proof) != 1 or len(batches) != 1 or not all(item in body for item in required):
                raise RuntimeError("incomplete proof")
            refills, used = map(int, proof[0])
            if min(int(batches[0]), used) <= 0 or refills < 2:
                raise RuntimeError("missing spend")
            print(f"COLD ok lag_ms={lag} bytes=34603008 batches={int(batches[0])} refills={refills} used={used} held=0", flush=True)
            return True
        except (OSError, RuntimeError, subprocess.SubprocessError):
            body = reader[1].read_text(errors="replace") if reader else ""
            interrupted(body)
            for label, a, b, c in re.findall(r"^COLD_(BURST|SETTLE|LIMIT|WAIT) (\d+) (\d+) (\d+)$", body, re.M)[:8]:
                print(f"COLD {label}={int(a)}/{int(b)}/{int(c)}", flush=True)
            print("COLD dead=" + str(body.count("COLD_DEAD")) +
                  " duplicate=" + str(body.count("actual JOIN admissions=")) +
                  " sides=" + str(body.count("distinct JOIN sides")) +
                  " recovered=" + str(body.count("healthy transfer opened")), flush=True)
            print("COLD busy=" + str(body.count("COLD_BUSY")) + " retained=" +
                  str(body.count("retained Hosting capacity")) + " accounting=" +
                  str(body.count("original JOIN admissions=")) + " peer=" +
                  str(body.count("peer retired")) + " framing=" +
                  str(body.count("framing retirement")), flush=True)
            print("COLD completed=" + str(body.count("authenticated CLI transfer: reader received 34603008"))
                  + " missing_successor=" + str(body.count("no Forward issuance under a successor"))
                  + " participant_error=" + str(body.count("participant did not join")), flush=True)
            if publisher:
                body += "\n" + publisher[1].read_text(errors="replace")
            for kind in ("OPEN","CAUSE","SITE","BUSY","LOSS","RELAY","COLDSTART","FORWARD"):
                codes = sorted(set(re.findall(r"^COLD_" + kind + r" ([0-9]{1,6})$", body, re.M)))
                if codes:
                    print("COLD " + kind + "=" + ",".join(codes[:32]), flush=True)
            sites = sorted(set(re.findall(r"([a-z_]+_linux_test)[.]go:([0-9]{1,5}):", body)))
            print(f"COLD reader={progress(reader)} publisher={progress(publisher)}", flush=True)
            for name in ("endpoint_journey_native_linux_test", "publication_installed_linux_test", "connection_accepted_request_installed_linux_test", "authorization_service_linux_test"):
                print(f"COLD {name}=" + ",".join(n for f,n in sites if f == name), flush=True)
            print(f"COLD failed stage={stage} "
                  f"ready={body.count('guest platform-led Endpoint reached Service readiness')} "
                  f"timeout={body.count('deadline exceeded')} oom={body.count('out of memory')}", flush=True)
            return False


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("image", type=Path)
    parser.add_argument("build", type=Path)
    parser.add_argument("carrier", choices=["tcp-tls", "quic"])
    parser.add_argument("--accel", choices=["kvm", "tcg"], default="kvm")
    parser.add_argument("--runner-acl", action="store_true",
                        help="restore only the disposable Actions runner UID's KVM device ACL")
    parser.add_argument("--count", type=int, choices=[1, 4], default=1)
    parser.add_argument("--start", type=int, default=0)
    options = parser.parse_args()
    if VM["digest"](options.image) != IMAGE or (options.count > 1 and not options.start):
        parser.error("invalid image or missing synchronized start")
    with concurrent.futures.ThreadPoolExecutor(options.count) as pool:
        results = list(pool.map(pair, [options] * options.count))
    raise SystemExit(0 if all(results) else 1)
