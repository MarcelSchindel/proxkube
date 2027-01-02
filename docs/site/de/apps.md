# Apps
Apps aus dem Katalog installieren oder eigene Container mitbringen.

## Aus dem Katalog

In der Windows-App unter **Apps**, im Terminal:

```
proxkube app list
proxkube app install jellyfin
proxkube app login jellyfin      # Adresse und Passwort
```

{{catalog}}

Vor der Installation prüft proxkube, ob die App noch in den Speicher passt. Es gibt auch fertige Pakete, zum Beispiel `medien` mit Jellyfin und Immich.

## Ein eigener Container

Aus einem Image:

```
proxkube app deploy --name blog --image ghost:6 --port 2368 --volume /var/lib/ghost/content=5Gi
```

Oder aus einer `docker-compose.yml`, die du schon hast:

```
proxkube app deploy --name blog --compose docker-compose.yml
```

Gib immer eine Version an, zum Beispiel `ghost:6`. Bei `latest` weiß später niemand, was dort läuft.

## Aktualisieren

```
proxkube app updates             # wofür es eine neuere Version gibt
proxkube app update nextcloud
```

proxkube sichert die App vorher. Läuft die neue Version nicht, kehrt es mit den Daten zur alten zurück. Dafür brauchst du ein [Ziel für die Sicherung](backup).

## Entfernen

```
proxkube app remove jellyfin               # mit ihren Daten
proxkube app remove jellyfin --keep-data   # die Daten bleiben
```

## Ein Add-on anpassen

Add-ons sind Helm-Charts, und du kannst alle ihre Werte ändern. proxkube behält deine, auch beim Aktualisieren:

```
proxkube addon values traefik              # ansehen
proxkube addon values traefik --save meine.yaml
proxkube addon values traefik --reset
```

In der Windows-App geht das unter **Add-ons**. Folgen deine Apps Git, änderst du die Werte [dort](gitops).
