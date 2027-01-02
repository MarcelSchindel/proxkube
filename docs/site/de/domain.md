# Domain und Anmeldung
Deine Apps unter einem Namen, mit Zertifikat und einer Anmeldung für alle.

Deine Apps funktionieren auch ohne Domain. Mit einer bekommen sie Adressen wie `fotos.example.com`, und der Browser warnt nicht.

## Was du brauchst

- Eine Domain, deren DNS bei **Cloudflare** liegt
- Einen API-Token von Cloudflare mit zwei Rechten: **Zone → DNS → Bearbeiten** und **Zone → Zone → Lesen**, nur für diese eine Zone

Eine Unterdomain wie `k8s.example.com` ist eine gute Wahl. So kommt der Cluster deiner Website nicht in die Quere.

## Einrichten

1. Trag Domain und Token in der Konfiguration ein.
2. Installiere die Add-ons `cert-manager`, `external-dns` und `traefik`.
3. Jede App, die du ab jetzt installierst, bekommt ihre Adresse und ihr Zertifikat von selbst.

> [!WARNING]
> Behandle den Token wie ein Passwort. Wer ihn hat, kann deine DNS-Einträge ändern.

## Aus dem Internet oder nur zu Hause

Ein Eintrag im DNS macht eine App noch nicht aus dem Internet erreichbar. Zu Hause muss dein Router zusätzlich die Ports 80 und 443 zum Cluster weiterleiten. Ohne das funktionieren die Adressen nur in deinem eigenen Netz.

Willst du eine App unterwegs erreichen, ohne einen Port zu öffnen, nimm **Tailscale**:

```
proxkube addon install tailscale
proxkube addon expose monitoring tailnet    # nur für deine eigenen Geräte
proxkube addon expose monitoring public     # wie vorher
```

Verwaltungsseiten wie Longhorn oder Grafana gehören ins Tailnet oder hinter die Anmeldung.

## Eine Anmeldung für alle

```
proxkube addon install authentik
```

Authentik verbindet sich von selbst mit Grafana, Gitea, Argo CD und Harbor. Longhorn und andere ohne eigene Anmeldung werden davon geschützt. Mitglieder der Gruppe `k8s-admins` sind in den Apps Admin.

Hat dich Gitea oder Argo CD schon als normalen Benutzer angezeigt, melde dich nach der Aufnahme in die Gruppe einmal ab und wieder an.

## Eine neue Adresse öffnet sich nicht

Warte ein paar Minuten. Hast du sie zu früh geöffnet, merken sich Router oder Computer manchmal bis zu einer halben Stunde, dass es den Namen nicht gab. Ein anderes Netz, zum Beispiel das deines Handys, zeigt, ob es daran liegt.
