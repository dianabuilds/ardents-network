# Dedicated Node Carrier

[R-173](../../docs/research/records/r-173-node-carrier-data.md) measures whether
the layered ARDP queue and credit round trip limit a paid Node leg. The A arm
uses the maintained Node Carrier. The B arm puts the same bounded BYTES and
EOF records directly over an authenticated dedicated Carrier. A real signed
State observes every admitted input and output. Each arm is bracketed by
direct runs on the same protected Carrier. Payload size and SHA-256 are checked
in each run. The comparison orders the arms A/B/B/A for each Carrier.

Run with the registered Go toolchain on Linux or macOS. The source templates
are copied to a temporary fixture outside the repository.

```sh
python3 experiments/r-173-node-carrier-data/run.py -v
python3 experiments/r-173-node-carrier-data/run.py -race -run '^TestDedicatedCarrierRechecksSignedStateAfterIO$'
```

The default size is 33 MiB. Set `ARDENTS_DEDICATED_PROBE_BYTES=8388608` for
the physical Linux case. That case ran in the existing disposable diagnostics
network namespace with `netem delay 12ms rate 500mbit limit 1000` on loopback.
Use the same link, including fixed 64 KiB QUIC stream and connection flow
windows, for each arm and its controls. Keep before/after, cross-arm drift,
original observation count, emitted BYTES/CREDIT count and actual termination.
Discard the normalized claim for a control pair beyond 10% drift.

The late-State test withholds the final byte during physical input, removes
the real retained State's clock evidence and confirms refusal before
publication or debit. The experiment covers one admitted hop at a time with
fixture-provided local admission. A complete paid Route still needs its
original Node/role identities, Admission/Hosting effects, competing siblings,
aggregated physical buffer budgets and joined cleanup evidence. The experiment
format and its ALPN belong only to this fixture.
