#!/bin/bash
# One clean build per runner. All outputs stay in its disposable directory.
set -euo pipefail
out=$1
mkdir -m700 "$out"
export CGO_ENABLED=0 GOARCH=amd64 GOOS=linux
flags=(-trimpath -buildvcs=false -ldflags=-w)
probe_flags=()
if [ "${PROBE:-false}" = true ]; then
    probe=$(mktemp -d)
    trap 'rm -rf -- "$probe"' EXIT
    python3 -B tests/qualification/endpoint-cold/diagnose.py "$probe"
    probe_flags=(-overlay="$probe/probe.json")
    go build "${flags[@]}" -overlay="$probe/probe.json" -o "$out/ardents-next" ./cmd/ardents-next
else
    go build "${flags[@]}" -o "$out/ardents-next" ./cmd/ardents-next
fi
for app in ardents-custody ardents-worker-lifetime; do
    go build "${flags[@]}" -o "$out/$app" "./cmd/$app"
done
go build "${flags[@]}" -o "$out/ardents-document-worker" ./internal/application/filetransfer/worker
for target in driver:internal/domain/endpoint journey:tests/e2e/endpointinstalled; do
    go test -c "${flags[@]}" "${probe_flags[@]}" -tags=endpoint_pair_native,document_worker_installed -o "$out/${target%:*}.test" "./${target#*:}"
done
cp go.mod internal/host/systemd/infrastructure.service.in "$out/"
ARDENTS_PAIR_FIXTURE_DIR="$out" go test -tags endpoint_pair_native -count=1 -run '^TestColdPairDistribution$' ./tests/releasefixture
(
    cd "$out"
    test "$(sha256sum distribution/infrastructure-enrollment.json | cut -c1-64)" = "$(cat inventory.pin)"
    cmp ardents-next distribution/ardents-node-linux-amd64
    sha256sum *.test ardents-* inventory.pin >hashes
)
