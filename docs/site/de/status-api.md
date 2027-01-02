# Status-API
Andere Programme fragen lassen, wie es deinem Cluster geht.

Home Assistant, eine Anzeige an der Wand oder dein eigenes Skript können den Zustand des Clusters abfragen. Der Schlüssel dafür darf **nur lesen**. Er bekommt keine Passwörter zu sehen und kann nichts ändern. Die API läuft im Cluster, dein Computer darf also aus sein.

## Einschalten

Sie gehört zur [iPhone-App](first-steps#die-iphone-app), dieses Add-on muss also installiert sein:

```
proxkube addon install mobile
proxkube mobile api on
```

In der Windows-App: **Zugänge** → **proxkube Mobile** → **Status-API**.

Du bekommst eine Adresse und einen Schlüssel. Der Schlüssel wird nur einmal gezeigt. Geht er verloren, erzeugst du einen neuen.

> [!NOTE]
> Die Adresse ist die der iPhone-App. Liegt sie in deinem Tailnet, braucht auch das andere Programm Tailscale. Mit eigener Domain ist die Status-API ohne die Anmeldung von Authentik erreichbar, geschützt durch ihren Schlüssel.

## Ausprobieren

```
curl -H 'Authorization: Bearer pk_…' 'https://proxkube.example.ts.net/api/v1/status?lang=de'
```

Die Antwort, gekürzt:

```
{
  "ok": false,
  "stale": false,
  "time": "2027-01-02T12:00:00Z",
  "cluster": "homelab",
  "problems": [{"id": "k8s:app:media/Deployment/jellyfin", "critical": true, "text": "jellyfin läuft nicht", "since": "2027-01-02T11:40:00Z"}],
  "nodes": [{"name": "worker-1", "role": "worker", "ready": true, "cpu_percent": 12, "memory_percent": 48, "pods": 31}],
  "apps": [{"namespace": "media", "name": "jellyfin", "ok": false, "ready": 0, "want": 1}],
  "certificates": [{"name": "traefik/wildcard", "expires": "2027-03-20T08:00:00Z", "days": 76}],
  "backup": {"ok": true, "last_run": "2027-01-02T01:30:00Z", "last_success": "2027-01-02T01:41:00Z"},
  "updates": [{"addon": "traefik", "installed": "43.0.0", "latest": "43.4.0"}],
  "hosts": [{"name": "pve1", "online": true, "cpu_percent": 9, "memory_percent": 61}]
}
```

## Was die Felder bedeuten

| Feld | Bedeutung |
|---|---|
| `ok` | `true`, wenn es kein Problem gibt und die Daten frisch sind. Meist genügt das schon |
| `stale` | `true`, wenn der Cluster seit mehr als drei Minuten nicht antwortet. Der Rest ist dann alt |
| `problems` | was Aufmerksamkeit braucht und seit wann. Eine App, die für ein Update neu startet, steht nicht darin |
| `apps` | `ready` sind die laufenden Pods, `want` ist, wie viele es sein sollen |
| `backup` | die nächtliche [Sicherung der Apps](backup). `null`, wenn sie nicht eingerichtet ist. Vor dem ersten Lauf sind die Zeiten leer |
| `certificates` | das zuerst ablaufende steht oben |
| `updates` | Add-ons mit einer neueren Version |
| `hosts` | die Proxmox-Server |

Ein Wert ist `null`, wenn er nicht bekannt ist, zum Beispiel der Speicher ohne das Add-on `metrics-server`. Sicherungen des Cluster-Zustands und VM-Snapshots sind nicht enthalten.

Mit `?lang=de` sind die Texte deutsch, ohne das englisch.

## Nur gut oder schlecht

`/api/v1/health` antwortet mit **200**, wenn alles in Ordnung ist, und sonst mit **503**. Das passt für Programme, die nur auf diese Zahl sehen. In Uptime Kuma legst du einen Monitor vom Typ HTTP an und trägst bei den **Headern** ein:

```
{"Authorization": "Bearer pk_…"}
```

Nimm dafür ein Uptime Kuma außerhalb des Clusters. Eines darin fällt mit ihm zusammen aus.

## Home Assistant

In der `secrets.yaml`:

```
proxkube_key: "Bearer pk_…"
```

In der `configuration.yaml`:

```
rest:
  - resource: https://proxkube.example.ts.net/api/v1/status?lang=de
    scan_interval: 60
    headers:
      Authorization: !secret proxkube_key
    binary_sensor:
      - name: "Cluster Problem"
        device_class: problem
        value_template: "{{ not value_json.ok }}"
      - name: "Cluster Sicherung"
        device_class: problem
        value_template: "{{ value_json.backup is not none and not value_json.backup.ok }}"
    sensor:
      - name: "Cluster Probleme"
        value_template: "{{ value_json.problems | count }}"
        json_attributes:
          - problems
```

Starte Home Assistant neu. Danach kannst du die Werte anzeigen oder dir eine Nachricht schicken lassen, sobald „Cluster Problem“ anspringt.

## Schlüssel verloren, oder nicht mehr gebraucht

```
proxkube mobile api new-key    # der alte gilt dann nicht mehr
proxkube mobile api off
```

## Worauf du dich verlassen kannst

Unter `/api/v1` können Felder dazukommen, aber keines verschwindet oder ändert seine Bedeutung. Sollte das einmal nötig sein, gibt es daneben ein `/api/v2`.
