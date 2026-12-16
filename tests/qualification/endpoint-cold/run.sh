#!/bin/bash
set -euo pipefail
trap 'echo "PAIR_ERROR $LINENO $?"' ERR
echo PAIR_DRIVER
test "$ARDENTS_DISPOSABLE_TEST_GUEST" = 1
test "$(cat /sys/class/dmi/id/product_name)" = 'Ardents UTC test guest'
test "$(stat -fc %T /sys/fs/cgroup)" = cgroup2fs
test ! -e /usr/lib/ardents && test ! -e /etc/ardents || exit 1
slot=$(cat slot)
case "$slot" in 1|2) ;; *) exit 2;; esac
device=$(ip -o link | awk -v mac="52:54:00:11:22:0$slot" 'index($0,mac){sub(/:$/, "", $2);print $2}')
ip link set "$device" up
ip addr add "192.0.2.$slot/30" dev "$device"
echo PAIR_NETWORK
if [ "$slot" = 2 ]; then
    install -d -m700 /root/.ssh
    install -m600 access.pub /root/.ssh/authorized_keys
    systemctl start ssh
    echo PUBLISHER_READY
    timeout 1800 bash -c 'until test -f /run/pair-finished; do sleep 1; done'
    journalctl -q --no-pager -u ardents-endpoint.service -o cat | grep -Ex 'COLD_(OPEN|CAUSE|SITE|LOSS|COLDSTART|RELAY|FORWARD) [0-9]+' || true
    exit 0
fi

sha256sum --quiet -c hashes
echo PAIR_HASHES
install -d -m700 /opt/distribution
install -m600 distribution/* /opt/distribution/
chmod 700 /opt/distribution/ardents-node-linux-amd64
export ARDENTS_AUTHORIZATION_DISTRIBUTION=/opt/distribution
ARDENTS_AUTHORIZATION_INVENTORY_SHA256=$(cat inventory.pin)
export ARDENTS_AUTHORIZATION_INVENTORY_SHA256
install -d /usr/lib/ardents/qualification
install -m555 ardents-next ardents-custody /usr/lib/ardents/qualification/
digest() { awk -v file="$1" '$2==file {print $1}' hashes; }
ARDENTS_XH_ENDPOINT_SHA256=$(digest ardents-next)
ARDENTS_XH_WORKER_SHA256=$(digest ardents-document-worker)
ARDENTS_XH_PARTICIPANT_SHA256=$(digest journey.test)
ARDENTS_XH_LIFETIME_SHA256=$(digest ardents-worker-lifetime)
ARDENTS_RECOVERY_CUSTODY_SHA256=$(digest ardents-custody)
export ARDENTS_XH_ENDPOINT_SHA256 ARDENTS_XH_WORKER_SHA256 ARDENTS_XH_PARTICIPANT_SHA256 ARDENTS_XH_LIFETIME_SHA256
export ARDENTS_RECOVERY_CUSTODY_SHA256 ARDENTS_RECOVERY_INSTANCE_SHA256=$ARDENTS_XH_ENDPOINT_SHA256
export ARDENTS_XH_BIND_HOST=192.0.2.1 ARDENTS_XH_PREBUILT_DIR="$PWD"
export ARDENTS_XH_PUBLISHER_SSH=root@192.0.2.2 ARDENTS_XH_SSH_KEY="$PWD/access"
chmod 600 access
peer() { ssh -i access -o BatchMode=yes -o ConnectTimeout=3 -o StrictHostKeyChecking=accept-new "$ARDENTS_XH_PUBLISHER_SSH" "$@"; }
for i in {1..60}; do
    if peer true; then break; fi
    sleep 1
done
peer true
echo PAIR_CONNECTED
finish() {
    journalctl -q --no-pager -u ardents-endpoint.service -o cat | grep -Ex 'COLD_(OPEN|CAUSE|SITE|LOSS|COLDSTART|RELAY|FORWARD) [0-9]+' || true
    peer touch /run/pair-finished
}
trap finish EXIT
peer "date -u -s @$(date +%s)" >/dev/null
python3 -B align.py
carrier=$(cat carrier)
case "$carrier" in tcp-tls|quic) ;; *) exit 2;; esac
echo READER_READY
read -r -t 900 signal </dev/ttyS1
test "$signal" = launch
echo COLD_START
./driver.test -test.timeout=24m -test.v -test.run="^TestNativeInstalledAutomaticAdmissionFile$/^ardents-carrier-$carrier-v2$"
