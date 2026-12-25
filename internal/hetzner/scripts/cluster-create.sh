#!/bin/bash
# First server: creates the Proxmox cluster and lets the others join.
set -e
@@CFS_READY@@
if [ -f /etc/pve/corosync.conf ]; then
  echo "cluster exists already"
else
  pvecm create '@@NAME@@' --link0 '@@ADDRESS@@' --link1 '@@PUBLIC@@'
fi
for _ in $(seq 60); do pvecm status 2>/dev/null | grep -q '^Quorate: *Yes' && ok=1 && break; sleep 2; done
[ "$ok" = 1 ] || { echo "the cluster has no quorum"; exit 1; }
cfs_ready
while read -r key; do
  [ -z "$key" ] || grep -qF "$key" /root/.ssh/authorized_keys || echo "$key" >> /root/.ssh/authorized_keys
done <<'EOS'
@@KEYS@@
EOS
# Copy VMs between the servers through the private network
grep -q '^migration:' /etc/pve/datacenter.cfg 2>/dev/null || echo 'migration: secure,network=@@HOST_NET@@' >> /etc/pve/datacenter.cfg
