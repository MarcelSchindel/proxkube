<div align="center">

# ⎈ proxkube Desktop

**proxkube als native Windows-App – ohne Terminal, ohne Installation auf dem Server**

Cluster anlegen, Add-ons verwalten, GitOps, Wartung und Diagnose für deinen Kubernetes-Cluster auf Proxmox VE –
alles aus einer WinUI-3-App. proxkube läuft dabei in der App auf deinem PC.

![Windows](https://img.shields.io/badge/Windows-10%20%7C%2011-0078D4?logo=windows&logoColor=white)
![WinUI 3](https://img.shields.io/badge/WinUI%203-.NET%208-512BD4?logo=dotnet&logoColor=white)

</div>

---

## So funktioniert es

```mermaid
flowchart LR
    subgraph PC["🖥️ Windows-PC"]
        APP["proxkube Desktop"]
        ENG["Engine<br/>proxkube.exe · kubectl.exe · helm.exe"]
        APP --> ENG
    end
    PVE["Proxmox VE<br/>(nur SSH + API)"]
    VMs["Cluster-VMs<br/>Kubernetes"]
    GH["GitHub Releases"]

    ENG -- SSH / API --> PVE
    ENG -- SSH / kubectl / helm --> VMs
    GH -- Updates --> APP
```

Die App bringt im Ordner `Engine` alles mit, was proxkube braucht: `proxkube.exe` (aus diesem Repo für Windows gebaut),
`kubectl.exe` und `helm.exe`. Sie führt proxkube **auf dem PC** aus – mit der Cluster-Konfiguration (`.env`), die ebenfalls
auf dem PC liegt. Auf dem Proxmox-Host muss nichts installiert werden; er braucht nur SSH (root) und einen API-Token.
Für SSH wird das in Windows eingebaute OpenSSH verwendet.

Lange Aktionen (Cluster installieren, Add-ons, Abbau, Skalieren, Zertifikate, etcd-Wiederherstellung) laufen als eigener
Prozess weiter, auch wenn die App geschlossen wird (der PC muss an bleiben). Mit **„Letzte Ausgabe“** hängt man sich wieder an.
Die Ausgaben stehen in `%LOCALAPPDATA%\ProxkubeDesktop\jobs\*.log`.

> **Netzwerk:** Da proxkube auf dem PC läuft, muss der PC Proxmox und die Cluster-VMs erreichen (SSH auf die VM-IPs,
> Kubernetes-API auf Port 6443). Bei `DEPLOY_TARGET=onprem` (VMs im LAN) ist das automatisch der Fall. Beim Ziel `hetzner`
> liegen die VMs in einem privaten Netz hinter dem Host – dann braucht der PC ein VPN/Tailscale in dieses Netz.

## Seiten

| Seite | Was sie kann |
|---|---|
| **Übersicht** | Clustername, Ziel, CNI, Domain, proxkube-Version; Kacheln für Nodes, VMs, System-Pods, Add-ons; Listen der Nodes (mit CPU/RAM), Proxmox-VMs und kube-system-Pods; letzte Aktionen; Hinweise, wenn der Host nicht erreichbar ist oder die Konfiguration fehlt. Aktualisiert sich alle 60 s. Knöpfe für das **proxkube-TUI** (eigenes Fenster) und eine **Shell** auf dem Proxmox-Host |
| **Cluster** | Installieren, neu installieren, `doctor`; Worker hinzufügen/entfernen, verwaiste VMs suchen/löschen; Upgrade-Vorabprüfung, Versionsstand, geführtes Upgrade (TUI); Cluster-Info, Diagramm; Cluster löschen (mit Eingabe des Clusternamens) |
| **Add-ons** | Alle 27 Add-ons nach Kategorie mit Status, Chart und Namespace; installieren, aktualisieren (helm upgrade), entfernen; Freigabe öffentlich/Tailnet; Weboberfläche öffnen (`https://<prefix>.<CLOUDFLARE_DOMAIN>`); Logs |
| **Apps** | Homelab-Apps mit einem Klick: Jellyfin, Immich, Paperless-ngx, Nextcloud, AdGuard Home, Mealie, Vaultwarden – mit Volumes, generiertem Login, Adresse und Uptime-Kuma-Monitor; vorher RAM-Prüfung. Pakete (Homelab-Basis, Medien, Haushalt, Netzwerk, Entwickler). Eigene Container aus einem Image oder einer `docker-compose.yml` |
| **GitOps** | Status, Einrichten (preserve/force), Nur-prüfen; Sync-Verlauf/Rollback über das TUI |
| **Wartung** | etcd-Snapshots (erstellen, auflisten, wiederherstellen), VM-Snapshots, automatische Backups (Cron für etcd und VMs mit Aufbewahrung), Zertifikate erneuern, Vault (Status, Entsiegeln, Auto-Unseal) |
| **Diagnose** | Audit als Liste (PASS/WARN/FAIL nach Bereich), Health, Doctor, Sicherheitsüberblick, URLs prüfen, Ressourcen je VM, Secrets anzeigen |
| **Logs** | Pod-Logs eines Add-ons live, mit Filter und Kopieren |
| **Einrichtung** | Assistent vom leeren Proxmox zum Cluster: verbinden, Host analysieren (RAM, Speicher, Netz, vorhandene Gäste), passende Größe vorschlagen, Konfiguration + API-Token anlegen, installieren, Paket dazu. **Spielwiese**: zweiter kleiner Test-Cluster (nur wenn RAM frei ist), mit einem Klick wieder weg |
| **Hochverfügbarkeit** | Assistent für einen Cluster über mehrere Proxmox-Hosts: Proxmox-Cluster erkennen (Hosts, RAM, Quorum, Speicher), optional ein Raspberry Pi/Mini-PC als dritte Stimme (QDevice + dritte Control-Plane), Verteilung planen (keine Mehrheit auf einem Host, zwei Load-Balancer mit keepalived, Worker gleichmäßig), für jeden Host „Was passiert, wenn er ausfällt?“, einrichten (Token, QDevice, Installation, Longhorn, MetalLB, Traefik ×2). Für den laufenden Cluster: Ausfallanalyse und **Ausfallprobe** (VMs eines Hosts hart abschalten, API prüfen, wieder starten) |
| **Konfiguration** | Cluster anlegen (kommentierte Vorlage, Clustername, Host und SSH-Schlüssel schon eingetragen), `.env` bearbeiten (Sicherung beim Speichern), zwischen mehreren Clustern wechseln |
| **Updates** | Neue Versionen der App – proxkube, kubectl und helm kommen mit; Versionen der mitgelieferten Werkzeuge |
| **Einstellungen** | Proxmox-Host und Benutzer; SSH-Schlüssel erzeugen und per Passwort oder Proxmox-Shell hinterlegen (wird auch in die aktive `.env` übernommen); Design und Sprache |

**Strg+K** öffnet die Befehlspalette.

**Sprache:** Deutsch oder Englisch (Einstellungen → *Sprache / Language*, Standard: wie Windows). Die Texte stehen
deutsch im Code; `ProxkubeDesktop/Assets/en.json` übersetzt sie beim Anzeigen. Fehlende Übersetzungen listet
`python tools/i18n_missing.py`.

## Erste Schritte

1. **`ProxkubeDesktop-Setup.exe`** aus dem neuesten Release **`desktop-v…`** laden und ausführen – ohne Admin-Rechte,
   mit Startmenü-Eintrag und auf Wunsch Autostart (im Infobereich). Alternativ `ProxkubeDesktop.zip` entpacken.
2. Beim ersten Start öffnet sich die **Einrichtung**: Host eintragen → *Schlüssel erzeugen* → *Schlüssel hinterlegen*
   (fragt einmal das root-Passwort) → *Verbindung testen* → *Host analysieren* → Größe und Paket prüfen → *Cluster einrichten*.
3. Die kubeconfig landet in `%USERPROFILE%\.kube\config-<cluster>`; alles Weitere zeigt die **Übersicht**.

Updates holt sich die App selbst (Seite **Updates**) – egal ob installiert oder entpackt.

### winget

Jedes Release enthält `winget-manifests.zip` (Paket `MarcelSchindel.ProxkubeDesktop`, Moniker `proxkube`). Damit
`winget install proxkube` funktioniert, muss das Manifest per PR an
[microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs) gehen (z. B. `wingetcreate submit`). Bis dahin das Setup
aus dem Release nehmen.

## Dateien

| Wo | Was |
|---|---|
| `%APPDATA%\ProxkubeDesktop\config.json` | Einstellungen |
| `%APPDATA%\ProxkubeDesktop\clusters\*.env` | Cluster-Konfigurationen – verschlüsselt (Windows-DPAPI, nur für dein Windows-Konto lesbar; proxkube.exe entschlüsselt sie selbst im Speicher) |
| `%APPDATA%\ProxkubeDesktop\id_proxkube` | SSH-Schlüssel (Proxmox und Cluster-VMs) |
| `%LOCALAPPDATA%\ProxkubeDesktop\jobs\` | Ausgaben der Hintergrund-Jobs |
| `%USERPROFILE%\.kube\config-<cluster>` | kubeconfig des Clusters |
| `%APPDATA%\ProxkubeDesktop\fehler.log` | Unerwartete Fehler |

## Selbst bauen

Voraussetzung: Windows 10/11 x64, das .NET SDK 8 oder neuer und Go (für `proxkube.exe`). `build.cmd` doppelklicken –
es baut `proxkube.exe` aus diesem Repo, lädt `kubectl.exe` und `helm.exe` (`fetch-engine.ps1`) und dann die App.
Ergebnis: `out\ProxkubeDesktop.exe` (eigenständig, keine Runtime nötig).
Alternativ `ProxkubeDesktop\ProxkubeDesktop.csproj` in Visual Studio öffnen, Plattform x64, F5.

## Release-Pipeline

`.github/workflows/desktop.yml` baut bei jedem Push, der `desktop/` oder den Go-Code ändert, auf `windows-latest`
(inklusive Engine). Auf `main` entsteht ein
Release `desktop-v<version.txt>.<Lauf>` mit `ProxkubeDesktop-Setup.exe` (Inno Setup, in CI still installiert und deinstalliert), `ProxkubeDesktop.zip` und den winget-Manifesten; die App findet es über die GitHub-API und bietet das
Update an. Das bestehende Release `latest` (proxkube-Binary) bleibt davon unberührt.
