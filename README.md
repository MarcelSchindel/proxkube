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
- **28 add-ons** — Traefik, cert-manager, Longhorn, Authentik, Vault, Grafana/Prometheus, ArgoCD, Harbor and more, each with ingress, DNS, TLS and SSO wired up
- **App catalog** — Jellyfin, Immich, Paperless-ngx, Nextcloud, AdGuard Home … or your own `docker-compose.yml`
- **Your own Helm values** on top of everything proxkube generates
- **Day-2 operations** — upgrades, certificate rotation, etcd/VM snapshots, backups, scaling, VM resize
- **Three ways to drive it** — Windows desktop app, interactive TUI, scriptable CLI

## Get started

**Windows:** download `ProxkubeDesktop-Setup.exe` from the [latest desktop release](https://github.com/MarcelSchindel/proxkube/releases) — the setup wizard does the rest. No admin rights needed.

**Linux / CLI:**

```bash
curl -fsSL https://github.com/MarcelSchindel/proxkube/releases/download/latest/proxkube-linux-amd64 \
  -o /usr/local/bin/proxkube && chmod +x /usr/local/bin/proxkube

cp configs/proxkube.env.example homelab.env   # fill in Proxmox host, token, IPs
proxkube --config homelab.env                  # interactive TUI
proxkube --config homelab.env install          # or straight from the CLI
```

## Usage

```bash
proxkube --config homelab.env status                 # nodes, workloads, add-ons
proxkube --config homelab.env addon install traefik  # install an add-on
proxkube --config homelab.env addon values traefik   # show / override Helm values
proxkube --config homelab.env ha suggest --workers 3 # plan HA across Proxmox hosts
proxkube help                                        # all commands
```

All options are documented in [`configs/proxkube.env.example`](configs/proxkube.env.example).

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

[MIT](LICENSE) — proxkube is an independent project, not affiliated with Proxmox Server Solutions GmbH or any other company mentioned here.
