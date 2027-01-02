# Wenn etwas nicht klappt
Schritt für Schritt zur Ursache.

## Zuerst nachsehen

1. Windows-App: **Übersicht** → **Probleme & Lösungen**. Terminal: **Health**. Beide nennen die Ursache und was hilft.
2. `proxkube doctor` prüft Zugang, Speicher, Adressen und DNS.
3. `proxkube audit` sieht sich den ganzen Cluster an und ändert nichts.

## Die Installation ist fehlgeschlagen

Starte sie noch einmal. proxkube hat die VMs des gescheiterten Versuchs entfernt. Ging dein Computer mittendrin aus, findet der nächste Start die unfertigen VMs und entfernt sie. VMs, die es nicht selbst angelegt hat, fasst es nie an.

Häufige Gründe:

- **Eine Adresse ist belegt.** Nimm Adressen außerhalb des DHCP-Bereichs deines Routers.
- **Zu wenig Speicher.** Nimm weniger oder kleinere VMs.
- **Der Computer erreicht die VMs nicht.** Er muss im selben Netz sein oder einen Weg dorthin haben.

## Eine App öffnet sich nicht

1. Läuft sie? Sieh in der Windows-App unter **Architektur** nach oder mit `proxkube status`.
2. Gibt es ihren Namen? `nslookup fotos.example.com`
3. Hast du sie zu früh geöffnet? Siehe [Eine neue Adresse öffnet sich nicht](domain#eine-neue-adresse-öffnet-sich-nicht).
4. Sieh in die Logs: Seite **Logs** oder `proxkube logs traefik`.

## Kein Speicher, oder ein Pod wartet

Meist ist kein Platz für eine weitere Kopie. Sieh in Longhorn nach, schaff Platz oder verringere die Zahl der Kopien.

## Ein Update hat eine App beschädigt

- Apps aus dem Katalog kehren von selbst zurück, wenn ein [Ziel für die Sicherung](backup) eingerichtet ist.
- Apps, die Git folgen: [Nimm die Änderung zurück](gitops#zurücknehmen).
- Sonst hol sie aus der Sicherung zurück.

## Um Hilfe bitten

Erstell in der Windows-App unter **Einstellungen** einen Fehlerbericht. Er lässt Passwörter weg, soweit proxkube sie erkennt, aber sieh ihn durch, bevor du ihn weitergibst. Öffne dann ein [Issue auf GitHub](https://github.com/MarcelSchindel/proxkube/issues).
