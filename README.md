<div align="center">

# ⎈ proxkube

**Kubernetes on Proxmox VE — fully automated.**

From a bare Proxmox host to a production-ready cluster with TLS, SSO, monitoring and GitOps.<br>
One Go binary, plus a Windows desktop app on top.

[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go)](https://go.dev)
[![Kubernetes](https://img.shields.io/badge/Kubernetes-latest%20stable-326CE5?style=flat-square&logo=kubernetes&logoColor=white)](https://kubernetes.io)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue?style=flat-square)](LICENSE)

[Website](https://proxkube.dev) · [Desktop app](desktop/README.md) · [Security](SECURITY.md)

</div>

---

## Features

- **Fully automated** — cloud-init template, VMs, kubeadm, CNI (Flannel, Calico, Cilium), resumable if anything aborts
- **High availability** — control planes, load-balancer pair and workers spread across several Proxmox hosts, with failover test
- **iPhone app** — status, logs and push notifications on your home screen, over Tailscale: `proxkube addon install mobile`
- **29 add-ons** — Traefik, cert-manager, Longhorn, Authentik, Vault, Grafana/Prometheus, ArgoCD, Harbor and more, each with ingress, DNS, TLS and SSO wired up
- **App catalog** — Jellyfin, Immich, Paperless-ngx, Nextcloud, AdGuard Home … or your own `docker-compose.yml`
- **Your own Helm values** on top of everything proxkube generates
- **Day-2 operations** — upgrades, certificate rotation, etcd/VM snapshots, backups, scaling, VM resize
- **Hetzner (preview)** — turns a rented dedicated server from the rescue system into a finished cluster, and can order one
- **Three ways to drive it** — Windows desktop app, interactive TUI, scriptable CLI

## Get started

**Windows:** download `ProxkubeDesktop-Setup.exe` from the [latest desktop release](https://github.com/MarcelSchindel/proxkube/releases) — the setup wizard does the rest. No admin rights needed.

**Linux / CLI:**

```bash
curl -fsSL https://proxkube.dev/install.sh | sh

proxkube init      # creates ~/.config/proxkube/proxkube.env (commented example)
proxkube           # TUI: Settings › Config Editor, then Cluster Management › Install
proxkube install   # or straight from the CLI
```

## Usage

```bash
proxkube status                      # nodes, workloads, add-ons
proxkube addon install traefik       # install an add-on
proxkube addon values traefik        # show / override Helm values
proxkube ha suggest --workers 3      # plan HA across Proxmox hosts
proxkube help                        # all commands (--config <file> for other clusters)
```

All options are documented in [`configs/proxkube.env.example`](configs/proxkube.env.example).

## On a Hetzner server (preview)

> **Not affiliated with Hetzner.** proxkube is an independent open-source project. It is neither made, endorsed nor supported by Hetzner Online GmbH and only uses their public interfaces, with your own account. Orders and their costs are a matter between you and Hetzner. "Hetzner" is a trademark of its owner.

```bash
export HETZNER_ROBOT_USER='#ws+…' HETZNER_ROBOT_PASSWORD='…'   # Robot → Settings → Web service

proxkube hetzner servers                                  # what you already rent
proxkube hetzner setup --server 1234567 --install         # ERASES it: Debian 13, Proxmox VE 9, cluster

proxkube hetzner offers --auction --min-ram 64 --ssd
proxkube hetzner order --auction --product 2781001        # test only; --buy orders for real
proxkube hetzner costs                                    # estimated costs so far
```

**Several servers, highly available.** Three to eight servers at one location become one Proxmox cluster with one Kubernetes cluster on top; any one server may fail. They are joined through a private Hetzner vSwitch (free), and every public address leads to the whole cluster. New and not yet tested on real servers.

```bash
proxkube hetzner order --auction --product 2781001,2781002,2781003   # test; --buy orders all three after one confirmation
proxkube hetzner setup --servers 1234567,1234568,1234569 --confirm <ip1>,<ip2>,<ip3> --replicated-storage --install   # ERASES them
```

An order is sent once, after you have seen the price and typed the server name (the offer number in the auction). The server costs money until you cancel it in Robot; `proxkube destroy` only deletes the cluster. With `--cancel-after 4` it is cancelled automatically four hours after the delivery, which needs this computer to be running (see `proxkube hetzner cancel-due`). Ports 80, 443 and 6443 of the public address lead to the cluster, SSH accepts keys only. Not yet tested on a wide range of servers.

## Requirements

- Proxmox VE 7+ with an API token and SSH access (root)
- A free IP range for the cluster VMs
- Optional: a domain (Cloudflare DNS) for public URLs and Let's Encrypt, Tailscale for tailnet-only access

## Build from source

```bash
git clone https://github.com/MarcelSchindel/proxkube && cd proxkube
go build -o proxkube ./cmd/proxkube
go test ./...
```

## License

[MIT](LICENSE) — proxkube is an independent project, not affiliated with Proxmox Server Solutions GmbH, Hetzner Online GmbH or any other company mentioned here.
