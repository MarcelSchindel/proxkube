# First steps
The cluster runs. What now?

## See how it is doing

In the Windows app the **Overview** shows all nodes, apps and problems. In the terminal:

```
proxkube status      # nodes and what runs on them
proxkube health      # are all add-ons fine?
```

## A good basis

These add-ons make sense for almost every cluster. Install them in this order, proxkube tells you if something is missing:

1. **longhorn** – storage that is copied to several nodes. On a single node, `local-path` is lighter.
2. **metallb** – gives the cluster an address in your home network. Not needed on rented servers.
3. **traefik** – brings visitors to the right app.
4. **homepage** – a start page with all your apps.
5. **uptime-kuma** – tells you when something is not reachable.

```
proxkube addon install longhorn
```

Then choose your first [app](apps).

## Addresses and passwords

proxkube generates passwords that you do not set. You find them in the Windows app under **Access**, or with:

```
proxkube secrets
```

## Make a backup now

Set up the [backup of your apps](backup) before you put real data into them, not after.

## The iPhone app

```
proxkube addon install mobile
```

This puts an app on your home screen with status, logs and notifications. It is private, over Tailscale, or under your domain behind the login. `proxkube mobile` shows the QR code and the access code again. `proxkube mobile new-code` logs out all devices.

## Several clusters

Every cluster has a configuration of its own. In the Windows app you switch on the overview, in the terminal with `--config`:

```
proxkube --config test.env status
```
