# Installation
Vom leeren Proxmox-Server zum laufenden Cluster.

## Was du brauchst

- **Proxmox VE 7 oder neuer** mit root-Zugang über SSH
- **Freie IP-Adressen** in deinem Netz für die VMs, außerhalb des Bereichs, den dein Router selbst vergibt (DHCP)
- **Einen Computer, der währenddessen an bleibt**: Windows 10 oder 11, oder Linux auf amd64

Er muss Proxmox und die VMs erreichen: über SSH und für Kubernetes über Port 6443. Im Heimnetz ist das der Fall. Eine Domain und Tailscale sind optional und können später dazukommen.

Kein eigener Proxmox-Server? proxkube richtet auch [gemietete Server von Hetzner](hetzner) ein.

## Windows

1. [ProxkubeDesktop-Setup.exe](https://github.com/MarcelSchindel/proxkube/releases/latest/download/ProxkubeDesktop-Setup.exe) laden und starten. Administratorrechte sind nicht nötig.
2. Die App öffnet sich mit der **Einrichtung**. Trag die Adresse deines Proxmox-Servers ein.
3. Erzeug einen Schlüssel und hinterleg ihn auf dem Server. Dabei wirst du einmal nach dem root-Passwort gefragt.
4. Lass den Server ansehen. proxkube schlägt Größen vor, die zu deiner Hardware passen.
5. Prüf den Vorschlag und starte.

## Linux

```
curl -fsSL https://proxkube.dev/install.sh | sh
proxkube
```

`proxkube` verbindet sich mit deinem Server, schlägt Größen vor und installiert. Wenn du lieber mit einer Datei arbeitest, legt `proxkube init` eine kommentierte Konfiguration an. Alle Optionen stehen unter [Einstellungen](settings).

Vor dem Start prüft `proxkube doctor` Zugang, Speicher, Adressen und DNS.

## Was dabei passiert

1. In Proxmox entsteht eine Vorlage mit dem Betriebssystem.
2. Daraus werden die VMs geklont.
3. Kubernetes wird installiert, und alle Nodes treten bei.
4. Die Add-ons, die du gewählt hast, folgen.

Schlägt die Installation des Clusters fehl, entfernt proxkube die VMs, die es gerade angelegt hat. Starte sie dann einfach noch einmal.

## Eine oder drei Control-Planes

| | Eine | Drei |
|---|---|---|
| **Gut für** | einen Proxmox-Server | drei Proxmox-Server |
| **Wenn sie ausfällt** | Apps laufen weiter, aber nichts lässt sich ändern | nichts, die anderen übernehmen |
| **Braucht** | weniger Speicher | zusätzlich zwei Load-Balancer |

Drei Control-Planes auf einem einzigen Server kosten Speicher und helfen nicht, wenn dieser Server ausfällt. Mehr dazu unter [Hochverfügbarkeit](high-availability).

## Das Netz zwischen den Apps

Das Netzwerk-Plugin steht mit der Installation fest und lässt sich später nicht mehr wechseln.

- **Flannel** ist voreingestellt und braucht am wenigsten.
- **Cilium** und **Calico** können Apps auch voneinander trennen. Nimm eines davon, wenn Apps aus dem Internet erreichbar sein sollen.
