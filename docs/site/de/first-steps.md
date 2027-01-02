# Erste Schritte
Der Cluster läuft. Und jetzt?

## Nachsehen, wie es ihm geht

In der Windows-App zeigt die **Übersicht** alle Nodes, Apps und Probleme. Im Terminal:

```
proxkube status      # Nodes und was darauf läuft
proxkube health      # geht es allen Add-ons gut?
```

## Eine gute Grundlage

Diese Add-ons sind für fast jeden Cluster sinnvoll. Installiere sie in dieser Reihenfolge, proxkube sagt dir, wenn etwas fehlt:

1. **longhorn** – Speicher, der auf mehrere Nodes kopiert wird. Auf einem einzelnen Node ist `local-path` leichter.
2. **metallb** – gibt dem Cluster eine Adresse in deinem Heimnetz. Auf gemieteten Servern nicht nötig.
3. **traefik** – bringt Besucher zur richtigen App.
4. **homepage** – eine Startseite mit allen deinen Apps.
5. **uptime-kuma** – meldet sich, wenn etwas nicht erreichbar ist.

```
proxkube addon install longhorn
```

Danach suchst du dir deine erste [App](apps) aus.

## Adressen und Passwörter

Passwörter, die du nicht festlegst, erzeugt proxkube selbst. Du findest sie in der Windows-App unter **Zugänge** oder mit:

```
proxkube secrets
```

## Jetzt schon sichern

Richte die [Sicherung deiner Apps](backup) ein, bevor du echte Daten hineinlegst, nicht erst danach.

## Die iPhone-App

```
proxkube addon install mobile
```

Damit kommt eine App auf deinen Home-Bildschirm, mit Zustand, Logs und Benachrichtigungen. Sie ist privat, über Tailscale oder unter deiner Domain hinter der Anmeldung. `proxkube mobile` zeigt QR-Code und Zugangscode noch einmal. `proxkube mobile new-code` meldet alle Geräte ab.

## Mehrere Cluster

Jeder Cluster hat seine eigene Konfiguration. In der Windows-App wechselst du auf der Übersicht, im Terminal mit `--config`:

```
proxkube --config test.env status
```
