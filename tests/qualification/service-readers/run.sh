#!/bin/bash
set -euo pipefail
echo VM_DRIVER_START
test "$ARDENTS_DISPOSABLE_TEST_GUEST" = 1
test "$(cat /sys/class/dmi/id/product_name)" = 'Ardents UTC test guest'
test "$(uname -m)" = x86_64
test "$(stat -fc %T /sys/fs/cgroup)" = cgroup2fs
test ! -e /usr/lib/ardents
test ! -e /etc/ardents
echo VM_HASH_START
sha256sum --quiet -c hashes
echo VM_FILES_OK
ip -o link show up dev lo | grep -q LOOPBACK
ip -o -4 address show dev lo | grep -q ' inet 127[.]0[.]0[.]1/'
budget=$(cat budget)
case "$budget" in base|shared|provider) ;; *) exit 2;; esac
profile=$(cat carrier)
case "$profile" in tcp-tls|quic) ;; *) exit 2;; esac

useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin ardents-endpoint
install -Dm555 endpoint.test /usr/lib/ardents/qualification/execution-command.test
install -m555 lifetime /usr/lib/ardents/worker-lifetime
root=/usr/lib/ardents/text-worker-root
mkdir "$root"
mkdir -m555 "$root"/{dev,proc,sys,run,tmp,etc,root,usr,var,var/tmp}
install -m555 worker "$root/ardents-text"
chmod 0555 "$root"
install -m644 *.socket *@.service /etc/systemd/system/
install -m644 50-ardents-text.rules /usr/share/polkit-1/rules.d/
install -m644 ardents-worker-lifetime.conf /usr/lib/sysusers.d/
install -m644 ardents-text.conf /usr/lib/tmpfiles.d/
systemd-sysusers /usr/lib/sysusers.d/ardents-worker-lifetime.conf
systemd-tmpfiles --create /usr/lib/tmpfiles.d/ardents-text.conf
install -Dm644 manifest /etc/ardents/text-worker-artifact.json

unit=ardents-endpoint.service
program=/usr/lib/ardents/qualification/execution-command.test
pattern="^TestInstalledServiceReaders$/^ardents-carrier-$profile-v2$/^$budget$"
sed -e '/^ReadWritePaths=/d' \
    -e "s|^ExecStart=.*|ExecStart=$program -test.run=$pattern -test.parallel=64 -test.timeout=30m|" \
    "$unit" >"/run/systemd/system/$unit"
systemctl daemon-reload
systemctl restart polkit
loopback() {
    awk '$1=="lo:" {print $2+$10}' /proc/net/dev
}
baseline=$(loopback)
systemctl start "$unit"
echo VM_COHORT_STARTED
while systemctl is-active --quiet "$unit"; do sleep 2; done
traffic=$(( $(loopback) - baseline ))
echo "SERVICE loopback=$traffic"
echo VM_COHORT_EXITED
journalctl --sync
journalctl --no-pager -q -o cat -u "$unit" >/run/results
grep -Ex 'SERVICE used=[0-9]+ held=[0-9]+|SERVICE capacity=[0-9]+ refused=[0-9]+ admitted=[0-9]+ denied=[0-9]+|SERVICE bounded=[0-9]+|SERVICE prepared=[0-9]+ published=[0-9]+ authenticated=[0-9]+ delivered=[0-9]+ joined=[0-9]+' /run/results || true
count() {
    echo "FAILURES $1=$(grep -icE "$2" /run/results || true)"
}
# Count indications, never export arbitrary test or journal text.
awk 'match($0, /connection_installed_linux_test[.]go:[0-9]+:/) {
    split(substr($0,RSTART,RLENGTH),part,":"); hits[part[2]]++
}
END { for (n in hits) printf "SITE line=%d count=%d\n",n,hits[n] }' /run/results
count receiver 'original receiving join'
count acceptedpeer 'acceptedPeerOnly=true'
count peer 'peerOnly=true'
count closed 'closed=true|use of closed network connection'
count timed 'timeout=true|i/o timeout'
count localstop 'canceled=true'
count reset 'broken pipe|connection reset|stream canceled'
count remote 'application error|remote error'
count refused 'peer refused'
count introduction 'initial Introduction'
count join 'initial JOIN'
count source 'source|prefix'
count limit 'too many open files|resource temporarily unavailable'
count authority 'authority|invalid-input|not-current'
count setup 'genuine composed stream'
count request 'one original Text request'
count terminal 'Terminal controls'
count capacity 'budget-exhausted'
count timeout 'timeout|deadline|expired'
count worker 'document worker'
count identity 'cleanup invocation changed'
count absent 'cleanup invocation is unavailable'
count scope 'cgroup cleanup did not complete'
count events 'cgroup observation|cgroup pin|cgroup population'
count attachment 'attachment|unexpected worker'
count cancelled 'context canceled'
count memory 'out of memory|oom-kill'
test "$(systemctl show --value -p Result "$unit")" = success
grep -qx PASS /run/results
grep -qx 'SERVICE prepared=64 published=64 authenticated=64 delivered=64 joined=64' /run/results
if [ "$budget" = provider ]; then
    grep -qx "SERVICE used=$traffic held=0" /run/results
    grep -qx 'SERVICE capacity=6400 refused=0 admitted=128 denied=0' /run/results
fi
