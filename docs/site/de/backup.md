# Sicherungen
Drei Arten, für drei Arten von Ärger.

| Was | Hilft, wenn | Wohin |
|---|---|---|
| **Daten der Apps** | Fotos, Dokumente oder eine ganze App weg sind, oder die Server | auf ein NAS, eine Platte, S3 oder einen Server mit SSH, verschlüsselt |
| **Cluster-Zustand** | Einstellungen in Kubernetes verloren gingen | auf die Control-Planes und als Datei auf deinen Computer |
| **VM-Snapshots** | ein Upgrade schiefging | auf dieselben Platten wie die VMs |

Die erste ist die wichtigste. Die anderen beiden helfen nicht, wenn dein Server kaputt ist, solange sie nur auf ihm liegen.

## Die Daten deiner Apps

Wähl einmal ein Ziel. Ab dann läuft es jede Nacht:

```
proxkube app-backup setup --nas 192.168.1.5:/volume1/backup
proxkube app-backup setup --disk /mnt/usb
proxkube app-backup setup --s3 https://fsn1.your-objectstorage.com/mein-bucket
proxkube app-backup setup --sftp benutzer@server:/pfad
```

Die Apps werden im laufenden Betrieb kopiert. Am Ende wird jede für einige Sekunden angehalten, damit Datenbank und Dateien zusammenpassen.

> [!WARNING]
> Die Sicherung ist verschlüsselt. Ohne ihr Passwort kann niemand sie lesen, auch du nicht. Es steht in der Konfiguration auf deinem Computer. Bewahre eine Kopie woanders auf, zum Beispiel im Passwort-Manager.

## Eine App zurückholen

```
proxkube app-backup list
proxkube app-backup restore immich
```

Das ersetzt die Daten der App durch die aus der Sicherung. Es klappt auch auf einem neuen Cluster.

## Einmal ausprobieren

Eine Sicherung, die du nie zurückgeholt hast, ist nur eine Hoffnung. Leg in einer App etwas an, sichere sie mit `proxkube app-backup run`, lösch es und hol es zurück.

## Der Cluster-Zustand

```
proxkube etcd-snap create
proxkube etcd-snap verify                 # lässt er sich zurückholen?
proxkube etcd-snap download               # eine Kopie auf deinen Computer
proxkube backup-schedule enable-etcd      # jede Nacht
```

Darin steht, was Kubernetes weiß, zum Beispiel Apps, Einstellungen und Passwörter, aber nicht die Daten in den Volumes. Beim Zurücksetzen springt der ganze Cluster auf diesen Zeitpunkt.

Mit der [Vorlage für den produktiven Einsatz](production) sind die Passwörter darin verschlüsselt. Dann brauchst du auch den Schlüssel `SECRETS_ENCRYPTION_KEY` aus der Konfiguration.

## VM-Snapshots

```
proxkube vm-snap create vor-upgrade
proxkube vm-snap list
```

Sie gehen schnell und sind gut vor einem Upgrade. Lösch sie danach wieder, denn sie wachsen.
