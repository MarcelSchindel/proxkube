# GitOps
Deine Apps folgen einem Git-Repository.

Bei GitOps steht der Zustand deiner Apps in Dateien. Du änderst eine, und der Cluster zieht nach. Jede Änderung lässt sich später nachlesen und zurücknehmen. Um proxkube zu benutzen, brauchst du das nicht.

**Gitea** speichert die Dateien. **Argo CD** oder **Flux** bringt sie in den Cluster. Argo CD hat eine Oberfläche im Browser, Flux ist schlanker und hat keine.

## Einrichten

```
proxkube addon install gitea
proxkube addon install argocd      # oder flux
proxkube gitops plan               # eine Vorschau, ändert nichts
proxkube gitops setup
```

In der Windows-App ist das die Seite **GitOps**, mit derselben Vorschau. Apps können dabei einmal neu starten.

## Was Git folgt

| Gruppe | Was es bedeutet |
|---|---|
| **Folgt Git** | Apps wie Homepage, Monitoring, Uptime Kuma und Vaultwarden. Änderungen kommen nach wenigen Minuten an |
| **Wird nur verglichen** | das Fundament, zum Beispiel Speicher und Netzwerk. Du siehst, wenn es abweicht. Git kann es nicht ändern, ein Fehler dort legt also nichts lahm |
| **Nicht in Git** | Add-ons, die ein Passwort in ihren Werten brauchen, zum Beispiel Gitea und Authentik |

Einige Add-ons lassen sich in die erste Gruppe holen: `proxkube gitops follow falco on`.

## Etwas ändern

Auf der Seite **GitOps** unter **Werte**, in Gitea im Repository `proxkube/cluster` oder mit deinem eigenen Git-Programm.

> [!WARNING]
> Schreib nie ein Passwort in eine Datei in Git. Es bliebe für immer im Verlauf. proxkube speichert eine solche Datei nicht, Gitea schon.

## Zurücknehmen

```
proxkube gitops history homepage
proxkube gitops rollback homepage --id 1a2b3c4d5e
```

Der frühere Stand wird als neue Änderung geschrieben, der Verlauf bleibt also vollständig. Die Daten der App ändern sich dadurch nicht.

## Aktualisieren

Add-ons aktualisierst du wie bisher mit proxkube. Es schreibt den neuen Stand nach Git. Was du dort selbst geändert hast, bleibt erhalten.

## Argo CD: nicht den Löschknopf benutzen

Er entfernt die App aus dem Cluster. proxkube sperrt den Knopf, sobald Argo CD mit Version 1.6.71 oder neuer aktualisiert wurde. Willst du GitOps beenden, nimm stattdessen das hier. Alle Apps laufen weiter:

```
proxkube gitops off
```

Um zwischen Argo CD und Flux zu wechseln, schaltest du es ab und richtest es mit dem anderen wieder ein.
