set -eu
cd /source
test "$(ls /sys/class/net)" = lo
sha256sum -c hashes
probe() {
 setpriv --reuid=10001 --regid=10001 --clear-groups env HOME=/tmp /source/ledger -test.timeout=6m -test.v -test.run="$1"
}
echo baseline
probe '^TestQueue(Progress|Ready|Batch|InterruptedBatch|Crash|Refusal)$'
tc qdisc add dev lo root netem delay 10ms
trap 'tc qdisc del dev lo root' EXIT
echo delayed
probe '^TestQueue(Progress|Batch|Ready)$'
tc -s qdisc show dev lo
tc qdisc change dev lo root netem delay 250ms
probe '^TestQueueLate$'
tc qdisc del dev lo root
trap - EXIT
echo finished
