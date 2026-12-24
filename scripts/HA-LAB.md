# Testlabor für hochverfügbare Cluster (`ha-lab.sh`)

Ein echtes HA-Setup testen, ohne mehrere Rechner zu kaufen: **ein** gemieteter Server mit Proxmox, darauf ein
Proxmox-Cluster aus verschachtelten VMs. Die Hosts hängen am selben internen Netz – genau wie echte Rechner im
Heimnetz –, also funktionieren die wandernde API-Adresse (keepalived) und MetalLB. Einen Host-Ausfall simulierst
du, indem du eine der Proxmox-VMs hart ausschaltest. Danach alles löschen und den Server kündigen.

```
gemieteter Server (Proxmox)
└─ vmbr1 10.10.10.0/24 ── NAT ins Internet ── Tailscale ── dein PC (proxkube Desktop)
   ├─ pve1 10.10.10.11 ┐
   ├─ pve2 10.10.10.12 ├─ Proxmox-Cluster „halab“
   ├─ pve3 10.10.10.13 ┘   (--nodes 2: nur pve1+pve2 …)
   └─ pi   10.10.10.50     (… plus Ubuntu-VM als „Raspberry Pi“: QDevice + dritte Control-Plane)
```

## Welcher Server

Echte Hardware mit Virtualisierung (Cloud-Server gehen nicht). Mindestens 8 Threads, **64 GB RAM**, 500 GB SSD –
z. B. aus der Hetzner-Serverbörse (stundengenau abgerechnet) oder Scaleway Elastic Metal.

| Variante | Was getestet wird | RAM-Bedarf |
|---|---|---|
| `--nodes 3` (Standard) | 3 Proxmox-Hosts, 3 Control-Planes je Host, LB-Paar, Worker verteilt | 3 × 16–18 GB |
| `--nodes 2` | 2 Proxmox-Hosts + „Pi“: QDevice, externe Control-Plane (`node-join --control-plane`) | 2 × 20–24 GB + 3 GB |

Mit einem i7-6700 (4 Kerne / 8 Threads, 64 GB) läuft beides; die Installation dauert wegen der doppelten
Virtualisierung etwas länger (rechne mit 60–90 Minuten für den Cluster).
Festplatten (HDD) statt SSD gehen auch – das Skript schaltet für die VM-Platten den Schreibcache des Hosts ein
(`cache=unsafe`, im Wegwerf-Labor unkritisch), sonst wäre etcd zu langsam. Rechne dann eher mit 2–3 Stunden.

## Ablauf

1. **Server bestellen**, ins Rescue-System booten und mit `installimage` **Debian 13 (trixie)** installieren
   (Software-RAID nach Wunsch). Falls dein Anbieter direkt ein Proxmox-VE-9-Image anbietet, nimm das.
2. Per SSH als root anmelden, das Skript holen und starten – `--key` ist der öffentliche Schlüssel von
   proxkube Desktop (`%APPDATA%\ProxkubeDesktop\id_proxkube.pub`):

   ```bash
   curl -fsSLO https://raw.githubusercontent.com/MarcelSchindel/proxkube/main/scripts/ha-lab.sh
   chmod +x ha-lab.sh
   ./ha-lab.sh --key "ssh-ed25519 AAAA… proxkube-desktop" --nodes 3
   ```

   Auf Debian installiert es zuerst den Proxmox-Kernel und bittet um einen **Neustart** – danach denselben
   Befehl noch einmal ausführen. Dann legt es Netz, die Proxmox-VMs (unbeaufsichtigte Installation), den
   Cluster, ggf. den „Pi“ und Tailscale an.
3. **Tailscale**: den angezeigten Link öffnen (oder `--tailscale-authkey` mitgeben), in der Tailscale-Verwaltung
   beim Server „Edit route settings“ → `10.10.10.0/24` freigeben. Auf dem PC muss Tailscale laufen.
4. **proxkube Desktop** → Einrichtung: Host `10.10.10.11`, Benutzer `root` → *Verbindung testen*.
5. Seite **Hochverfügbarkeit** → *Hosts erkennen* → (bei `--nodes 2`: dritte Stimme `10.10.10.50`, Benutzer `pi`)
   → *Plan berechnen* → *Hochverfügbaren Cluster einrichten*.
6. **Testen**:
   - in der App: *Jetzt prüfen* → *Ausfallprobe* je Host
   - Härtetest auf dem Server: `qm stop 802` (pve2 fällt komplett aus) – API, Apps und Proxmox-Quorum
     beobachten – `qm start 802`
7. **Wegwerfen**: `./ha-lab.sh --destroy`, in der App die Konfiguration löschen, Server kündigen.

Das Root-Passwort der Proxmox-VMs (für die Weboberfläche `https://10.10.10.11:8006`) steht am Ende der Ausgabe
und in `/root/ha-lab/credentials.txt`.
