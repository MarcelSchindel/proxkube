# Hochverfügbarkeit
Der Cluster läuft weiter, wenn ein Server ausfällt.

## Was du brauchst

Drei Proxmox-Server in einem gemeinsamen Proxmox-Cluster. Jeder trägt dann eine Control-Plane und einen Worker. Zwei Load-Balancer teilen sich eine Adresse. Ein beliebiger Server darf ausfallen.

Bei zwei Servern gibt ein Raspberry Pi oder Mini-PC die dritte Stimme.

## Planen

```
proxkube ha discover               # was da ist
proxkube ha suggest --workers 3    # wie die VMs verteilt würden
proxkube ha check
```

In der Windows-App übernimmt das die Einrichtung für mehrere Server.

## Speicher

Eine App kann nur umziehen, wenn ihre Daten auch auf einem anderen Server liegen. Bei Longhorn legst du mit `LONGHORN_REPLICA_COUNT` fest, wie viele Kopien es gibt. Zwei oder drei sind hier sinnvoll. Jede Kopie braucht noch einmal denselben Platz.

## Was ein Ausfall bedeutet

```
proxkube ha status
```

Das zeigt für jeden Server, was ohne ihn passieren würde.

- **Kubernetes** antwortet nach Sekunden wieder.
- **Apps ohne Daten** ziehen nach etwa einer Minute um.
- **Apps mit Daten** brauchen mehrere Minuten, weil der Cluster erst sicher sein muss, dass der alte Server wirklich weg ist.

Hochverfügbarkeit ersetzt keine [Sicherung](backup). Löschst du ein Foto, ist es auf allen Servern gelöscht.

## Testen

```
proxkube ha test --all --yes
```

> [!WARNING]
> Der Test schaltet VMs hart ab, wie bei einem Stromausfall. Er startet sie wieder und wartet, bis alles gesund ist, bevor der nächste folgt. Apps sind dabei immer wieder kurz weg.
