#!/bin/bash
# Debian 13 → Proxmox kernel. The server reboots into it afterwards.
set -e
export DEBIAN_FRONTEND=noninteractive LC_ALL=C
APT="apt-get -y -qq -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold"
. /etc/os-release
[ "$VERSION_CODENAME" = trixie ] || { echo "expected Debian 13 (trixie), found $PRETTY_NAME"; exit 1; }

IP=$(ip -4 route get 1.1.1.1 | awk '{for(i=1;i<=NF;i++) if($i=="src") print $(i+1); exit}')
WAN=$(ip -4 route show default | awk '{for(i=1;i<=NF;i++) if($i=="dev") print $(i+1); exit}')
# Proxmox wants its hostname to resolve to the real address
sed -i "/[[:space:]]$(hostname -s)\([[:space:]]\|$\)/d" /etc/hosts
echo "$IP $(hostname -s).proxkube.internal $(hostname -s)" >> /etc/hosts

# Another kernel may name the network card differently, and the server would be
# unreachable. Pin the current name to the card's address.
MAC=$(cat "/sys/class/net/$WAN/address")
printf '[Match]\nMACAddress=%s\nType=ether\n\n[Link]\nName=%s\n' "$MAC" "$WAN" > /etc/systemd/network/10-proxkube-wan.link

command -v curl >/dev/null || { apt-get update -qq; $APT install curl ca-certificates; }
echo "Adding the Proxmox package source"
curl -fsSL --retry 5 https://enterprise.proxmox.com/debian/proxmox-archive-keyring-trixie.gpg -o /usr/share/keyrings/proxmox-archive-keyring.gpg
cat > /etc/apt/sources.list.d/pve-install-repo.sources <<'EOS'
Types: deb
URIs: http://download.proxmox.com/debian/pve
Suites: trixie
Components: pve-no-subscription
Signed-By: /usr/share/keyrings/proxmox-archive-keyring.gpg
EOS
apt-get update -qq
echo "Updating Debian"
$APT full-upgrade
echo "Installing the Proxmox kernel"
$APT install proxmox-default-kernel
@@FIX_BOOT@@
fix_boot
