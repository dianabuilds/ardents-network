# Who covers a packet between submission and measurement?

The hypothesis is that a single owner of **every** submission can take
the physical liability before queueing. A later interface observation
then moves that amount from outstanding to measured exactly once.
Reject for any gap, double charge, timer refund, release after an uncertain
write, inability of independent work to proceed with room available, or
acceptance over the watermark. A bypassing sender is a negative control.
This is a disposable Linux experiment on a closed link.

## Run

Use the clean product checkout 67f622c2a573dc8078936138a41ae31076e75f7b
as working directory. Set PROBE to the absolute path of this directory
in the research checkout. Use Python 3.9+, Go 1.27.5 and an empty
temporary directory outside the repository. Run the model with asserts
enabled. Build both cases independently.

```sh
python3 -B "$PROBE/transfer.py"
python3 -B "$PROBE/build.py" shadow
python3 -B "$PROBE/build.py" ledger
```

Each build prints a new temporary stand directory. Only ledger overlays
the two Hosting implementation files. It selects a separate laboratory
schema, verifies outstanding sums and moves observed costs out of the
corresponding directional coverage. Review the generated source one
level above the printed directory. No production roots are used.

For each printed directory prepare a disposable verification snapshot
outside the project with only its contents. Inspect the diff and hashes.
Use the [stand workflow](../../../scripts/standctl/README.md) from the
product checkout. Select a compatible free stand with a private network
namespace containing only lo. Run the following with SNAPSHOT set to the
reviewed snapshot. Never run these scripts in the host network namespace.

```sh
scripts/standctl/standctl doctor --service network
scripts/standctl/standctl run --repo "$SNAPSHOT" --ref HEAD --service network --owner r179-link -- sh run.sh
scripts/standctl/standctl status
```

Expect a successful baseline and delayed run, explicit execution of
TestUncoveredSender in shadow, and TestQueueLate, TestQueueReady,
TestQueueCrash and TestQueueInterruptedBatch in ledger. Check release.
The test programs run as UID 10001. Only the isolated container sets
netem. The existing diagnostic image had Go 1.27.4. The binaries were
cross-compiled locally with Go 1.27.5 and verified on the stand.

## Results and disposition

The model explores 125 states and 300 crash cuts. The shadow case
reproduced 954 bytes of excess room with one untracked sender. With
full coverage, 2,456 bytes survived final sender close in the ledger
case and the 1 MiB watermark held exactly across late delivery. Losing
a 16-datagram group after one send stranded 36,840 bytes. Prefer submitting
already prepared work without waiting for a group. See the
[measurements and assumptions](../../../docs/research/records/r-179-transfer-funding.md#physical-accounting-before-queueing).
No ordinary interface, per-packet tariff, production format or batch
size is selected. The owner serializes the send loop. Do not reuse the
fixture as a concurrent kernel adapter.
