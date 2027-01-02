# Status API
Let other programs ask how your cluster is doing.

Home Assistant, a display on the wall or your own script can ask for the state of the cluster. The key for it can **only read**. It gets no passwords and cannot change anything. The API runs in the cluster, so your computer may be off.

## Switch it on

It belongs to the [iPhone app](first-steps#the-iphone-app), so that add-on has to be installed:

```
proxkube addon install mobile
proxkube mobile api on
```

In the Windows app: **Access** → **proxkube Mobile** → **Status API**.

You get an address and a key. The key is shown only once. If it gets lost, make a new one.

> [!NOTE]
> The address is the one of the iPhone app. If that is in your tailnet, the other program needs Tailscale too. With your own domain the status API is reachable without the login of Authentik, protected by its key.

## Try it

```
curl -H 'Authorization: Bearer pk_…' https://proxkube.example.ts.net/api/v1/status
```

The answer, shortened:

```
{
  "ok": false,
  "stale": false,
  "time": "2027-01-02T12:00:00Z",
  "cluster": "homelab",
  "problems": [{"id": "k8s:app:media/Deployment/jellyfin", "critical": true, "text": "jellyfin is not running", "since": "2027-01-02T11:40:00Z"}],
  "nodes": [{"name": "worker-1", "role": "worker", "ready": true, "cpu_percent": 12, "memory_percent": 48, "pods": 31}],
  "apps": [{"namespace": "media", "name": "jellyfin", "ok": false, "ready": 0, "want": 1}],
  "certificates": [{"name": "traefik/wildcard", "expires": "2027-03-20T08:00:00Z", "days": 76}],
  "backup": {"ok": true, "last_run": "2027-01-02T01:30:00Z", "last_success": "2027-01-02T01:41:00Z"},
  "updates": [{"addon": "traefik", "installed": "43.0.0", "latest": "43.4.0"}],
  "hosts": [{"name": "pve1", "online": true, "cpu_percent": 9, "memory_percent": 61}]
}
```

## What the fields mean

| Field | Meaning |
|---|---|
| `ok` | `true` if there is no problem and the data is fresh. Usually this one is enough |
| `stale` | `true` if the cluster has not answered for more than three minutes. The rest is old then |
| `problems` | what needs attention, and since when. An app that restarts for an update is not in it |
| `apps` | `ready` are the running pods, `want` is how many there should be |
| `backup` | the nightly [backup of the apps](backup). `null` if it is not set up, and empty times before the first run |
| `certificates` | the one that expires first comes first |
| `updates` | add-ons with a newer version |
| `hosts` | the Proxmox servers |

A value is `null` if it is not known, such as the memory without the add-on `metrics-server`. Backups of the cluster state and VM snapshots are not included.

With `?lang=de` the texts are in German.

## Only good or bad

`/api/v1/health` answers with **200** if all is well and with **503** if not. That suits programs that only look at this number. In Uptime Kuma create a monitor of the type HTTP and enter this under **Headers**:

```
{"Authorization": "Bearer pk_…"}
```

Use an Uptime Kuma outside of the cluster for it. One inside fails together with it.

## Home Assistant

In `secrets.yaml`:

```
proxkube_key: "Bearer pk_…"
```

In `configuration.yaml`:

```
rest:
  - resource: https://proxkube.example.ts.net/api/v1/status
    scan_interval: 60
    headers:
      Authorization: !secret proxkube_key
    binary_sensor:
      - name: "Cluster problem"
        device_class: problem
        value_template: "{{ not value_json.ok }}"
      - name: "Cluster backup problem"
        device_class: problem
        value_template: "{{ value_json.backup is not none and not value_json.backup.ok }}"
    sensor:
      - name: "Cluster problems"
        value_template: "{{ value_json.problems | count }}"
        json_attributes:
          - problems
```

Restart Home Assistant. Then you can show the values, or get a message when "Cluster problem" switches on.

## Lost the key, or no longer needed

```
proxkube mobile api new-key    # the old one stops working
proxkube mobile api off
```

## What you can rely on

Fields may be added under `/api/v1`, but none goes away or changes its meaning. If that is ever necessary, there will be a `/api/v2` next to it.
