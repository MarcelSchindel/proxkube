# /etc/pve takes no changes until its own service has seen the quorum, a moment
# after corosync reports it. Proxmox checks the same bit (PVE::Cluster::check_cfs_quorum);
# test -w is always true for root.
cfs_ready() {
  for _ in $(seq 60); do
    case "$("$@" stat -c %A /etc/pve/local 2>/dev/null)" in ??w*) return 0;; esac
    sleep 2
  done
  echo "/etc/pve stays read-only"; return 1
}
