# Fixed funded JOIN horizon experiment

[R-179](../../docs/research/records/r-179-join-window.md) compares a single
engineering variant with the 256 KiB base at
`1f3d75b66761ff22914880da6efbde8e2f8256f7`. No production switch, downgrade,
runtime import or new dependency. Do not apply either patch to a checkout,
an installed tree or a different source version.

## Reproduce the local checks

With the repository's pinned Go toolchain and race prerequisites, from the
revision containing the experiment, use a fresh private export outside Git.

```sh
set -eu
export_dir=$(mktemp -d)
git archive HEAD | tar -xf - -C "$export_dir"
(cd "$export_dir" && bash experiments/r-179-join-window/check.sh)
```

Only `window.patch` changes the measured code. In an exact export it applies
with `git apply --unidiff-zero`. The private lab harness adds the same test
instrumentation to both profiles. Never mix executables between cohorts.
The inner TLS ALPN suffix `-data-join-x` has the same length as the normal
suffix. It is exclusive to this experiment. The initial request and result
still have two exact absolute ends, now 393216 each. Both the renewal
threshold and the classification storage derive from that one constant.

The local check adds `peers.patch` and `window_test.go.in` only to the export.
It checks the isolation policy, rejection of other protocols and ends,
one-byte budget deficits, credit wrap, the half-window boundary, the blocked
writer and its release, cancellation, sequential and simultaneous refills,
sustained duplex, a live Stock terminal and a surviving second Responder
child. The delayed-feedback test uses a longer transfer and more gated turns
to exercise simultaneous controls at the larger horizon. None of these
fixture changes go to the measurement machines. Other tests with fixed
256 KiB oracles still belong to the unchanged standard profile.

## Capacity constraints

For H = 393216 the maximum number of minimum charged frames is 23130.
Both levels together reserve 92520 bytes for one side's length records,
or 92702 shared for two with the two sets of 91 Interior returns. Each
credit ring needs 118 slots. The 4 MiB Prefix cap remains binding.

| Simultaneous claims including length records | Bytes | Headroom |
|---|---:|---:|
| Single side and Stock | 3885624 | 308680 |
| Two sides without Stock | 4008654 | 185650 |
| Two sides and Stock | 4213550 | -19246 |

The last case must refuse before OPEN. The test requests it explicitly
before trying two non-issuing sides. An issuing Source always requires its
protected Stock slot. The two-side test models a Responder with Stock
reserved separately on the issuing Source. No production fallback is added.
