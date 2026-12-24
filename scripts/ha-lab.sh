#!/usr/bin/env bash
# shellcheck disable=SC1111  # deutsche Anführungszeichen in Meldungen sind gewollt
# ha-lab.sh — Wegwerf-Testlabor für hochverfügbare proxkube-Cluster auf EINEM gemieteten Server.
#
# Baut auf einem Proxmox-Host (z. B. Hetzner Serverbörse, Scaleway Elastic Metal) einen kompletten
# Proxmox-Cluster aus verschachtelten VMs:
#
#   äußerer Proxmox (dieser Server)
#   └─ vmbr1  10.10.10.0/24 (NAT ins Internet, über Tailscale vom PC erreichbar)
#      ├─ pve1  10.10.10.11  Proxmox VE  ┐
#      ├─ pve2  10.10.10.12  Proxmox VE  ├─ ein Proxmox-Cluster „halab“
#      ├─ pve3  10.10.10.13  Proxmox VE  ┘  (bei --nodes 2 nur pve1+pve2)
#      └─ pi    10.10.10.50  Ubuntu      ← nur bei --nodes 2: „Raspberry Pi“ für QDevice + dritte Control-Plane
#
# Danach in proxkube Desktop: Einrichtung → Host 10.10.10.11 (root) → Hochverfügbarkeit.
# Einen Host-Ausfall simulierst du, indem du hier „qm stop 802“ ausführst.
#
# Aufruf (als root auf dem äußeren Proxmox):
#   ./ha-lab.sh --key "ssh-ed25519 AAAA… proxkube-desktop"   [--nodes 3|2] [--mem 18432] [--cores 4] [--disk 120]
#               [--tailscale-authkey tskey-…] [--iso-url https://…/proxmox-ve_9.1-1.iso]
#   ./ha-lab.sh --destroy        # alle Lab-VMs löschen (der Server selbst bleibt)
#
# Den öffentlichen Schlüssel von proxkube Desktop findest du unter Einrichtung bzw. Einstellungen
# (%APPDATA%\ProxkubeDesktop\id_proxkube.pub).
#
# Auf einem frischen Debian 13 (Hetzner installimage) installiert das Skript zuerst Proxmox VE:
# einmal ausführen → Neustart → erneut ausführen.

set -Eeuo pipefail
trap 'echo "!! Abbruch in Zeile $LINENO (Exit-Code $?) – bitte diese Ausgabe melden" >&2' ERR

NODES=3
MEM=""                # MB je Proxmox-VM (Standard: aus dem freien RAM berechnet)
CORES=""              # vCPU je Proxmox-VM (Standard: alle Threads des Servers)
DISK=120              # GB je Proxmox-VM (dünn belegt)
KEY=""
TS_AUTHKEY=""
ISO_URL=""
DESTROY=0
NET=10.10.10
BRIDGE=vmbr1
VMID_BASE=800         # pve1 = 801 …, pi = 850
PI_VMID=850
CLUSTER=halab
WORK=/root/ha-lab
STATE=$WORK/credentials.txt

log()  { printf '\033[1;32m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m!!\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31mFEHLER:\033[0m %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --nodes) NODES="$2"; shift 2 ;;
    --mem) MEM="$2"; shift 2 ;;
    --cores) CORES="$2"; shift 2 ;;
    --disk) DISK="$2"; shift 2 ;;
    --key) KEY="$2"; shift 2 ;;
    --tailscale-authkey) TS_AUTHKEY="$2"; shift 2 ;;
    --iso-url) ISO_URL="$2"; shift 2 ;;
    --destroy) DESTROY=1; shift ;;
    -h|--help) sed -n '2,30p' "$0"; exit 0 ;;
    *) die "unbekannte Option: $1 (siehe --help)" ;;
  esac
done

[ "$(id -u)" = 0 ] || die "bitte als root ausführen"
case "$NODES" in 2|3) ;; *) die "--nodes muss 2 oder 3 sein" ;; esac
mkdir -p "$WORK"
chmod 700 "$WORK"

# ── 0 · Proxmox VE auf Debian 13 installieren (nur falls noch nicht vorhanden) ─────────────────

# Die Proxmox-Pakete ziehen grub-efi-amd64 nach und verdrängen dabei grub-pc. Startet der Rechner per BIOS
# (z. B. ältere Hetzner-Server), bootet er danach nicht mehr – also grub-pc zurückholen und auf alle Platten schreiben.
fix_bios_grub() {
  if [ -d /sys/firmware/efi ]; then
    update-grub >/dev/null 2>&1 || true
    return
  fi
  log "BIOS-Start erkannt – installiere den BIOS-Bootloader (grub-pc) auf alle Platten"
  local disks
  disks=$(lsblk -dpno NAME,TYPE | awk '$2=="disk"{print $1}')
  echo "grub-pc grub-pc/install_devices multiselect $(echo "$disks" | paste -sd, - | sed 's/,/, /g')" | debconf-set-selections
  DEBIAN_FRONTEND=noninteractive apt-get install -y -qq grub-pc
  for d in $disks; do
    grub-install "$d" || die "grub-install $d schlug fehl – NICHT neu starten, Ausgabe prüfen"
  done
  update-grub
}

install_proxmox_on_debian() {
  . /etc/os-release
  [ "${VERSION_CODENAME:-}" = trixie ] || die "kein Proxmox gefunden und kein Debian 13 (trixie) – bitte Proxmox VE 9 oder Debian 13 installieren"
  local ip
  ip=$(ip -4 route get 1.1.1.1 | awk '{for(i=1;i<=NF;i++) if($i=="src") print $(i+1); exit}')
  # Proxmox verlangt, dass der Hostname auf die öffentliche Adresse auflöst
  if ! getent hosts "$(hostname)" | grep -q "$ip"; then
    sed -i "/[[:space:]]$(hostname)\([[:space:]]\|$\)/d" /etc/hosts
    echo "$ip $(hostname -f 2>/dev/null || hostname) $(hostname)" >> /etc/hosts
  fi
  if ! uname -r | grep -q pve; then
    log "Debian 13 erkannt – richte die Proxmox-Paketquelle ein und installiere den Proxmox-Kernel"
    curl -fsSL https://enterprise.proxmox.com/debian/proxmox-archive-keyring-trixie.gpg -o /usr/share/keyrings/proxmox-archive-keyring.gpg
    cat > /etc/apt/sources.list.d/pve-install-repo.sources <<EOF
Types: deb
URIs: http://download.proxmox.com/debian/pve
Suites: trixie
Components: pve-no-subscription
Signed-By: /usr/share/keyrings/proxmox-archive-keyring.gpg
EOF
    apt-get update -qq
    DEBIAN_FRONTEND=noninteractive apt-get full-upgrade -y -qq
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq proxmox-default-kernel
    fix_bios_grub
    log "Proxmox-Kernel installiert. Bitte jetzt neu starten (reboot) und das Skript danach mit denselben Optionen erneut ausführen."
    exit 0
  fi
  log "Installiere Proxmox VE"
  echo "postfix postfix/main_mailer_type select No configuration" | debconf-set-selections
  DEBIAN_FRONTEND=noninteractive apt-get install -y -qq proxmox-ve postfix open-iscsi chrony
  DEBIAN_FRONTEND=noninteractive apt-get remove -y -qq linux-image-amd64 'linux-image-6.12*' os-prober >/dev/null 2>&1 || true
  fix_bios_grub
  log "Proxmox VE installiert – Weboberfläche: https://$ip:8006"
}

command -v pveversion >/dev/null || install_proxmox_on_debian
command -v qm >/dev/null || die "qm nicht gefunden – ist das ein Proxmox-Host?"

# ── --destroy ────────────────────────────────────────────────────────────────────────────────

if [ "$DESTROY" = 1 ]; then
  for id in $(seq $((VMID_BASE + 1)) $((VMID_BASE + 3))) $PI_VMID; do
    if qm status "$id" >/dev/null 2>&1; then
      log "Lösche VM $id"
      qm stop "$id" --skiplock 1 >/dev/null 2>&1 || true
      qm destroy "$id" --purge 1 --destroy-unreferenced-disks 1
    fi
  done
  rm -f /var/lib/vz/template/iso/ha-lab-pve*.iso
  log "Labor gelöscht. Netz ($BRIDGE) und Tailscale bleiben; der Server kann jetzt gekündigt werden."
  exit 0
fi

[ -n "$KEY" ] || die "--key fehlt: der öffentliche SSH-Schlüssel von proxkube Desktop (ssh-ed25519 …)"
case "$KEY" in ssh-*|ecdsa-*) ;; *) die "--key sieht nicht wie ein öffentlicher SSH-Schlüssel aus" ;; esac

# ── 1 · Prüfungen ───────────────────────────────────────────────────────────────────────────

grep -qE 'vmx|svm' /proc/cpuinfo || die "die CPU bietet keine Virtualisierung (vmx/svm) – auf einem Cloud-Server geht das Labor nicht, es braucht echte Hardware"
THREADS=$(nproc)
TOTAL_MB=$(awk '/MemTotal/{print int($2/1024)}' /proc/meminfo)
AVAIL_MB=$(awk '/MemAvailable/{print int($2/1024)}' /proc/meminfo)
PI_MB=0
[ "$NODES" = 2 ] && PI_MB=3072
# Bei einem erneuten Lauf belegen die Labor-VMs schon RAM – der zählt als frei, sonst passt die Rechnung nicht mehr.
if command -v qm >/dev/null; then
  for id in $(seq $((VMID_BASE + 1)) $((VMID_BASE + 3))) "$PI_VMID"; do
    if qm status "$id" 2>/dev/null | grep -q running; then
      AVAIL_MB=$(( AVAIL_MB + $(qm config "$id" | awk '/^memory:/{print $2}') ))
    fi
  done
fi
if [ -z "$MEM" ]; then
  # alles Freie bis auf 2 GB Reserve für den äußeren Proxmox verteilen, höchstens 32 GB je Host
  MEM=$(( (AVAIL_MB - 2048 - PI_MB) / NODES / 1024 * 1024 ))
  [ "$MEM" -gt 32768 ] && MEM=32768
fi
[ -n "$CORES" ] || CORES=$THREADS
[ "$MEM" -ge 12288 ] || die "zu wenig RAM: je Proxmox-VM wären nur $MEM MB frei (mindestens 12 GB nötig, Server hat $TOTAL_MB MB)"
log "Server: $THREADS Threads, $TOTAL_MB MB RAM → $NODES Proxmox-VMs mit je $CORES vCPU, $MEM MB RAM, $DISK GB Platte$([ "$NODES" = 2 ] && echo ", dazu 1 Ubuntu-VM als „Raspberry Pi“")"

# ── 2 · verschachtelte Virtualisierung ──────────────────────────────────────────────────────

nested_on() {
  local f
  for f in /sys/module/kvm_intel/parameters/nested /sys/module/kvm_amd/parameters/nested; do
    [ -f "$f" ] && grep -qiE '^(1|y)' "$f" && return 0
  done
  return 1
}
if ! nested_on; then
  log "Schalte verschachtelte Virtualisierung ein"
  if grep -q vmx /proc/cpuinfo; then mod=kvm_intel; else mod=kvm_amd; fi
  echo "options $mod nested=1" > /etc/modprobe.d/ha-lab-nested.conf
  if [ -z "$(qm list 2>/dev/null | awk 'NR>1 && $3=="running"')" ]; then
    modprobe -r "$mod" && modprobe "$mod"
  fi
  nested_on || die "verschachtelte Virtualisierung ist noch aus – bitte neu starten und das Skript erneut ausführen"
fi

# ── 3 · internes Netz mit NAT ────────────────────────────────────────────────────────────────

if ! ip link show "$BRIDGE" >/dev/null 2>&1; then
  WAN=$(ip -4 route show default | awk '{print $5; exit}')
  log "Lege $BRIDGE ($NET.1/24, NAT über $WAN) an"
  cat >> /etc/network/interfaces <<EOF

# ha-lab: internes Netz der Labor-VMs (NAT ins Internet)
auto $BRIDGE
iface $BRIDGE inet static
	address $NET.1/24
	bridge-ports none
	bridge-stp off
	bridge-fd 0
	post-up   echo 1 > /proc/sys/net/ipv4/ip_forward
	post-up   iptables -t nat -A POSTROUTING -s '$NET.0/24' -o $WAN -j MASQUERADE
	post-down iptables -t nat -D POSTROUTING -s '$NET.0/24' -o $WAN -j MASQUERADE
EOF
  ifreload -a 2>/dev/null || ifup "$BRIDGE"
fi
ip link show "$BRIDGE" >/dev/null 2>&1 || die "$BRIDGE ließ sich nicht anlegen"

# DNS auf dem Gateway wie bei einem Heimrouter: VMs, die das Gateway als Nameserver bekommen, lösen sonst nichts auf
if [ ! -f /etc/dnsmasq.d/ha-lab.conf ]; then
  log "Richte DNS auf $NET.1 ein (dnsmasq)"
  DEBIAN_FRONTEND=noninteractive apt-get install -y -qq dnsmasq >/dev/null
  cat > /etc/dnsmasq.d/ha-lab.conf <<EOF
interface=$BRIDGE
bind-interfaces
no-resolv
server=1.1.1.1
server=8.8.8.8
EOF
  systemctl restart dnsmasq
fi

# ── 4 · Speicher, Schlüssel, Passwort ───────────────────────────────────────────────────────

STORAGE=$(pvesm status -content images 2>/dev/null | awk 'NR>1 && $3=="active" && ($2=="lvmthin"||$2=="zfspool") {print $1; exit}')
FMT=""
if [ -z "$STORAGE" ]; then
  STORAGE=$(pvesm status -content images 2>/dev/null | awk 'NR>1 && $3=="active" {print $1; exit}')
  FMT=",format=qcow2"
fi
[ -n "$STORAGE" ] || die "kein Proxmox-Speicher für VM-Platten gefunden"
# Wegwerf-Labor: Schreibcache des Hosts nutzen (fsync wird nicht bis auf die Platte durchgereicht). Ohne das sind
# etcd und die doppelt verschachtelten Installationen auf Festplatten (HDD) so langsam, dass der Cluster wackelt.
# Ein hartes „qm stop“ verliert dabei nichts – die Daten liegen im Seitencache des Hosts, nicht in der VM.
FMT="$FMT,cache=unsafe,discard=on"
# Frisch installierte Software-RAIDs gleichen sich stundenlang ab und bremsen die Platten – im Wegwerf-Labor unnötig.
if grep -qE 'resync|recovery' /proc/mdstat 2>/dev/null; then
  log "RAID-Abgleich läuft – bremse ihn auf ein Minimum, damit die VMs die Platten bekommen"
  echo 1000 > /proc/sys/dev/raid/speed_limit_max
fi
# Lagert der Host Speicher der Proxmox-VMs aus, schickt KVM ihnen „asynchrone Seitenfehler“; der verschachtelte
# Proxmox-Kernel stürzt daran ab („KERNEL PANIC – Host injected async #PF in kernel mode“). Kaum noch auslagern:
echo 'vm.swappiness = 1' > /etc/sysctl.d/90-ha-lab.conf
sysctl -q -p /etc/sysctl.d/90-ha-lab.conf
if lsblk -dno ROTA 2>/dev/null | grep -q 1; then
  log "Hinweis: Festplatten (HDD) erkannt – das Labor läuft, aber spürbar langsamer als auf SSDs"
fi
log "VM-Platten auf Speicher „$STORAGE“"

[ -f /root/.ssh/id_ed25519 ] || ssh-keygen -q -t ed25519 -N '' -f /root/.ssh/id_ed25519
HOSTKEY=$(cat /root/.ssh/id_ed25519.pub)
if [ -f "$STATE" ] && grep -q '^root-password=' "$STATE"; then
  ROOTPW=$(sed -n 's/^root-password=//p' "$STATE")
else
  ROOTPW=$(openssl rand -base64 32 | tr -dc 'A-Za-z0-9' | cut -c1-20)
  printf 'root-password=%s\n' "$ROOTPW" > "$STATE"
  chmod 600 "$STATE"
fi
PWHASH=$(openssl passwd -6 "$ROOTPW")

SSH=(ssh -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=5)

# ── 5 · Proxmox-ISO mit Antwortdatei je Host ────────────────────────────────────────────────

# Enterprise-Quellen ohne Abo liefern nur 401 – abschalten (die freie Quelle ist eingerichtet).
for f in /etc/apt/sources.list.d/pve-enterprise.sources /etc/apt/sources.list.d/ceph.sources; do
  [ -f "$f" ] && mv "$f" "$WORK/$(basename "$f").aus"
done
if ! command -v proxmox-auto-install-assistant >/dev/null || ! command -v xorriso >/dev/null; then
  log "Installiere proxmox-auto-install-assistant und xorriso"
  apt-get update -qq || warn "apt-get update meldet Fehler (Enterprise-Quelle ohne Abo?) – versuche es trotzdem"
  DEBIAN_FRONTEND=noninteractive apt-get install -y -qq proxmox-auto-install-assistant xorriso
fi
ISO_DIR=/var/lib/vz/template/iso
mkdir -p "$ISO_DIR"
if [ -z "$ISO_URL" ]; then
  latest=$(curl -fsSL https://enterprise.proxmox.com/iso/ | grep -o 'proxmox-ve_[0-9.]*-[0-9]*\.iso' | sort -uV | tail -1 || true)
  [ -n "$latest" ] || latest=proxmox-ve_9.1-1.iso
  ISO_URL=https://enterprise.proxmox.com/iso/$latest
fi
BASE_ISO=$WORK/$(basename "$ISO_URL")
if [ ! -s "$BASE_ISO" ]; then
  log "Lade $(basename "$ISO_URL")"
  curl -fL --progress-bar -o "$BASE_ISO.part" "$ISO_URL"
  mv "$BASE_ISO.part" "$BASE_ISO"
fi

make_iso() { # $1 = Nummer
  local i=$1 answer=$WORK/answer-pve$1.toml iso=$ISO_DIR/ha-lab-pve$1.iso
  [ -s "$iso" ] && return 0
  cat > "$answer" <<EOF
[global]
keyboard = "de"
country = "de"
fqdn = "pve$i.$CLUSTER.internal"
mailto = "root@$CLUSTER.invalid"
timezone = "Europe/Berlin"
root-password-hashed = "$PWHASH"
root-ssh-keys = [
    "$HOSTKEY",
    "$KEY"
]

[network]
source = "from-answer"
cidr = "$NET.1$i/24"
gateway = "$NET.1"
dns = "1.1.1.1"
filter.ID_NET_NAME_MAC = "*"

[disk-setup]
filesystem = "ext4"
disk-list = ["sda"]
EOF
  proxmox-auto-install-assistant validate-answer "$answer" >/dev/null
  log "Baue Installations-ISO für pve$i"
  proxmox-auto-install-assistant prepare-iso --fetch-from iso --answer-file "$answer" --output "$iso" "$BASE_ISO" >/dev/null
  [ -s "$iso" ] || die "Installations-ISO für pve$i wurde nicht erzeugt (Meldung oben)"
}

# ── 6 · Proxmox-VMs anlegen und installieren ────────────────────────────────────────────────

for i in $(seq 1 "$NODES"); do
  id=$((VMID_BASE + i))
  if qm status "$id" >/dev/null 2>&1; then
    log "pve$i (VM $id) gibt es schon"
    continue
  fi
  make_iso "$i"
  log "Lege pve$i an (VM $id, $NET.1$i)"
  qm create "$id" --name "pve$i" --memory "$MEM" --balloon 0 --cores "$CORES" --cpu host --machine q35 \
    --ostype l26 --onboot 1 --net0 "virtio,bridge=$BRIDGE" --scsihw virtio-scsi-single \
    --scsi0 "$STORAGE:$DISK$FMT" --ide2 "local:iso/ha-lab-pve$i.iso,media=cdrom" --boot 'order=scsi0;ide2'
  qm start "$id"
done

wait_ssh() { # $1 = IP, $2 = Name
  local t=0
  until "${SSH[@]}" "root@$1" true 2>/dev/null; do
    t=$((t + 10))
    [ $t -le 1800 ] || die "$2 ($1) ist nach 30 Minuten nicht per SSH erreichbar – Konsole in der Proxmox-Oberfläche ansehen"
    [ $((t % 60)) = 0 ] && log "warte auf $2 ($1) … ${t}s"
    sleep 10
  done
}

for i in $(seq 1 "$NODES"); do
  wait_ssh "$NET.1$i" "pve$i"
  qm set $((VMID_BASE + i)) --ide2 none,media=cdrom >/dev/null 2>&1 || true
  log "pve$i läuft – Paketquellen auf „no-subscription“ umstellen"
  "${SSH[@]}" "root@$NET.1$i" 'bash -s' <<'EOF'
set -e
. /etc/os-release
for f in /etc/apt/sources.list.d/pve-enterprise.sources /etc/apt/sources.list.d/ceph.sources \
         /etc/apt/sources.list.d/pve-enterprise.list /etc/apt/sources.list.d/ceph.list; do
  [ -f "$f" ] && mv "$f" "$f.disabled"
done
cat > /etc/apt/sources.list.d/pve-no-subscription.sources <<SRC
Types: deb
URIs: http://download.proxmox.com/debian/pve
Suites: $VERSION_CODENAME
Components: pve-no-subscription
Signed-By: /usr/share/keyrings/proxmox-archive-keyring.gpg
SRC
apt-get update -qq
EOF
  # Zweite Absicherung gegen „Host injected async #PF in kernel mode“: asynchrone Seitenfehler im Gast abschalten.
  if "${SSH[@]}" "root@$NET.1$i" 'grep -q no-kvmapf /proc/cmdline'; then :; else
    log "pve$i: Kernel-Option no-kvmapf setzen und neu starten"
    "${SSH[@]}" "root@$NET.1$i" 'grep -q no-kvmapf /etc/default/grub || sed -i "s/^GRUB_CMDLINE_LINUX_DEFAULT=\"/&no-kvmapf /" /etc/default/grub; update-grub >/dev/null 2>&1; systemctl reboot' || true
    sleep 20
    wait_ssh "$NET.1$i" "pve$i"
    "${SSH[@]}" "root@$NET.1$i" 'grep -q no-kvmapf /proc/cmdline' || die "pve$i startete ohne no-kvmapf (/etc/default/grub prüfen)"
  fi
done

# ── 7 · Proxmox-Cluster bilden ──────────────────────────────────────────────────────────────

if ! "${SSH[@]}" "root@$NET.11" 'pvecm status >/dev/null 2>&1'; then
  log "Erzeuge Proxmox-Cluster „$CLUSTER“ auf pve1"
  "${SSH[@]}" "root@$NET.11" "pvecm create $CLUSTER"
fi
# Nach „pvecm create“ / „pvecm add“ startet das Cluster-Dateisystem neu und ist kurz schreibgeschützt.
# /root/.ssh/authorized_keys liegt dort (/etc/pve/priv) – also warten, bis man wieder schreiben kann.
wait_pve_writable() {
  local ip=$1 t
  for t in $(seq 1 60); do
    "${SSH[@]}" "root@$ip" 'touch /etc/pve/.ha-lab && rm -f /etc/pve/.ha-lab' 2>/dev/null && return 0
    sleep 2
  done
  die "/etc/pve auf $ip ist nach 2 Minuten noch schreibgeschützt (pvecm status prüfen)"
}
for i in $(seq 2 "$NODES"); do
  ip=$NET.1$i
  if "${SSH[@]}" "root@$ip" 'pvecm status >/dev/null 2>&1'; then
    log "pve$i ist schon im Cluster"
    continue
  fi
  log "pve$i tritt dem Cluster bei"
  # pve$i braucht SSH-Zugang zu pve1 (pvecm add --use_ssh)
  wait_pve_writable "$NET.11"
  pub=$("${SSH[@]}" "root@$ip" 'cat /root/.ssh/id_rsa.pub 2>/dev/null || (ssh-keygen -q -t rsa -b 4096 -N "" -f /root/.ssh/id_rsa && cat /root/.ssh/id_rsa.pub)')
  "${SSH[@]}" "root@$NET.11" "grep -qF '$pub' /root/.ssh/authorized_keys || echo '$pub' >> /root/.ssh/authorized_keys"
  "${SSH[@]}" "root@$ip" "ssh -o StrictHostKeyChecking=accept-new root@$NET.11 true && pvecm add $NET.11 --use_ssh 1"
done
"${SSH[@]}" "root@$NET.11" 'pvecm status | sed -n "/Votequorum/,/Flags/p"'

# ── 8 · „Raspberry Pi“ (nur bei zwei Proxmox-Hosts) ──────────────────────────────────────────

if [ "$NODES" = 2 ] && ! qm status "$PI_VMID" >/dev/null 2>&1; then
  img=$WORK/noble-server-cloudimg-amd64.img
  [ -s "$img" ] || { log "Lade Ubuntu-Cloud-Image für den „Raspberry Pi“"; curl -fL --progress-bar -o "$img" https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img; }
  echo "$KEY" > "$WORK/pi.pub"
  log "Lege den „Raspberry Pi“ an (VM $PI_VMID, $NET.50, Benutzer pi)"
  qm create "$PI_VMID" --name pi --memory 3072 --cores 2 --cpu host --ostype l26 --onboot 1 \
    --net0 "virtio,bridge=$BRIDGE" --scsihw virtio-scsi-single \
    --scsi0 "$STORAGE:0,import-from=$img$FMT" --ide2 "$STORAGE:cloudinit" --boot order=scsi0 \
    --serial0 socket --vga serial0 --ciuser pi --sshkeys "$WORK/pi.pub" \
    --ipconfig0 "ip=$NET.50/24,gw=$NET.1" --nameserver 1.1.1.1
  qm resize "$PI_VMID" scsi0 20G
  qm start "$PI_VMID"
fi

# ── 9 · Tailscale: der PC erreicht das interne Netz ─────────────────────────────────────────

if ! command -v tailscale >/dev/null; then
  log "Installiere Tailscale"
  curl -fsSL https://tailscale.com/install.sh | sh
fi
echo 'net.ipv4.ip_forward = 1' > /etc/sysctl.d/99-ha-lab.conf
sysctl -q -p /etc/sysctl.d/99-ha-lab.conf
TS_ARGS=(--advertise-routes="$NET.0/24" --accept-dns=false --hostname="$CLUSTER-$(hostname -s)")
[ -n "$TS_AUTHKEY" ] && TS_ARGS+=(--auth-key="$TS_AUTHKEY")
log "Verbinde mit Tailscale (bei Bedarf erscheint ein Anmelde-Link)"
tailscale up "${TS_ARGS[@]}" || warn "tailscale up fehlgeschlagen – später von Hand: tailscale up --advertise-routes=$NET.0/24"

cat <<EOF

────────────────────────────────────────────────────────────────────────────
 Testlabor bereit
────────────────────────────────────────────────────────────────────────────
 Proxmox-Cluster „$CLUSTER“: $(for i in $(seq 1 "$NODES"); do printf 'pve%s=%s.1%s ' "$i" "$NET" "$i"; done)
 Root-Passwort der Proxmox-VMs (Weboberfläche https://$NET.11:8006): $ROOTPW
 (gespeichert in $STATE)
$( [ "$NODES" = 2 ] && echo " „Raspberry Pi“: $NET.50, Benutzer pi (sudo ohne Passwort, dein Schlüssel ist hinterlegt)" )

 1. In der Tailscale-Verwaltung (login.tailscale.com → Machines → $CLUSTER-… → Edit route settings)
    die Route $NET.0/24 freigeben. Auf dem PC muss Tailscale laufen.
 2. proxkube Desktop → Einrichtung: Host $NET.11, Benutzer root → „Verbindung testen“.
 3. Seite Hochverfügbarkeit → Hosts erkennen → $( [ "$NODES" = 2 ] && echo "dritte Stimme: $NET.50 / pi → " )Plan berechnen → Einrichten.
 4. Host-Ausfall simulieren:  qm stop 802   (zurück: qm start 802)
 5. Wegwerfen:  $0 --destroy   – danach den Server kündigen.
────────────────────────────────────────────────────────────────────────────
EOF
