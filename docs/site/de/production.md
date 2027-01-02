# Vorlage für den produktiven Einsatz
Eine Vorlage für einen Cluster, auf den du dich verlassen willst.

```
proxkube production plan                            # was sie einstellt und was fehlt
proxkube production setup --domain k8s.example.net
proxkube production up
```

In der Windows-App wählst du sie in der Einrichtung oder unter **Cluster**.

## Was sie einstellt

- **Verschlüsselt**: Passwörter in Kubernetes und in seinen Sicherungen, dazu der Verkehr zwischen den Nodes
- **Streng**: ein Protokoll, wer was geändert hat, Regeln für jede App, SSH nur mit Schlüssel, Sicherheitsupdates von selbst
- **Getrennt**: Apps erreichen sich nicht gegenseitig, nur auf den Wegen, die sie brauchen
- **Überwacht**: Kyverno, Falco, Prometheus und Grafana
- **Gesichert**: der Cluster-Zustand jede Nacht, dazu jeden Sonntag Wartung
- **Hochverfügbar** ab drei Proxmox-Servern

Mit einer Domain bekommst du auch Zertifikate und eine Anmeldung für alle.

## Nur für einen neuen Cluster

Verschlüsselung und Netzwerk stehen mit der Installation fest. Ein bestehender Cluster lässt sich nicht umstellen. Richte einen neuen ein und hol deine Apps mit der [Sicherung](backup) hinüber.

## Was dir bleibt

1. Wähl ein Ziel für die [Daten deiner Apps](backup).
2. Bewahre eine Kopie der Konfiguration sicher auf. Darin stehen die Schlüssel für die Sicherungen.
3. Schütze [Proxmox selbst](security#proxmox-schützen).

## Prüfen

```
proxkube security
```

Das sieht auf den Nodes nach, ob der Schutz wirklich greift.
