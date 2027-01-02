# Apps
Install apps from the catalog, or bring your own container.

## From the catalog

In the Windows app under **Apps**, in the terminal:

```
proxkube app list
proxkube app install jellyfin
proxkube app login jellyfin      # address and password
```

{{catalog}}

Before an installation proxkube checks whether the app still fits into the memory. There are also bundles, such as `medien` with Jellyfin and Immich.

## Your own container

From an image:

```
proxkube app deploy --name blog --image ghost:6 --port 2368 --volume /var/lib/ghost/content=5Gi
```

Or from a `docker-compose.yml` you already have:

```
proxkube app deploy --name blog --compose docker-compose.yml
```

Always give a version such as `ghost:6`. With `latest` nobody knows later what runs there.

## Update

```
proxkube app updates             # what has a newer version
proxkube app update nextcloud
```

proxkube saves the app first. If the new version does not work, it goes back to the old one with its data. For that you need a [backup target](backup).

## Remove

```
proxkube app remove jellyfin               # with its data
proxkube app remove jellyfin --keep-data   # the data stays
```

## Change an add-on

Add-ons are Helm charts, and you can change all their values. proxkube keeps yours, also when it updates the add-on:

```
proxkube addon values traefik              # show
proxkube addon values traefik --save my.yaml
proxkube addon values traefik --reset
```

In the Windows app this is under **Add-ons**. If your apps follow Git, change the values [there](gitops).
