#!/usr/bin/env python3
"""Run an existing check at a controlled UTC position in a disposable CI guest."""

from datetime import datetime, timedelta, timezone
import os
from pathlib import Path
import subprocess
import sys
import time


def command(*args):
    return subprocess.check_output(args, text=True).strip()


def privileged(*args):
    return args if os.geteuid() == 0 else ("sudo", "-n", *args)


def powershell(statement):
    return command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
                   "$ErrorActionPreference = 'Stop'; " + statement)


def set_clock(at):
    if sys.platform == "win32":
        timestamp = at.strftime("%Y-%m-%dT%H:%M:%SZ")
        powershell(f"Set-Date -Date ([DateTimeOffset]::Parse('{timestamp}').LocalDateTime) | Out-Null")
        return
    if sys.platform == "darwin":
        date = ("/bin/date", "-u", at.strftime("%m%d%H%M%Y.%S"))
    else:
        date = ("/bin/date", "-u", "-s", at.strftime("%Y-%m-%d %H:%M:%S"))
    subprocess.run(privileged(*date), check=True, stdout=subprocess.DEVNULL)


def suspension():
    # Both checks precede every privileged operation. Ordinary laptops, stand
    # hosts, containers and self-hosted Actions runners must never set time.
    hosted = os.environ.get("GITHUB_ACTIONS") == "true" and os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted"
    local_guest = (sys.platform == "linux" and os.environ.get("ARDENTS_DISPOSABLE_TEST_GUEST") == "1"
                   and Path("/sys/class/dmi/id/product_name").read_text().strip() == "Ardents UTC test guest")
    if not hosted and not local_guest:
        raise ValueError("a disposable Ardents QEMU guest or GitHub-hosted guest is required")
    if sys.platform == "win32":
        identity = powershell("$machine = Get-CimInstance Win32_ComputerSystem; "
                              "'{0}/{1}' -f $machine.Manufacturer, $machine.Model")
        if identity != "Microsoft Corporation/Virtual Machine":
            raise ValueError("the Windows runner did not identify a Microsoft virtual machine")
        running = powershell("(Get-Service W32Time).Status") == "Running"
        if running:
            powershell("Stop-Service W32Time")
        return lambda: powershell("Start-Service W32Time") if running else None
    if sys.platform == "darwin":
        if not command("/usr/sbin/sysctl", "-n", "hw.model").startswith("VirtualMac"):
            raise ValueError("the macOS runner did not identify an Apple virtual machine")
        setup = privileged("/usr/sbin/systemsetup")
        setting = command(*setup, "-getusingnetworktime").rsplit(maxsplit=1)[-1].lower()
        if setting not in ("on", "off"):
            raise ValueError("cannot identify the guest's original network time policy")
        if setting == "on":
            subprocess.run((*setup, "-setusingnetworktime", "off"), check=True)
        return lambda: subprocess.run((*setup, "-setusingnetworktime", setting), check=True)
    if sys.platform != "linux" or subprocess.run(
            ("systemd-detect-virt", "--vm", "--quiet"), check=False).returncode:
        raise ValueError("the Linux runner did not identify a virtual machine")
    # A container may be running on a VM but still share its host's clock.
    if subprocess.run(("systemd-detect-virt", "--container", "--quiet"), check=False).returncode == 0:
        raise ValueError("a container cannot supply private UTC")
    units = []
    for service in ("systemd-timesyncd.service", "chrony.service", "chronyd.service"):
        result = subprocess.run(("systemctl", "is-active", "--quiet", service), check=False)
        if result.returncode == 0:
            units.append(service)
    if units:
        subprocess.run(privileged("systemctl", "stop", *units), check=True)

    def restore():
        if units:
            subprocess.run(privileged("systemctl", "start", *units), check=True)

    return restore


def run(args):
    if not args:
        raise ValueError("test command is required")
    if os.environ.get("ARDENTS_TEST_CLOCK_ACTIVE") == "1":
        # An outer guest owns time. This is also the handoff to its pinned
        # Docker process profile, where the container shares guest UTC.
        return subprocess.run(args, check=False).returncode
    restore_network_time = suspension()
    original = datetime.now(timezone.utc)
    started = time.monotonic()
    try:
        # Choose a forward-only test position. Its minute is independent of
        # the runner's initial wall-clock position.
        planned = original.replace(minute=0, second=0, microsecond=0) + timedelta(hours=1, minutes=2)
        set_clock(planned)
        observed = datetime.now(timezone.utc)
        if not planned <= observed <= planned + timedelta(seconds=5):
            raise RuntimeError("guest UTC did not reach the controlled test position")
        print(f"Controlled test guest UTC: {observed.isoformat()}", file=sys.stderr, flush=True)
        return subprocess.run(args, env={**os.environ, "ARDENTS_TEST_CLOCK_ACTIVE": "1"},
                              check=False).returncode
    finally:
        try:
            set_clock(original + timedelta(seconds=time.monotonic() - started))
        finally:
            restore_network_time()


if __name__ == "__main__":
    try:
        sys.exit(run(sys.argv[1:]))
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as error:
        print(error, file=sys.stderr)
        sys.exit(2)
