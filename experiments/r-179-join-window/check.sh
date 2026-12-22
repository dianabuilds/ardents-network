#!/usr/bin/env bash
# Run from an exported tree. Never patch the operator's checkout.
set -euo pipefail
test -f go.mod
test ! -e .git
test -z "$(git rev-parse --show-toplevel 2>/dev/null || true)"
experiment=experiments/r-179-join-window
git apply --unidiff-zero --check "$experiment/window.patch" "$experiment/peers.patch"
git apply --unidiff-zero "$experiment/window.patch" "$experiment/peers.patch"
cp "$experiment/window_test.go.in" internal/domain/route/channel/window_test.go
go test -count=1 ./internal/architecture -run '^TestRouteMigration(ImportIsolation|IsolationPolicy)$'
go test -race -count=1 -timeout=2m -run '^(TestWindow.*|TestJoinLimit(DataJoinALPNPinsBothSides|DataJoinClientOffersOnlyIsolatedALPN|SustainedDuplex|NestedStockSibling|NestedSustainedDuplex|RefillCycleNested|RefillSimultaneousNested|CancelSealsSelectedControl))$' \
  ./internal/domain/route/channel ./internal/domain/route/join/pairing ./internal/domain/route/transport/tls
