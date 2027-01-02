# Rented servers at Hetzner
From an empty dedicated server to the cluster.

> [!NOTE]
> proxkube is an independent project, neither made nor supported by Hetzner Online GmbH. Orders and their costs are a matter between you and Hetzner.

proxkube sets up dedicated servers from the rescue system: Debian, Proxmox VE and the cluster. In the Windows app this is part of the setup.

## Access

Create a login in Robot under **Settings → Web service and app settings**. It is not your normal login.

```
export HETZNER_ROBOT_USER='#ws+…' HETZNER_ROBOT_PASSWORD='…'
proxkube hetzner servers
```

## Set up a server

```
proxkube hetzner setup --server 1234567 --install
```

> [!WARNING]
> This erases everything on the server. proxkube asks for its address before it starts.

For a highly available cluster, three to eight servers at **one location**:

```
proxkube hetzner setup --servers 1234567,1234568,1234569 --install
```

They are connected through a private network (vSwitch), which costs nothing.

## Order

```
proxkube hetzner offers --auction --min-ram 64 --ssd
proxkube hetzner order --auction --product 2781001          # only a test
proxkube hetzner order --auction --product 2781001 --buy    # for real
```

Without `--buy` nothing is ordered. With it you see the price first and confirm by typing.

## Costs and cancelling

> [!WARNING]
> A server costs money until it is cancelled at Hetzner. `proxkube destroy` only deletes the cluster on it.

```
proxkube hetzner costs
```

Cancel in Robot, or on the page **Hetzner** in the Windows app. Servers from the auction are billed by the hour. With `--cancel-after 4` proxkube cancels four hours after the delivery, but your computer has to be on for it.

Afterwards delete the DNS records that still point to the servers. Their addresses will belong to somebody else one day.

## What is open to the internet

- Ports 80, 443 and 6443 lead to the cluster.
- SSH accepts keys only.
- The Proxmox interface on port 8006 is reachable too. Set a long password, and [restrict it](security#protect-proxmox).
