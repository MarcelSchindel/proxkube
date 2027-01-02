# Was proxkube ist
Kubernetes auf deinem eigenen Proxmox-Server, mit Apps, Adressen und Sicherungen.

proxkube legt die VMs auf deinem Proxmox-Server an, baut daraus einen Kubernetes-Cluster und installiert deine Apps. Kubernetes musst du dafür nicht kennen. Auf deinem Server kommen nur VMs dazu, und es hängt kein Konto und kein Cloud-Dienst dazwischen.

Du benutzt es auf einem von zwei Wegen. Beide können dasselbe:

- als **Windows-App**
- im **Terminal unter Linux**, mit Menüs oder einzelnen Befehlen

Eine [iPhone-App](first-steps#die-iphone-app) zeigt dir unterwegs, wie es dem Cluster geht.

## Wo fange ich an?

| Du willst … | Lies |
|---|---|
| deinen ersten Cluster einrichten | [Installation](install) |
| wissen, was danach kommt | [Erste Schritte](first-steps) |
| Jellyfin, Immich oder einen eigenen Container installieren | [Apps](apps) |
| deine Apps unter einer eigenen Domain erreichen | [Domain und Anmeldung](domain) |
| sicher sein, dass nichts verloren geht | [Sicherungen](backup) |
| den Ausfall eines Servers überstehen | [Hochverfügbarkeit](high-availability) |
| ein Problem lösen | [Wenn etwas nicht klappt](troubleshooting) |

## Ein paar Begriffe

| Begriff | Bedeutung |
|---|---|
| **Node** | eine der VMs, auf denen der Cluster läuft |
| **Control-Plane** | der Node, auf dem Kubernetes selbst läuft |
| **Worker** | ein Node, auf dem deine Apps laufen |
| **Pod** | eine laufende App oder ein Teil davon |
| **Add-on** | was der Cluster zusätzlich bekommt, zum Beispiel Speicher, Zertifikate oder Überwachung |
| **App** | was du eigentlich benutzen willst, zum Beispiel Nextcloud |

## Wie ausgereift es ist

proxkube ist ein privates Projekt. Was auf echten Servern geprüft ist und was nicht, steht immer in der [README](https://github.com/MarcelSchindel/proxkube/blob/main/README.de.md#was-ist-das). Mach [Sicherungen](backup) von allem, was du nicht verlieren darfst.
