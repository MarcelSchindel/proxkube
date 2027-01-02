# Domain and login
Reach your apps under a name, with a certificate and one login for all.

You can use your apps without a domain. With one, they get addresses such as `photos.example.com`, and the browser does not warn.

## What you need

- A domain whose DNS is at **Cloudflare**
- An API token from Cloudflare with two permissions: **Zone → DNS → Edit** and **Zone → Zone → Read**, limited to this one zone

A subdomain such as `k8s.example.com` is a good choice. Then the cluster does not get in the way of your website.

## Set it up

1. Enter the domain and the token in the configuration.
2. Install the add-ons `cert-manager`, `external-dns` and `traefik`.
3. Every app you install from now on gets its address and its certificate by itself.

> [!WARNING]
> Treat the token like a password. Whoever has it can change your DNS records.

## From the internet, or only at home

An entry in DNS does not make an app reachable from the internet. At home your router has to forward ports 80 and 443 to the cluster as well. Without that, the addresses work in your own network only.

To reach an app on the way without opening a port, use **Tailscale**:

```
proxkube addon install tailscale
proxkube addon expose monitoring tailnet    # only for your own devices
proxkube addon expose monitoring public     # as before
```

Keep admin interfaces such as Longhorn or Grafana on the tailnet, or behind the login.

## One login for all

```
proxkube addon install authentik
```

Authentik connects by itself with Grafana, Gitea, Argo CD and Harbor. Longhorn and others without a login of their own are protected by it. Members of the group `k8s-admins` are admins in the apps.

If Gitea or Argo CD already showed you as a normal user, log out and in again after you have joined the group.

## A new address does not open

Wait some minutes. If you opened it too early, your router or computer may remember for up to half an hour that the name did not exist. Another network, such as that of your phone, shows whether that is the reason.
