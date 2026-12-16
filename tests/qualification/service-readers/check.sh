#!/bin/bash
set -euo pipefail
case "$1" in tcp-tls|quic) ;; *) exit 2;; esac
test -r /dev/kvm && test -w /dev/kvm || exit 2
python3 -B tests/qualification/service-readers/startup_test.py
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
payload=$scratch/payload
mkdir "$payload"
export CGO_ENABLED=0 GOARCH=amd64 GOOS=linux
go test -c -tags document_worker_installed -buildvcs=false -trimpath -o "$payload/endpoint.test" ./internal/domain/endpoint
go build -buildvcs=false -trimpath -o "$payload/worker" ./internal/application/filetransfer/worker
go build -buildvcs=false -trimpath -o "$payload/lifetime" ./cmd/ardents-worker-lifetime
cp packaging/document-worker/* "$payload/"
cp tests/qualification/service-readers/run.sh "$payload/"
echo "$1" >"$payload/carrier"
case "$2" in base|shared|provider) echo "$2" >"$payload/budget";; *) exit 2;; esac
(
    cd "$payload"
    python3 - <<'PY'
from pathlib import Path
import hashlib
import json

files = {
    "/usr/lib/ardents/text-worker-root/ardents-text": Path("worker"),
    "/usr/lib/ardents/worker-lifetime": Path("lifetime"),
    "/usr/share/polkit-1/rules.d/50-ardents-text.rules": Path("50-ardents-text.rules"),
}
for pattern in ("*.socket", "*@.service"):
    for unit in Path.cwd().glob(pattern):
        files["/etc/systemd/system/" + unit.name] = unit
if len(files) != 9:
    raise ValueError("unexpected worker artifact set")
pins = {key: hashlib.sha256(files[key].read_bytes()).hexdigest() for key in sorted(files)}
Path("manifest").write_text(json.dumps({"schema": "ardents-text-worker-artifact-v2",
                                        "files": pins}, separators=(",", ":")) + "\n")
PY
    sha256sum * > hashes
)
curl --fail --silent --show-error --location --output "$scratch/base.img" \
    https://cloud-images.ubuntu.com/releases/noble/release-20261213/ubuntu-24.04-server-cloudimg-amd64.img
status=0
python3 scripts/test-ubuntu-vm.py --image "$scratch/base.img" --accelerator kvm --mounted-payload --startup-marker VM_COHORT_STARTED \
    --sha256 ce8aacfc51dca2628edf87901336f21d0443bb9961d8523e727f33d76c2c77e2 \
    --utc 2026-12-15T08:03:00Z --timeout-seconds 2100 --payload "$payload" \
    --log "$scratch/serial" || status=$?
# A failed guest can stop before the test starts. Export only stage counts.
for stage in VM_PAYLOAD_LOAD_START VM_PAYLOAD_LOAD_READY VM_DRIVER_START VM_HASH_START VM_FILES_OK VM_COHORT_STARTED VM_COHORT_EXITED; do
    echo "$stage=$(grep -ac "^$stage" "$scratch/serial" || true)"
done
for indicator in 'KVM: entry failed' 'hardware error' 'KVM internal error' 'kvm run failed' 'soft lockup' 'kernel panic' 'hard LOCKUP' 'blocked for more than' 'I/O error' 'Out of memory'; do
    echo "$indicator=$(grep -aicF "$indicator" "$scratch/serial" || true)"
done
tr -d '\r' <"$scratch/serial" | grep -aEx 'SERVICE used=[0-9]+ held=[0-9]+|SERVICE capacity=[0-9]+ refused=[0-9]+ admitted=[0-9]+ denied=[0-9]+|SERVICE bounded=[0-9]+|SERVICE prepared=[0-9]+ published=[0-9]+ authenticated=[0-9]+ delivered=[0-9]+ joined=[0-9]+|SERVICE loopback=[0-9]+|SITE line=[0-9]+ count=[0-9]+|FAILURES (receiver|acceptedpeer|peer|closed|timed|localstop|reset|remote|refused|introduction|join|source|limit|authority|setup|request|terminal|capacity|timeout|worker|identity|absent|scope|events|attachment|cancelled|memory)=[0-9]+' || exit 1
exit "$status"
