# Gemietete Server bei Hetzner
Vom leeren dedizierten Server zum Cluster.

> [!NOTE]
> proxkube ist ein unabhängiges Projekt und wird von der Hetzner Online GmbH weder hergestellt noch unterstützt. Bestellungen und ihre Kosten sind eine Sache zwischen dir und Hetzner.

proxkube richtet dedizierte Server aus dem Rescue-System ein: Debian, Proxmox VE und den Cluster. In der Windows-App gehört das zur Einrichtung.

## Zugang

Leg in Robot unter **Einstellungen → Webservice- und App-Einstellungen** einen Zugang an. Das ist nicht deine normale Anmeldung.

```
export HETZNER_ROBOT_USER='#ws+…' HETZNER_ROBOT_PASSWORD='…'
proxkube hetzner servers
```

## Einen Server einrichten

```
proxkube hetzner setup --server 1234567 --install
```

> [!WARNING]
> Das löscht alles auf dem Server. proxkube fragt vorher nach seiner Adresse.

Für einen hochverfügbaren Cluster drei bis acht Server am **selben Standort**:

```
proxkube hetzner setup --servers 1234567,1234568,1234569 --install
```

Sie werden über ein privates Netz (vSwitch) verbunden, das nichts kostet.

## Bestellen

```
proxkube hetzner offers --auction --min-ram 64 --ssd
proxkube hetzner order --auction --product 2781001          # nur ein Test
proxkube hetzner order --auction --product 2781001 --buy    # wirklich
```

Ohne `--buy` wird nichts bestellt. Mit `--buy` siehst du erst den Preis und bestätigst durch Eintippen.

## Kosten und Kündigung

> [!WARNING]
> Ein Server kostet Geld, bis er bei Hetzner gekündigt ist. `proxkube destroy` löscht nur den Cluster darauf.

```
proxkube hetzner costs
```

Kündige in Robot oder in der Windows-App auf der Seite **Hetzner**. Server aus der Börse werden stundengenau abgerechnet. Mit `--cancel-after 4` kündigt proxkube vier Stunden nach der Lieferung, dafür muss dein Computer aber an sein.

Lösch danach die DNS-Einträge, die noch auf die Server zeigen. Ihre Adressen gehören irgendwann jemand anderem.

## Was aus dem Internet erreichbar ist

- Die Ports 80, 443 und 6443 führen zum Cluster.
- SSH nimmt nur Schlüssel an.
- Auch die Proxmox-Oberfläche auf Port 8006 ist erreichbar. Leg ein langes Passwort fest und [schränk sie ein](security#proxmox-schützen).
