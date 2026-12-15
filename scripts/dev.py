#!/usr/bin/env python3
"""Inspect the checkout or run Make with project tools. No implicit installs."""

import argparse
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
PROFILES = Path("tests/profiles")
DOCS = Path("docs/development")
BASE = "origin/dev"


def lines(path):
    return Path(path).read_text(encoding="utf-8").splitlines()


def output(*args):
    return subprocess.check_output(args, text=True, encoding="utf-8", errors="replace").rstrip()


def context(args):
    print("Checkout", ROOT)
    print("HEAD", output("git", "log", "-1", "--format=%H %s"))
    print(output("git", "--no-optional-locks", "status", "--short", "--branch"))
    print("Worktrees")
    print(output("git", "worktree", "list"))
    try:
        base = output("git", "merge-base", args.base, "HEAD")
    except subprocess.CalledProcessError:
        sys.exit(f"Cannot compare HEAD with {args.base}. Check local refs or pass --base REF.")
    print("Base", args.base, "merge-base", base)
    print("Base-only / HEAD-only commits", output("git", "rev-list", "--left-right",
                                                "--count", args.base + "...HEAD"))
    if args.issue is not None:
        fields = "url,title,state,assignees,milestone,body,comments"
        issue = json.loads(output("gh", "issue", "view", str(args.issue),
                                  "--repo", "dianabuilds/ardents-network", "--json", fields))
        print(issue["url"], issue["state"], issue["title"])
        print("Milestone", (issue["milestone"] or {}).get("title", "none"))
        print("Assignees", ", ".join(a["login"] for a in issue["assignees"]) or "none")
        print(issue["body"])
        if issue["comments"]:
            comment = issue["comments"][-1]
            print("Latest comment", comment["url"], comment["body"], sep="\n")
    if args.handoff:
        for field in ("Selection, owner and parent issue", "Acceptance criterion",
                      "Verified results, commands and evidence paths", "Failures and remaining work",
                      "Decisions and reasons", "Live processes and leases", "Next exact action",
                      "Model, skills and approval boundaries"):
            print(f"- {field} — [fill in]")


def domain(args):
    name = args.name
    prefix = "internal/domain/" + name
    module = next(line.split()[1] for line in lines("go.mod") if line.startswith("module "))
    print("Owner references")
    for path in (Path("docs/README.md"), DOCS / "domain-map.md"):
        for number, line in enumerate(lines(path), 1):
            if not line.startswith("| "):
                continue
            field = line if path.name == "README.md" else line.split("|")[1]
            if re.search(r"\b" + re.escape(name) + r"\b", field, re.I):
                print(f"{path}:{number}", field.strip() if path.name == "README.md" else field.strip()[:130])
    profiles = {p.name: set(lines(p)) for p in sorted(PROFILES.glob("*-packages.txt"))}
    print("Package registrations and test inventories")
    for number, line in enumerate(lines(DOCS / "package-map.md"), 1):
        if not line.startswith("| `internal/"):
            continue
        package = line.split("`")[1]
        if package == prefix or package.startswith(prefix + "/"):
            hits = [label for label, entries in profiles.items() if module + "/" + package in entries]
            print(f"{DOCS}/package-map.md:{number}", package, *hits)
    print("Direct import references outside the domain (all build tags, excluding tests)")
    qualified = f'"{module}/{prefix}'
    result = subprocess.run(
        ["git", "grep", "-l", "-F", "--untracked", "-e", qualified + '"', "-e", qualified + "/",
         "--", "cmd/*.go", "internal/*.go", ":!**/*_test.go", ":!" + prefix],
        stdout=subprocess.PIPE, text=True,
    )
    if result.returncode not in (0, 1):
        raise SystemExit(result.returncode)
    for directory in sorted({str(Path(p).parent) for p in result.stdout.splitlines()}):
        print(directory)


def version(program, *args):
    try:
        return output(program, *args).splitlines()[0]
    except (OSError, subprocess.CalledProcessError, IndexError):
        return "unavailable"


def tools(report):
    # Use the same local compiler policy as Make, including during discovery.
    os.environ.update(GOTOOLCHAIN="local", GOENV="off")
    go = next(line.split()[1] for line in lines("go.mod") if line.startswith("go "))
    # Keep project analyzers built by different Go versions side by side.
    isolated = Path.home() / ".local/share" / ("ardents-go" + go) / "bin"
    if isolated.is_dir() and not os.environ.get("GOBIN"):
        os.environ["GOBIN"] = str(isolated)
    if os.environ.get("GOBIN"):
        os.environ["PATH"] = os.environ["GOBIN"] + os.pathsep + os.environ["PATH"]
    ps = next(line.split("/download/v")[1].split("/")[0]
              for line in lines("scripts/diagnostics/install-powershell.sh") if "/download/v" in line)
    python = "python" if os.name == "nt" else "python3"
    candidates = {"go": [], "make": [], python: [], "pwsh": []}
    if os.environ.get("ARDENTS_POWERSHELL_ROOT"):
        candidates["pwsh"].append(Path(os.environ["ARDENTS_POWERSHELL_ROOT"]) / "bin")
    if sys.platform == "darwin":
        arch = "arm64" if platform.machine() == "arm64" else "amd64"
        cache = Path.home() / "go/pkg/mod/golang.org"
        candidates["go"].append(cache / f"toolchain@v0.0.1-go{go}.darwin-{arch}/bin")
        candidates["pwsh"].append(Path.home() / ".local/share" / ("ardents-powershell-" + ps) / "bin")
        for opt in (Path("/opt/homebrew/opt"), Path("/usr/local/opt")):
            candidates["make"].append(opt / "make/libexec/gnubin")
            candidates[python].extend(sorted(opt.glob("python@3.*/libexec/bin"), reverse=True))
    requirements = {
        "go": ("version", rf"^go version go{re.escape(go)} "),
        "make": ("--version", r"^GNU Make (4\.([2-9]|[1-9]\d+)|[5-9]\.)"),
        python: ("--version", r"^Python 3\.(1[1-9]|[2-9][0-9])\."),
        "pwsh": ("--version", rf"^PowerShell {re.escape(ps)}$"),
    }
    for program, (flag, pattern) in requirements.items():
        if re.match(pattern, version(program, flag)):
            continue
        for directory in candidates[program]:
            if re.match(pattern, version(str(directory / program), flag)):
                os.environ["PATH"] = str(directory) + os.pathsep + os.environ["PATH"]
                break
    if not report:
        return 0
    failed = False
    print("Local quick-check tools (resolved for scripts/dev.py make)")
    for program, (flag, pattern) in requirements.items():
        actual = version(program, flag)
        ok = re.match(pattern, actual)
        failed |= not ok
        print("OK" if ok else "FAIL", program, actual, shutil.which(program) or "")
    hooks = subprocess.run(["git", "config", "--get", "core.hooksPath"], capture_output=True, text=True)
    if hooks.stdout.strip() != ".githooks":
        print("WARN check hooks with bash scripts/install-git-hooks.sh")
    print(f"Check quality analyzers with {python} scripts/dev.py make tools-check")
    if failed:
        print(f"Need Go {go}, GNU Make >=4.2, Python >=3.11 and PowerShell {ps}. See CONTRIBUTING.md.")
    for artifact in (Path(".DS_Store"), Path(".playwright-mcp")):
        if artifact.is_file() or (artifact.is_dir() and any(artifact.iterdir())):
            print("FAIL move local artifacts outside the checkout before architecture tests", artifact)
            failed = True
    return int(failed)


def main():
    os.chdir(ROOT)
    sys.stdout.reconfigure(encoding="utf-8")
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("doctor", help="check local tool versions")
    task = commands.add_parser("context", help="show Git state, optionally read a GitHub issue")
    task.add_argument("--issue", type=int)
    task.add_argument("--base", default=BASE)
    task.add_argument("--handoff", action="store_true", help="append a template to stdout")
    info = commands.add_parser("domain", help="find owners, package rows and importers")
    info.add_argument("name", choices=sorted(p.name for p in Path("internal/domain").iterdir() if p.is_dir()))
    make = commands.add_parser("make", help="run Make with compatible tools on PATH")
    make.add_argument("targets", nargs="+")
    args = parser.parse_args()
    if args.command == "context":
        context(args)
    elif args.command == "domain":
        domain(args)
    elif args.command == "doctor":
        return tools(True)
    else:
        tools(False)
        return subprocess.call(["make", *args.targets])


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (OSError, subprocess.CalledProcessError, ValueError) as error:
        sys.exit(str(error))
