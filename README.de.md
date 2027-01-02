<p align="center">
  <img src="docs/images/banner.de.png" alt="proxkube – Kubernetes für deinen Proxmox-Server">
</p>

<p align="center"><a href="README.md">English</a> · <b>Deutsch</b></p>

<p align="center">
  <a href="https://proxkube.dev/#windows"><b>Demo ausprobieren</b></a> ·
  <a href="https://proxkube.dev/docs/de/"><b>Dokumentation</b></a> ·
  <a href="#installation">Installation</a> ·
  <a href="#gitops">GitOps</a> ·
  <a href="#hochverfügbarkeit">Hochverfügbarkeit</a> ·
  <a href="#auf-einem-hetzner-server">Hetzner</a> ·
  <a href="desktop/README.md">Windows-App</a> ·
  <a href="SECURITY.md">Sicherheit</a>
</p>

## Was ist das?

proxkube macht aus deinem Proxmox-Server einen Kubernetes-Cluster und installiert deine Apps darauf, mit Adressen, Zertifikaten, Speicher und Sicherungen.
Du bedienst es als Windows-App oder im Terminal, beide können dasselbe. Unterwegs zeigt dir eine iPhone-App, wie es steht.

- **Erledigt den ganzen Weg.** VMs, Load-Balancer, Kubernetes, Netzwerk und Add-ons. Schlägt die Installation fehl, entfernt es seine neuen VMs wieder, und du startest noch einmal.
- **Übersteht einen Ausfall.** Auf mehrere Proxmox-Hosts verteilt läuft der Cluster weiter, wenn einer davon ausfällt, und ein Knopf testet das.
- **Bleibt bei dir.** Kein Konto und kein Cloud-Dienst dazwischen. proxkube spricht mit deinem Proxmox-Server, mehr muss dort nicht laufen.

[![Die Windows-App: Übersicht eines Clusters](docs/images/desktop.jpg)](https://proxkube.dev/#windows)

> [!NOTE]
> **Stand Januar 2027**, auf drei gemieteten Hetzner-Servern:
>
> - **In einem Rutsch installiert.** Von den leeren Servern bis zur Vorlage für den produktiven Einsatz, mit Add-ons, Domain und Zertifikaten, dauerte es 29 Minuten, ohne einen Handgriff.
> - **Anmeldung und Abschirmung.** Grafana, Gitea, Argo CD und Longhorn nutzen eine gemeinsame Anmeldung über Authentik. Fremde Pods erreichen die Apps und ihre Datenbanken nicht.
> - **Sicherungen.** Die Apps wurden nach S3 gesichert, und eine wurde von dort zurückgeholt.
> - **GitOps mit Argo CD.** Eine Änderung in Git kam im Cluster an, und der frühere Stand kam zurück. Flux ist nur im Labor geprüft.
>
> Im Dezember 2026 hatte proxkube dort einen hochverfügbaren Cluster eingerichtet. Er hat alle sechs nachgespielten Ausfälle überstanden: einen Load-Balancer, eine Control-Plane, einen Worker und nacheinander alle Cluster-VMs jedes Servers. Die Kubernetes-API war höchstens 12 Sekunden weg, eine Test-App war nach 53 bis 80 Sekunden umgezogen.
> Eine App mit Daten auf Longhorn (Paperless-ngx) ist nach dem Abschalten ihres Workers auf einen anderen Server umgezogen und war nach gut 8 Minuten samt Dokument wieder da.
> Auch das Zurücksetzen auf eine Sicherung und das Erneuern der Zertifikate, eine Control-Plane nach der anderen, haben dort geklappt.
>
> **Noch nicht auf echten Servern geprüft:** das Kubernetes-Upgrade und Sicherungen mit Velero, beides bisher nur in der Simulation, und mehrere Wochen Betrieb.

## Was es kann

| Cluster | Apps | Betrieb | Sicherheit |
|---|---|---|---|
| VMs aus einer Vorlage | 29 Add-ons, fertig verbunden | Kubernetes-Upgrade, Node für Node | Deine Daten jede Nacht auf NAS, Platte oder S3, verschlüsselt |
| 1 oder 3 Control-Planes | App-Katalog: Jellyfin, Immich, Nextcloud … | Worker hinzufügen, vergrößern, entfernen | Zertifikate, die sich selbst erneuern |
| Load-Balancer-Paar | Eigene `docker-compose.yml` | Probleme mit Lösungsvorschlag | Zentrale Anmeldung mit Authentik |
| Flannel, Calico oder Cilium | Eigene Helm-Werte | GitOps mit Argo CD oder Flux | Sicherheits-Scan aller Images |
| Raspberry Pi oder Mini-PC als weiterer Worker | Was noch in den Speicher passt | Systemupdates für alle Nodes | Wöchentliche Wartung von selbst |

## Vom Server zur App

<table>
<tr>
<td align="center" width="25%"><img src="docs/images/step-1.jpg" alt="Schritt 1: Server vorbereiten"><br><b>1. Server vorbereiten</b><br><sub>eigener Proxmox oder gemieteter Server</sub></td>
<td align="center" width="25%"><img src="docs/images/step-2.jpg" alt="Schritt 2: VMs anlegen"><br><b>2. VMs anlegen</b><br><sub>passend zu deiner Hardware</sub></td>
<td align="center" width="25%"><img src="docs/images/step-3.jpg" alt="Schritt 3: Kubernetes starten"><br><b>3. Kubernetes starten</b><br><sub>alle Nodes treten selbst bei</sub></td>
<td align="center" width="25%"><img src="docs/images/step-4.jpg" alt="Schritt 4: Apps installieren"><br><b>4. Apps installieren</b><br><sub>mit je einem Klick</sub></td>
</tr>
</table>

## Installation

Du brauchst Proxmox VE 7 oder neuer mit root-Zugang über SSH und freie IP-Adressen für die VMs. Eine Domain (Cloudflare) und Tailscale sind optional.

**Windows:** **[ProxkubeDesktop-Setup.exe](https://github.com/MarcelSchindel/proxkube/releases/latest/download/ProxkubeDesktop-Setup.exe)** laden und den vier Schritten unter „Einrichtung“ folgen. Administratorrechte sind nicht nötig.

**Linux:**

    curl -fsSL https://proxkube.dev/install.sh | sh
    proxkube           # verbindet sich mit deinem Server, schlägt Größen vor und installiert

<img src="landing/img/terminal.webp" alt="Oberfläche im Terminal" width="640">

**iPhone:** `proxkube addon install mobile` legt eine App auf den Home-Bildschirm, mit Zustand, Logs und Benachrichtigungen. Sie ist privat, über Tailscale.
Auch andere Programme wie Home Assistant können den Zustand abfragen, über eine [Status-API](https://proxkube.dev/docs/de/status-api), die nur lesen darf.

<img src="landing/img/phone-home.webp" alt="Übersicht auf dem iPhone" width="220"> <img src="landing/img/phone-proxmox.webp" alt="Proxmox-Hosts auf dem iPhone" width="220">

<details>
<summary><b>Befehle fürs Terminal</b></summary>

    proxkube status                      # Nodes, Workloads, Add-ons
    proxkube addon install traefik       # Add-on installieren
    proxkube addon values traefik        # Helm-Werte ansehen oder ändern
    proxkube etcd-snap create            # Cluster-Zustand sichern
    proxkube app-backup setup --nas 192.168.1.5:/volume1/backup   # die Daten der Apps, jede Nacht
    proxkube app-backup restore immich   # eine einzelne App zurückholen
    proxkube app update nextcloud        # sichert sie vorher und kehrt zurück, wenn die neue Version nicht läuft
    proxkube upgrade --plan              # was ein Kubernetes-Upgrade tun würde
    proxkube os-upgrade                  # neueste Systempakete, Node für Node
    proxkube node drain worker-1         # alle Apps umziehen, für Arbeiten am Node
    proxkube maintenance on --day 0 --hour 3   # jeden Sonntag: Snapshot, geprüfte Sicherung, Zertifikate
    proxkube help                        # alle Befehle

`--config <Datei>` wählt einen anderen Cluster. Die Oberfläche gibt es auf Deutsch und Englisch (Einstellungen → Sprache), Befehle antworten auf Englisch. Alle Optionen erklärt [`configs/proxkube.env.example`](configs/proxkube.env.example).

</details>

## Sicherungen

Drei Arten, für drei Arten von Ärger:

| Was | Hilft, wenn | Wohin |
|---|---|---|
| **Daten der Apps** | Fotos, Dokumente oder eine ganze App weg sind, oder die Server | auf ein NAS, eine Platte in einem Proxmox-Server, S3 oder einen Server mit SSH, verschlüsselt |
| **Cluster-Zustand** (etcd) | Einstellungen in Kubernetes verloren gingen | auf die Control-Planes und als Datei auf deinen PC |
| **VM-Snapshots** | ein Upgrade schiefging | auf dieselben Platten wie die VMs, deshalb ersetzen sie keine Sicherung |

Die Apps werden im laufenden Betrieb kopiert. Am Ende wird jede für einige Sekunden angehalten, damit Datenbank und Dateien zusammenpassen. Jede App lässt sich einzeln zurückholen, auch auf einem neuen Cluster.

> [!IMPORTANT]
> Ohne das Passwort kann niemand die Sicherung lesen, auch du nicht. Es steht in der Konfiguration auf deinem PC. Bewahre eine Kopie woanders auf, zum Beispiel im Passwort-Manager.

## GitOps

Deine Apps können einem Git-Repository folgen: Du änderst eine Datei, und der Cluster zieht nach. Gitea speichert die Dateien, Argo CD oder Flux bringt sie in den Cluster, ganz wie du magst.

    proxkube addon install gitea
    proxkube addon install argocd        # oder flux
    proxkube gitops plan                 # eine Vorschau, ändert nichts
    proxkube gitops setup

- **Apps folgen Git, das Fundament nicht.** Speicher, Netzwerk und Anmeldung werden nur verglichen. Ein Fehler in Git legt den Cluster also nicht lahm.
- **Kein Passwort kommt nach Git.** Ein Add-on, das eines in seinen Werten braucht, bleibt draußen. proxkube speichert keine Datei, in der ein Passwort steht. Gitea selbst prüft das nicht, trag dort also nie eines ein.
- **Nichts wird gelöscht**, weil es in Git fehlt, und deine Daten gehören nie dazu.
- **Jeder frühere Stand lässt sich zurückholen**, und `proxkube gitops off` beendet es, während alle Apps weiterlaufen.

> [!WARNING]
> Nicht den Löschknopf von Argo CD benutzen: Er entfernt die App aus dem Cluster. Ab Version 1.6.71 sperrt proxkube ihn, sobald Argo CD aktualisiert ist.

## Vorlage für den produktiven Einsatz

Eine Vorlage für einen Cluster, auf den du dich verlassen willst. In der Windows-App steht sie unter Cluster, im Terminal unter Cluster → Vorlage für den produktiven Einsatz:

    proxkube production plan     # was sie einstellt und was noch fehlt
    proxkube production setup    # in die Konfiguration schreiben, mit --domain k8s.example.net für deine eigene Domain
    proxkube production up       # Cluster und alles, was dazugehört, installieren

- **Verschlüsselt**: Passwörter in etcd und in Cluster-Sicherungen sowie der Verkehr zwischen den Nodes.
- **Streng**: Audit-Protokoll, Pod-Sicherheit in jedem Namespace, getrennte Apps, SSH nur mit Schlüssel, Kernel-Einstellungen, Sicherheitsupdates von selbst.
- **Überwacht**: Kyverno, Falco, Prometheus und Grafana. Mit einer Domain auch Zertifikate und gemeinsame Anmeldung.
- **Gesichert**: der Cluster jede Nacht, dazu jeden Sonntag Wartung. Für die Daten der Apps wählst du ein Ziel.
- **Hochverfügbar** ab drei Proxmox-Hosts.

Sie ist für einen neuen Cluster, denn Verschlüsselung und Netzwerk stehen mit der Installation fest. `proxkube security` sieht auf den Nodes nach, ob der Schutz wirklich greift. Was sie nicht abdeckt, steht in [SECURITY.md](SECURITY.md).

## Hochverfügbarkeit

![Einrichtung von drei Servern in der Windows-App](docs/images/setup.jpg)

Bei drei Proxmox-Hosts trägt jeder eine Control-Plane und einen Worker, zwei Load-Balancer teilen sich eine Adresse. Ein beliebiger Host darf ausfallen.
Bei zwei Hosts gibt ein Raspberry Pi oder Mini-PC die dritte Stimme.

    proxkube ha suggest --workers 3      # VMs auf deine Hosts verteilen
    proxkube ha status                   # was der Ausfall jedes Hosts bedeuten würde
    proxkube ha test --all --yes         # die Ausfälle nacheinander nachspielen

> [!WARNING]
> Der Ausfalltest schaltet Cluster-VMs hart ab, wie bei einem Stromausfall. Er startet sie wieder und wartet, bis alles gesund ist, bevor der nächste folgt. Apps sind dabei aber immer wieder kurz weg.

## Auf einem Hetzner-Server

proxkube richtet gemietete dedizierte Server aus dem Rescue-System ein: Debian 13, Proxmox VE 9 und den Cluster. Auf Wunsch bestellt es sie auch, aus der Serverbörse mit stundengenauer Abrechnung und automatischer Kündigung. In der Windows-App gehört das zur Einrichtung.

<details>
<summary><b>Im Terminal</b></summary>

    export HETZNER_ROBOT_USER='#ws+…' HETZNER_ROBOT_PASSWORD='…'   # Robot → Einstellungen → Webservice

    proxkube hetzner servers                                  # was du schon gemietet hast
    proxkube hetzner setup --server 1234567 --install         # LÖSCHT ihn und richtet ihn ein
    proxkube hetzner setup --servers 1234567,1234568,1234569 --confirm <ip1>,<ip2>,<ip3> --replicated-storage --install

    proxkube hetzner offers --auction --min-ram 64 --ssd
    proxkube hetzner order --auction --product 2781001        # nur ein Test; --buy bestellt wirklich
    proxkube hetzner costs                                    # geschätzte Kosten bisher

- Eine Bestellung geht genau einmal raus, nachdem du den Preis gesehen und durch Eintippen bestätigt hast.
- Ein Server kostet Geld, bis er in Robot gekündigt ist. `proxkube destroy` löscht nur den Cluster.
- `--cancel-after 4` kündigt vier Stunden nach der Lieferung. Dafür muss dieser Computer laufen.
- Drei bis acht Server müssen am selben Standort stehen. Sie werden über einen privaten Hetzner-vSwitch verbunden (kostenlos).
- Die Ports 80, 443 und 6443 führen zum Cluster, SSH nimmt nur Schlüssel an. Die Proxmox-Oberfläche auf Port 8006 ist über das Internet erreichbar, lege also ein langes Passwort fest.

</details>

> [!IMPORTANT]
> **Keine Verbindung zu Hetzner.** proxkube ist ein unabhängiges Projekt und wird von der Hetzner Online GmbH weder hergestellt noch unterstützt. Es nutzt nur deren öffentliche Schnittstellen mit deinem eigenen Konto. Bestellungen und ihre Kosten sind eine Sache zwischen dir und Hetzner.

## Mit Claude

Claude auf deinem Computer kann sich über das Model Context Protocol um den Cluster kümmern: Zustand, Logs, Sicherungen, Apps.
In der Windows-App oder im Terminal wählst du unter „Einstellungen“ („Settings“) → „Claude“, was es darf, und bekommst den Befehl zum Verbinden.

| Stufe | Was Claude kann |
|---|---|
| Nur ansehen | Zustand, Prüfungen, Logs, Sicherungen |
| Auch installieren und sichern | Apps, Add-ons, Sicherungen, weitere Worker |
| Auch Gefährliches | Zurücksetzen, Upgrades, Ausfalltests, Löschen. Jedes Mal bestätigst du selbst |

Passwörter bekommt es nicht, und bei Hetzner kann es nichts bestellen oder kündigen. Was Claude liest, geht an Anthropic. proxkube verdeckt Passwörter darin, soweit es sie erkennt.
Es handelt nur, solange die Windows-App oder die Oberfläche im Terminal offen ist.

## Wenn etwas nicht klappt

- **„Probleme & Lösungen“** nennt die Ursache und was hilft: in der Windows-App auf der Übersicht, im Terminal unter „Health“.
- Die Installation des Clusters ist fehlgeschlagen: noch einmal starten, proxkube hat seine neuen VMs entfernt. Ging der Computer mittendrin aus, findet der nächste Start die unfertigen VMs, entfernt sie und beginnt neu. Er fasst nur VMs an, die er in diesem Versuch selbst angelegt hat.
- Die Einrichtung eines gemieteten Servers oder ein Upgrade wurde unterbrochen: noch einmal starten, es geht dort weiter, wo es stehen blieb.
- `proxkube doctor` prüft vor einer Installation Zugang, Speicher, Adressen und DNS.

## Was ist wo?

| Ordner | Inhalt |
|---|---|
| `cmd/proxkube/` | Befehle und die Oberfläche im Terminal |
| `internal/` | die Engine: Proxmox, Kubernetes, Add-ons, Hochverfügbarkeit, Hetzner |
| `internal/mobile/` | die iPhone-App |
| `desktop/` | [Windows-App](desktop/README.md) (WinUI 3) |
| `configs/` | Beispielkonfiguration mit allen Optionen |
| `docs/site/` | die Texte der [Dokumentation](https://proxkube.dev/docs/de/). `go test ./cmd/proxkube -run TestDocsSite -update` erzeugt die Seiten |
| `landing/` | die Webseite [proxkube.dev](https://proxkube.dev) |

## Selbst bauen

    git clone https://github.com/MarcelSchindel/proxkube
    cd proxkube
    go build -o proxkube ./cmd/proxkube
    go test ./...

## Lizenz

[MIT](LICENSE). Enthaltene Teile Dritter behalten ihre eigenen Lizenzen.

---

<p align="center">
  <img src="docs/images/symbol.svg" alt="" width="56"><br>
  <b>proxkube</b> von Marcel Schindel<br>
  <sub>Privates Projekt, ohne Verbindung zur Proxmox Server Solutions GmbH, zur Hetzner Online GmbH oder zu anderen hier genannten Firmen. Alle Namen und Logos gehören ihren Inhabern.</sub>
</p>
