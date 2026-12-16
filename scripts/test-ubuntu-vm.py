#!/usr/bin/env python3
"""Run a selected Ardents test driver in a disposable Ubuntu amd64 guest."""

import argparse
from datetime import datetime, timedelta, timezone
import hashlib
from pathlib import Path
import re
import secrets
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time


def digest(path):
    result = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b""):
            result.update(chunk)
    return result.hexdigest()


def utc_time(value):
    try:
        at = datetime.strptime(value, "%Y-%m-%dT%H:%M:%SZ")
    except ValueError as error:
        raise argparse.ArgumentTypeError("expected YYYY-MM-DDTHH:MM:SSZ") from error
    return at.replace(tzinfo=timezone.utc)


def make_seed(volume, iso):
    if sys.platform == "darwin":
        command = ["hdiutil", "makehybrid", "-iso", "-joliet",
                   "-default-volume-name", "cidata", "-o", str(iso), str(volume)]
    else:
        command = ["xorriso", "-as", "mkisofs", "-quiet", "-V", "cidata",
                   "-J", "-r", "-o", str(iso), str(volume)]
    subprocess.run(command, check=True, stdout=subprocess.DEVNULL)


def seed_guest(volume, payload, at, marker, mounted=False):
    if mounted:
        # A sealed, read-only payload needs no guest staging or writable copy.
        if any(not item.is_file() or item.is_symlink() for item in payload.iterdir()):
            raise ValueError("mounted payload must consist of regular files")
        shutil.copytree(payload, volume / "payload")
        prepare = "cd /mnt/ardents-seed/payload"
    else:
        with tarfile.open(volume / "payload.tar", "w") as archive:
            archive.add(payload, arcname="payload")
        prepare = "tar -xf /mnt/ardents-seed/payload.tar -C /var/tmp\ncd /var/tmp/payload"
    (volume / "meta-data").write_text("instance-id: ardents-test-vm\nlocal-hostname: ardents-test-vm\n")
    (volume / "user-data").write_text(
        "#cloud-config\n"
        "runcmd:\n"
        "  - [ sh, -c, 'mkdir -p /mnt/ardents-seed && "
        "mount -o ro /dev/disk/by-label/cidata /mnt/ardents-seed && "
        "stty -F /dev/ttyS1 115200 clocal -echo && "
        "exec systemd-run --no-block --unit=test-guest-driver "
        "--property=Type=exec --property=After=cloud-final.service "
        "--property=Conflicts=systemd-timesyncd.service --property=After=systemd-timesyncd.service "
        "--property=StandardOutput=append:/dev/ttyS1 --property=StandardError=inherit "
        "/bin/bash /mnt/ardents-seed/guest.sh' ]\n"
    )
    (volume / "guest.sh").write_text(f"""#!/bin/bash
set -euo pipefail
finish() {{
    rc=$?
    printf '\n{marker}=%d\n' "$rc" || true
    sync
    systemctl poweroff --no-block
}}
trap finish EXIT
printf 'VM_PAYLOAD_LOAD_START\\n'
{prepare}
printf 'VM_PAYLOAD_LOAD_READY\\n'
date -u -s '{at.isoformat()}' -Ins
export ARDENTS_DISPOSABLE_TEST_GUEST=1
bash ./run.sh
""")


def run_guest(command, log, timeout, startup_marker):
    started = time.monotonic()
    deadline = started + timeout
    with subprocess.Popen(command, stdin=subprocess.DEVNULL, stdout=log,
                          stderr=subprocess.STDOUT) as guest:
        try:
            if startup_marker:
                ready_by = min(deadline, started + 180)
                while True:
                    exited = guest.poll() is not None
                    observed = startup_marker.encode() in Path(log.name).read_bytes().splitlines()
                    # Bound observation itself, even if the child has already
                    # exited or the scheduler delayed the final poll.
                    remaining = ready_by - time.monotonic()
                    if remaining < 0:
                        raise RuntimeError("guest startup deadline exceeded")
                    if observed:
                        break
                    if exited or remaining == 0:
                        raise RuntimeError("guest startup marker missing")
                    time.sleep(min(1, remaining))
            return guest.wait(timeout=max(0, deadline - time.monotonic()))
        finally:
            if guest.poll() is None:
                guest.kill()


def run(args):
    image, payload = args.image.resolve(strict=True), args.payload.resolve(strict=True)
    if not (payload / "run.sh").is_file():
        raise ValueError("payload must contain a run.sh test driver")
    if digest(image) != args.sha256:
        raise ValueError("Ubuntu image does not match the supplied SHA-256")
    if args.timeout_seconds <= 0:
        raise ValueError("guest timeout must be positive")
    marker = "ARDENTS_VM_RESULT_" + secrets.token_hex(12)
    print(f"Guest UTC start {args.utc.isoformat()}, Ubuntu image SHA-256 {args.sha256}", flush=True)
    with tempfile.TemporaryDirectory(prefix="ardents-test-vm-") as scratch:
        root = Path(scratch)
        volume, iso, disk = (root / name for name in ("seed", "seed.iso", "guest.qcow2"))
        volume.mkdir()
        seed_guest(volume, payload, args.utc, marker, args.mounted_payload)
        make_seed(volume, iso)
        subprocess.run(["qemu-img", "create", "-q", "-f", "qcow2", "-F", "qcow2",
                        "-b", str(image), str(disk)], check=True)
        rtc = (args.utc - timedelta(hours=2)).strftime("%Y-%m-%dT%H:%M:%S")
        # ttyS0 belongs to the boot console and serial getty. Give the
        # driver its own port for the entire lifetime of its open descriptor.
        boot = root / "boot.log"
        command = [
            "qemu-system-x86_64", "-machine", "q35", "-accel", args.accelerator,
            "-m", "4096", "-smp", "4", "-display", "none", "-monitor", "none",
            "-serial", f"file:{boot}", "-serial", "stdio", "-no-reboot", "-nic", "user,restrict=on,model=virtio-net-pci",
            "-rtc", f"base={rtc},clock=rt",
            "-smbios", "type=1,product=Ardents UTC test guest,serial=ds=nocloud",
            "-drive", f"file={disk},format=qcow2,if=virtio",
        ]
        # Avoid the emulated SATA optical drive on nested KVM. Keep the
        # same seed contents and read-only attachment on both paths.
        if args.accelerator == "kvm":
            command += ["-cpu", "host", "-drive", f"file={iso},format=raw,if=virtio,readonly=on"]
        else:
            command += ["-cdrom", str(iso)]
        # Keep boot and test output together while retaining the guest's exact
        # exit status. A timeout, missing marker or QEMU failure is invalid.
        with args.log.open("xb") as log:
            try:
                status = run_guest(command, log, args.timeout_seconds, args.startup_marker)
            finally:
                if boot.exists():
                    log.write(b"\n--- boot console ---\n")
                    with boot.open("rb") as console:
                        shutil.copyfileobj(console, log)
        matches = re.findall(rb"^" + marker.encode() + rb"=([0-9]+)\r?$",
                             args.log.read_bytes(), flags=re.MULTILINE)
        if status != 0 or len(matches) != 1:
            raise RuntimeError(f"guest did not report joined completion; see {args.log}")
        return int(matches[0])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--image", type=Path, required=True, help="Ubuntu cloud image in qcow2 format")
    parser.add_argument("--sha256", required=True, help="independently pinned image SHA-256")
    parser.add_argument("--mounted-payload", action="store_true", help="run a flat read-only payload directly on the seed disk")
    parser.add_argument("--payload", type=Path, required=True, help="directory holding run.sh and test artifacts")
    parser.add_argument("--utc", type=utc_time, required=True, help="controlled UTC before the test driver starts")
    parser.add_argument("--log", type=Path, required=True, help="new file for the raw serial journal")
    parser.add_argument("--accelerator", choices=("tcg", "kvm"), default="tcg")
    parser.add_argument("--startup-marker", help="require this serial line within 180 seconds of launch")
    parser.add_argument("--timeout-seconds", type=int, default=900)
    args = parser.parse_args()
    try:
        return run(args)
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as error:
        print(error, file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
