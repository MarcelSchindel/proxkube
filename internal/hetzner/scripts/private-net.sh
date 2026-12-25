#!/bin/bash
# Joins this server to the private network of the cluster (Hetzner vSwitch).
# vmbr1 spans all servers. Each server is the gateway @@GATEWAY@@ for its own
# VMs, so the failure of one server never takes the internet from the others.
set -e
export DEBIAN_FRONTEND=noninteractive LC_ALL=C
WAN=$(ip -4 route show default | awk '{for(i=1;i<=NF;i++) if($i=="dev") print $(i+1); exit}')
PORT=vlan@@VLAN@@
command -v nft >/dev/null || apt-get -y -qq -o DPkg::Lock::Timeout=600 install nftables

# Requests for the gateway address stay on the server they come from.
cat > /etc/proxkube-gateway.nft <<EOS
table bridge proxkube
delete table bridge proxkube
table bridge proxkube {
  chain arp_forward {
    type filter hook forward priority 0;
    iifname "$PORT" ether type arp arp daddr ip @@GATEWAY@@ drop
    iifname "$PORT" ether type arp arp saddr ip @@GATEWAY@@ drop
    oifname "$PORT" ether type arp arp daddr ip @@GATEWAY@@ drop
  }
  chain arp_input {
    type filter hook input priority 0;
    iifname "$PORT" ether type arp arp daddr ip @@GATEWAY@@ drop
    iifname "$PORT" ether type arp arp saddr ip @@GATEWAY@@ drop
  }
  chain arp_output {
    type filter hook output priority 0;
    oifname "$PORT" ether type arp arp saddr ip @@GATEWAY@@ drop
  }
}
EOS

if ! grep -q "^iface $PORT " /etc/network/interfaces; then
  if grep -q '^iface vmbr1 ' /etc/network/interfaces; then
    echo "vmbr1 exists already – this server belongs to another cluster"; exit 1
  fi
  cat >> /etc/network/interfaces <<EOS

auto $PORT
iface $PORT inet manual
    vlan-raw-device $WAN
    mtu 1400

auto vmbr1
iface vmbr1 inet static
    address @@ADDRESS@@/24
    bridge-ports $PORT
    bridge-stp off
    bridge-fd 0
    mtu 1400
    pre-up nft -f /etc/proxkube-gateway.nft
    post-up ip addr replace @@GATEWAY@@/24 dev vmbr1
EOS
fi
ifup "$PORT"
ifup vmbr1
ip -4 addr show dev vmbr1 | grep -q '@@ADDRESS@@/' || { echo "vmbr1 did not get its address"; exit 1; }

# Corosync also uses the public addresses as a second path: only for the other servers.
iptables -N PROXKUBE-COROSYNC 2>/dev/null || iptables -F PROXKUBE-COROSYNC
for peer in @@PEERS_PUBLIC@@; do iptables -A PROXKUBE-COROSYNC -s "$peer" -j ACCEPT; done
iptables -A PROXKUBE-COROSYNC -j DROP
iptables -C INPUT -i "$WAN" -p udp --dport 5405:5412 -j PROXKUBE-COROSYNC 2>/dev/null || iptables -A INPUT -i "$WAN" -p udp --dport 5405:5412 -j PROXKUBE-COROSYNC
netfilter-persistent save >/dev/null 2>&1

[ -f /root/.ssh/id_rsa ] || ssh-keygen -q -t rsa -b 4096 -N '' -f /root/.ssh/id_rsa
echo "PK_HOSTKEY $(cut -d' ' -f1,2 /etc/ssh/ssh_host_ed25519_key.pub)"
echo "PK_PUBKEY $(cut -d' ' -f1,2 /root/.ssh/id_rsa.pub)"
