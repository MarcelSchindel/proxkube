#!/bin/bash
# Every other server: joins the Proxmox cluster of the first one.
set -e
quorate() { pvecm status 2>/dev/null | grep -q '^Quorate: *Yes'; }
if [ -f /etc/corosync/corosync.conf ]; then
  grep -q 'cluster_name: @@NAME@@$' /etc/corosync/corosync.conf || { echo "this server belongs to another Proxmox cluster"; exit 1; }
  for _ in $(seq 60); do quorate && { echo "already a member"; exit 0; }; sleep 2; done
  echo "an earlier attempt to join was interrupted – set this server up again with --reinstall"; exit 1
fi
touch /root/.ssh/known_hosts
grep -qF '@@FIRST@@ @@FIRST_KEY@@' /root/.ssh/known_hosts || echo '@@FIRST@@ @@FIRST_KEY@@' >> /root/.ssh/known_hosts
timeout 600 pvecm add '@@FIRST@@' --use_ssh 1 --link0 '@@ADDRESS@@' --link1 '@@PUBLIC@@' </dev/null
for _ in $(seq 60); do quorate && exit 0; sleep 2; done
echo "joined, but the cluster has no quorum"; exit 1
