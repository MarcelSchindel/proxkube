#!/bin/bash
# Proxmox kernel is running → full Proxmox VE, storage for VMs, safe defaults.
set -e
export DEBIAN_FRONTEND=noninteractive LC_ALL=C
APT="apt-get -y -qq -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold"
@@FIX_BOOT@@

echo "Installing Proxmox VE"
echo "postfix postfix/main_mailer_type select No configuration" | debconf-set-selections
echo "iptables-persistent iptables-persistent/autosave_v4 boolean true" | debconf-set-selections
echo "iptables-persistent iptables-persistent/autosave_v6 boolean true" | debconf-set-selections
dpkg --configure -a
$APT install proxmox-ve postfix open-iscsi chrony thin-provisioning-tools iptables-persistent
# The enterprise repository needs a subscription; without one every apt update fails.
rm -f /etc/apt/sources.list.d/pve-enterprise.sources /etc/apt/sources.list.d/pve-enterprise.list /etc/apt/sources.list.d/ceph.sources
$APT remove linux-image-amd64 'linux-image-6.12*' os-prober >/dev/null 2>&1 || true
fix_boot
command -v pveversion

echo "Preparing the VM storage"
modprobe dm_thin_pool 2>/dev/null || true
if ! lvs vg0/data >/dev/null 2>&1; then
  lvcreate -y --type thin-pool -l 95%FREE -n data vg0
fi
for _ in $(seq 60); do pvesm status >/dev/null 2>&1 && break; sleep 2; done
pvesm status -storage local-lvm >/dev/null 2>&1 || pvesm add lvmthin local-lvm --vgname vg0 --thinpool data --content images,rootdir

echo "Closing what does not belong on the internet"
# rpcbind on a public address earns an abuse notice; nothing here uses it.
systemctl disable --now rpcbind.socket rpcbind.service >/dev/null 2>&1 || true
systemctl mask rpcbind.socket rpcbind.service >/dev/null 2>&1 || true
WAN=$(ip -4 route show default | awk '{for(i=1;i<=NF;i++) if($i=="dev") print $(i+1); exit}')
for t in iptables ip6tables; do
  $t -C INPUT -i "$WAN" -p tcp -m multiport --dports 111,3128 -j DROP 2>/dev/null || $t -A INPUT -i "$WAN" -p tcp -m multiport --dports 111,3128 -j DROP
done
echo "net.ipv4.ip_forward=1" > /etc/sysctl.d/99-proxkube.conf
sysctl -q -p /etc/sysctl.d/99-proxkube.conf
netfilter-persistent save >/dev/null 2>&1
# New disks are still being mirrored. Without a limit that takes most of their speed
# while the VMs are created. Not permanent: full speed again after three hours or a restart.
if grep -qE 'resync|recovery' /proc/mdstat 2>/dev/null; then
  max=$(cat /proc/sys/dev/raid/speed_limit_max)
  if echo 20000 > /proc/sys/dev/raid/speed_limit_max 2>/dev/null; then
    systemd-run --quiet --on-active=3h --unit=proxkube-raid-speed bash -c "echo $max > /proc/sys/dev/raid/speed_limit_max" 2>/dev/null ||
      echo "$max" > /proc/sys/dev/raid/speed_limit_max
  fi
fi
echo "ready" >> /etc/proxkube-hetzner
