#!/usr/bin/env python3
"""Run the opt-in Node Carrier comparison from temporary source."""

import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile


def main():
    experiment = Path(__file__).resolve().parent
    repo = experiment.parents[1]
    with tempfile.TemporaryDirectory(prefix="ardents-node-carrier-") as work:
        scratch = Path(work)
        for name in ("carrier_test.go", "quic_test.go"):
            shutil.copyfile(experiment / f"{name}.in", scratch / name)
        shutil.copyfile(repo / "go.sum", scratch / "go.sum")
        module = (experiment / "go.mod.in").read_text(encoding="utf-8")
        module = module.replace("@REPO@", json.dumps(str(repo)))
        module = module.replace("@QUIC@", json.dumps(str(repo / "third_party" / "quic-go")))
        (scratch / "go.mod").write_text(module, encoding="utf-8")
        command = ["go", "test", "-mod=readonly", "-count=1", "-timeout=195s", *sys.argv[1:], "."]
        return subprocess.run(command, cwd=scratch, check=False).returncode


if __name__ == "__main__":
    raise SystemExit(main())
