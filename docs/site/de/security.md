# Sicherheit
Was geschützt ist und worum du dich kümmern musst.

proxkube ist ein Werkzeug fürs Homelab und nicht zertifiziert. Die ganze Liste mit allen Einzelheiten steht in der [SECURITY.md](https://github.com/MarcelSchindel/proxkube/blob/main/SECURITY.md) (englisch).

## Ohne dein Zutun

- Passwörter, die du nicht festlegst, werden erzeugt und stehen nie im Log einer Installation.
- Die Windows-App verschlüsselt die Konfiguration mit deinem Windows-Konto.
- Bei Vaultwarden und Gitea kann sich niemand selbst registrieren.
- Jedes Add-on läuft mit den Regeln für Pods, mit denen es arbeiten kann.

## Was von deiner Wahl abhängt

| Thema | Was du brauchst |
|---|---|
| **Apps voneinander trennen** | Cilium oder Calico. Mit Flannel wirken die Regeln nicht, und jede App erreicht jede andere |
| **Passwörter in Kubernetes verschlüsseln** | die [Vorlage für den produktiven Einsatz](production) |
| **Zertifikate** | eine [Domain](domain) |
| **Eine Anmeldung** | das Add-on `authentik` |
| **Angriffe bemerken** | das Add-on `falco` |

## Proxmox schützen

Wer Proxmox kontrolliert, kontrolliert alles, was darauf läuft.

- Nimm ein langes Passwort für die Weboberfläche und Schlüssel für SSH.
- Mach Port 8006 zu Hause nie aus dem Internet erreichbar. Auf einem [gemieteten Server](hetzner) ist er es: Schränk ihn mit einer Firewall ein oder geh über Tailscale.
- Installiere die Updates von Proxmox.

## Geheimnisse hüten

- Leg `*.env`-Dateien nie in Git ab. Darin stehen Tokens und Passwörter.
- Die kubeconfig und der SSH-Schlüssel geben vollen Zugriff auf den Cluster.

## Prüfen

```
proxkube security
proxkube audit
```

In der Windows-App: **Zustand** → **Alles prüfen**.

## Eine Sicherheitslücke melden

Bitte kein öffentliches Issue öffnen. Nimm das [private Formular auf GitHub](https://github.com/MarcelSchindel/proxkube/security/advisories/new).
