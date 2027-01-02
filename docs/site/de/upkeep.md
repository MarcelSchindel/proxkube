# Am Laufen halten
Updates, Wartung und mehr Platz.

## proxkube selbst

Die Windows-App aktualisiert sich unter **Updates**. Im Terminal: `proxkube update`.

## Kubernetes

```
proxkube upgrade --plan            # was passieren würde
proxkube upgrade --to v1.38.0
```

Ein Node nach dem anderen wird geleert und aktualisiert. Apps ziehen dabei um und sind kurz weg. Mach vorher einen [Snapshot](backup#vm-snapshots).

## Das Betriebssystem

```
proxkube os-upgrade
```

Installiert die neuesten Pakete, Node für Node, und startet neu, wo es nötig ist.

## Einmal pro Woche von selbst

```
proxkube maintenance on --day 0 --hour 3
```

Jeden Sonntag um 3 Uhr: ein Snapshot, eine geprüfte Sicherung und die Zertifikate. Mit `--updates` auch Updates der Add-ons.

## Arbeiten an einem Server

```
proxkube node drain worker-1       # alle Apps umziehen
proxkube node uncordon worker-1    # wieder freigeben
```

## Mehr Worker

```
proxkube scale add 1
proxkube scale remove worker-3
```

Auch ein Raspberry Pi oder Mini-PC ohne Proxmox kann mitmachen, mit Ubuntu oder Debian:

```
proxkube node-join --host 192.168.1.50 --user pi --name pi1
```

## Mehr Speicher oder CPU

```
proxkube vm-resize --list
proxkube vm-resize worker-1 --memory 8192 --cores 4
```

## Zertifikate von Kubernetes

Sie gelten ein Jahr. Die wöchentliche Wartung erneuert sie. Von Hand: `proxkube cert-rotate`.

## Den Cluster löschen

```
proxkube destroy
```

Das löscht alle VMs des Clusters **mit allen Daten**. Du bestätigst es mit seinem Namen. Gemietete Server laufen weiter und kosten Geld, bis du sie kündigst.
