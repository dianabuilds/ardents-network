set -eu
cd /source
test "$(ls /sys/class/net)" = lo
sha256sum -c hashes
probe() {
 setpriv --reuid=10001 --regid=10001 --clear-groups env HOME=/tmp R179_DELAY="$1" /source/whole -test.v -test.timeout=60s -test.run="$2"
}
echo baseline
probe no '^TestWholeLink$'
tc qdisc add dev lo root netem delay 10ms
trap 'tc qdisc del dev lo root' EXIT
echo delayed
probe yes '^TestWholeLink$'
tc -s qdisc show dev lo
tc qdisc change dev lo root netem delay 250ms
probe yes '^TestUncoveredSender$'
tc qdisc del dev lo root
trap - EXIT
echo finished
