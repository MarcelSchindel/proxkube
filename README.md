<div align="center">

# ⎈ proxkube

**Full-stack Kubernetes lifecycle manager for Proxmox VE**

*Provision VMs · Bootstrap clusters · Manage 24 add-ons · Full GitOps — all from one binary*

[![Go 1.26](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go)](https://golang.org)
[![Kubernetes 1.36+](https://img.shields.io/badge/Kubernetes-1.36+-326CE5?style=flat-square&logo=kubernetes&logoColor=white)](https://kubernetes.io)
[![Platform](https://img.shields.io/badge/platform-linux%2Famd64-lightgrey?style=flat-square)]()
[![License](https://img.shields.io/badge/license-MIT-blue?style=flat-square)]()

</div>

---

## What is proxkube?

proxkube is a single static Go binary that manages the **complete lifecycle** of a Kubernetes cluster running on Proxmox VE — from cloning VMs to GitOps lockdown.

It replaces the usual patchwork of Ansible, Terraform, and shell scripts with one tool that knows about every layer of the stack:

- **VM provisioning** via the Proxmox REST API (clone, resize, start, destroy)
- **Cluster bootstrap** with `kubeadm` — single control-plane or HA with HAProxy + keepalived
- **CNI selection** — Flannel, Calico, or Cilium
- **24 built-in add-ons** installed via Helm with dependency management and post-install hooks
- **Full GitOps** via Gitea + ArgoCD — sync history, rollback, values editor, enforce mode
- **Day-2 operations** — cert rotation, upgrade preflight, backup scheduler, etcd/VM snapshots
- **Interactive TUI** — Bubbletea-based menu with violet/indigo theme; every command works headless too
- **Full destroy** — wipe VMs, DNS records, Tailscale devices, kubeconfig, known_hosts

---

## Features

| Area | Details |
|---|---|
| **Proxmox** | Hand-rolled REST client · API token auth · Clone semaphore · Lock-retry |
| **Kubernetes** | kubeadm bootstrap · HA control plane (HAProxy + keepalived) · Auto CSR approval |
| **Networking** | Flannel / Calico / Cilium · MetalLB · Traefik · External-DNS · Tailscale |
| **Storage** | Longhorn · Harbor registry |
| **Security** | cert-manager · Vault · External Secrets · Kyverno · Falco · Vaultwarden · Authentik OIDC |
| **Observability** | Prometheus/Grafana stack · Loki · Alertmanager · Uptime Kuma · Headlamp |
| **GitOps** | Gitea + ArgoCD · Woodpecker CI · Renovate · full sync/rollback TUI |
| **Backup** | etcd snapshots · VM snapshots · Velero · cron scheduling |
| **TUI** | Bubbletea menu · violet/indigo theme · works fully headless via CLI flags |
| **Architecture** | Single static binary · zero runtime deps · `internal/` packages with unit tests |

---

## Desktop app (Windows)

Prefer clicking over typing? **[proxkube Desktop](desktop/README.md)** is a native WinUI 3 app with proxkube, kubectl and helm
built in — it runs everything on your PC, nothing to install on the Proxmox host. Dashboard, cluster install/scale/destroy,
add-ons, GitOps, maintenance, audit and live logs.
Download `ProxkubeDesktop.zip` from the newest `desktop-v*` release.

---

## Quick start

### 1. Create a config file

```bash
cp configs/example.env k8s.env
```

Edit `k8s.env` with your Proxmox host, API token, IP ranges, and cluster name. See [Configuration](#configuration) for all options.

### 2. Run proxkube

```bash
# Interactive TUI (recommended for first use)
proxkube --config k8s.env

# Or run a command directly
proxkube --config k8s.env install
```

### 3. Install add-ons

```bash
proxkube --config k8s.env addon install traefik
proxkube --config k8s.env addon install monitoring
proxkube --config k8s.env addon install argocd
```

---

## Deploy targets

proxkube is **Proxmox-specific, not hoster-specific**. Anywhere Proxmox VE runs, proxkube runs. Two `DEPLOY_TARGET` modes are supported:

| Target | Use this when… | Examples |
|---|---|---|
| `onprem` (default) | VMs reach the LAN directly with their own IPs (DHCP or static) | Homelab boxes (NUC / Mini-PC / tower), self-hosted Proxmox in a colo, OVH bare-metal, NetCup root server, IONOS dedicated, Worldstream |
| `hetzner` | Single public IP, all VMs on a private bridge behind NAT (Hetzner Robot's standard dedicated layout) | Hetzner Dedicated bare-metal servers — proxkube auto-creates the `vmbr1` private bridge + NAT/masquerade + iptables port-forwards on the host |

The two paths share **all** of proxkube's logic — VM provisioning, kubeadm bootstrap, addons, GitOps, OIDC, Tailscale wiring. The `hetzner` path adds ~100 lines of host-network setup (private subnet defaults, port-forward rules) that no-op on every other target.

What you'll need on any target:
- A Proxmox VE host (8.x recommended) reachable via SSH
- A Proxmox API token (`root@pam!proxkube` or similar)
- An Ubuntu/Debian cloud image template (proxkube can auto-create one)
- A domain pointed at Cloudflare for cert-manager + external-dns (optional but recommended)

Cloud K8s services like AWS EKS, GCP GKE, Azure AKS, or DigitalOcean Kubernetes are **out of scope** by design — proxkube owns the whole stack from VM up.

### High availability over several Proxmox hosts

A cluster that survives the failure of a whole machine needs three "votes" – for etcd and for Proxmox itself.
proxkube spreads the VMs over the nodes of a Proxmox cluster and checks the result per host:

| Setting | Effect |
|---|---|
| `PROXMOX_NODES="pve1,pve2"` | Nodes to use. With local storage (`local-lvm`) VMs for other nodes are cloned on `PROXMOX_NODE` and migrated offline – no shared storage, no per-node template |
| `CP_PVE_NODES`, `WORKER_PVE_NODES`, `LB_PVE_NODES` | Pin each role to hosts (one entry per VM, repeated cyclically) |
| `LB_COUNT=2` + `LB_VIP` | Two HAProxy VMs with keepalived (MASTER/BACKUP, HAProxy health check) – the API address moves when a host fails |
| `CP_EXTERNAL_IPS` + `proxkube node-join --control-plane` | Third control plane on a Raspberry Pi / mini PC – the third etcd vote for two Proxmox hosts |
| `proxkube ha qdevice --host <ip> --user <u>` | corosync QDevice on that device – keeps the Proxmox cluster quorate when one of two hosts fails |
| `TRAEFIK_REPLICAS=2`, `ADDON_LONGHORN` + `LONGHORN_REPLICA_COUNT`, `ADDON_METALLB` | Ingress on two nodes, volumes mirrored across hosts, a LoadBalancer IP that moves |

To try it without buying hardware, [`scripts/ha-lab.sh`](scripts/HA-LAB.md) turns one rented bare-metal server
into a throw-away Proxmox cluster of nested VMs (shared L2, NAT, Tailscale) for a real HA deployment test.

`proxkube ha discover | suggest | check | status` shows the Proxmox cluster, proposes a placement and answers
"what happens when host X fails?" for every host; `proxkube ha test --node X` is a failover drill (powers off the
cluster VMs on X, checks the API through the cluster address, starts them again). proxkube Desktop wraps all of it
in the **Hochverfügbarkeit** wizard.

---

## Homelab Installer

The homelab installer sets up a production-grade HA Kubernetes cluster on a Proxmox VE host. It automates everything from VM provisioning to add-on configuration — no manual steps required after hitting Start.

Works the same on both deploy targets. The Hetzner-Dedicated path additionally configures the host's network bridge + NAT so VMs hidden behind a single public IP stay reachable; on `onprem` the VMs join your existing LAN and that step is skipped.

### Run the homelab installer

```bash
proxkube --config k8s.env
# → Homelab Installer → Start
```

The installer runs ~15 steps and takes 15–30 minutes depending on image pull times. After completion the OIDC setup wizard runs automatically if Authentik was selected.

---

### Phase 1 — Infrastructure

Everything below happens before any add-on is installed.

| Step | What happens |
|---|---|
| SSH keypair | Generates a dedicated keypair for Proxmox ↔ VM communication |
| Host network *(hetzner only)* | Creates `vmbr1` bridge + NAT/masquerade so VMs can reach the internet |
| Port forwarding *(hetzner only)* | `:80` / `:443` → Traefik NodePort · `:6443` → kube-apiserver (HAProxy VIP) |
| VM provisioning | Clones cloud-init template for LB, 3 CP nodes, N workers; resizes disk/CPU/RAM |
| HAProxy + keepalived | Configures HA load balancer with VIP — all `kubectl` traffic goes through the VIP |
| Kubernetes install | Installs `kubeadm`, `kubelet`, `kubectl`, `helm` on all nodes |
| Cluster bootstrap | `kubeadm init` on CP-1 · joins CP-2/CP-3 via the VIP · joins all workers |
| kube-apiserver TLS | Auto-detects Proxmox public IP and adds it as a cert SAN — no `APISERVER_EXTRA_SANS` needed |
| CNI | Installs selected CNI (Flannel / Calico / Cilium) |
| CSR approval | Auto-approves kubelet serving CSRs so `kubectl exec` / `kubectl logs` work immediately |
| Kubeconfig | Fetches kubeconfig to Proxmox host and optionally to your local machine |

---

### Phase 2 — Add-ons (install order)

Add-ons are installed sequentially in dependency order. Each one gets a full post-install hook that creates Ingress, DNS records, TLS certificates, and any service-specific configuration automatically.

| # | Add-on | What the post-install hook does |
|---|---|---|
| 1 | **metrics-server** | Enables `kubectl top` and HPA autoscaling |
| 2 | **metallb** | Assigns real IPs to LoadBalancer services |
| 3 | **cert-manager** | Creates ClusterIssuers for Let's Encrypt DNS-01 (wildcard) and HTTP-01 |
| 4 | **longhorn** | Sets up distributed block storage as the default StorageClass |
| 5 | **traefik** | Deploys ingress controller; creates BasicAuth secret for dashboard |
| 6 | **external-dns** | Configures Cloudflare DNS automation for all add-on subdomains |
| 7 | **tailscale** | Joins nodes to your tailnet; enables private access without open ports |
| 8 | **hubble-ui** | Enables Cilium network flow visualization (Cilium CNI only) |
| 9 | **gitea** | Self-hosted Git server; admin password auto-generated; **Authentik OIDC** (k8s-admins → admin + `proxkube/Owners` team), local password form hidden |
| 10 | **argocd** | GitOps controller; bootstraps app-of-apps pointing to Gitea; **Authentik OIDC** (k8s-admins → `role:admin`, others → `role:readonly`) |
| 11 | **flux** | Flux CD GitOps operator |
| 12 | **woodpecker** | CI/CD runner wired to Gitea via OAuth2 — inherits Authentik OIDC through Gitea |
| 13 | **renovate** | Automated dependency update PRs via CronJob |
| 14 | **authentik** | SSO/IdP; creates ForwardAuth middleware for Traefik; patches `email_verified=True`; creates `k8s-admins` group |
| 15 | **vault** | Initializes Vault; stores unseal keys in K8s Secret; enables kv-v2; **Authentik OIDC** (k8s-admins only via `bound_claims`) |
| 16 | **external-secrets** | Wires External Secrets Operator to Vault; creates `eso-reader` token + `vault-eso-token` Secret |
| 17 | **monitoring** | Deploys Prometheus + Grafana + Loki + Alertmanager; **Grafana → Authentik OIDC** (k8s-admins → GrafanaAdmin, others → Viewer); auto-redirects to Authentik |
| 18 | **harbor** | Container registry; admin password persisted; **Authentik OIDC** (k8s-admins → admin, others → user, auto-onboarded) |
| 19 | **vaultwarden** | Bitwarden-compatible password manager |
| 20 | **uptime-kuma** | Status page; auto-registers monitors for every installed add-on |
| 21 | **headlamp** | Kubernetes web UI; **Authentik OIDC** (k8s-admins only — uses OIDC ID token as kubeconfig token) |

Every add-on with a web UI gets:
- Ingress with the correct subdomain (`<addon>.<CLOUDFLARE_DOMAIN>`)
- TLS certificate via cert-manager + Let's Encrypt
- Cloudflare DNS A-record via external-dns
- Uptime Kuma monitor registered automatically

---

### Phase 3 — OIDC Setup (automatic)

After all add-ons are installed, the homelab installer prompts to run the OIDC setup. This is a separate step so it can also be re-run independently later.

| Step | What happens |
|---|---|
| Authentik OIDC provider | Creates `kubernetes` OAuth2/OIDC app in Authentik |
| Groups scope | Adds groups scope so kube-apiserver receives group membership |
| `k8s-admins` group | Creates group, adds `akadmin` and all Authentik admin users |
| kube-apiserver patch | Adds `--oidc-issuer-url`, `--oidc-username-claim=email`, `--oidc-groups-claim=groups` on all CP nodes |
| Hairpin NAT | iptables OUTPUT rules on all CP nodes so apiserver can reach Authentik through the public IP |
| ClusterRoleBinding | `oidc-k8s-admins` → `cluster-admin` for all `k8s-admins` members |
| CA cert | Saves cluster CA to `~/.kube/proxkube/ca.crt` on the Proxmox host |
| kubectl instructions | Prints exact commands to configure `kubectl` on your local machine |

---

### Security posture after a successful deployment

A completed homelab install reaches the following security baseline:

#### Network
| Control | Status |
|---|---|
| All cluster traffic encrypted (TLS) | ✓ cert-manager + Let's Encrypt wildcard cert |
| Internal VMs on private network only | ✓ `vmbr1` — not reachable from internet directly |
| Only ports 80, 443, 6443 open publicly | ✓ Host-level iptables PREROUTING rules |
| VPN access via Tailscale | ✓ All nodes on tailnet |

#### Authentication & Authorization
| Control | Status |
|---|---|
| `kubectl` access via Authentik OIDC only | ✓ kube-apiserver patched; group-based ClusterRoleBinding |
| Vault UI via Authentik OIDC only | ✓ `bound_claims={"groups":["k8s-admins"]}` |
| Headlamp UI via Authentik OIDC only | ✓ Deployment env vars + ID token used as kubeconfig token |
| Grafana via Authentik OIDC | ✓ k8s-admins → GrafanaAdmin, others → Viewer; local form hidden |
| ArgoCD via Authentik OIDC | ✓ k8s-admins → role:admin, others → role:readonly |
| Gitea + Woodpecker via Authentik OIDC | ✓ k8s-admins → admin + Owners team; UI password form + Explore hidden |
| Harbor via Authentik OIDC | ✓ k8s-admins → admin, others → user (auto-onboarded) |
| All admin UIs protected by Authentik ForwardAuth | ✓ Traefik middleware on Longhorn, Hubble UI |
| Passwords auto-generated, never hardcoded | ✓ Grafana, Gitea, Traefik dashboard, Vault unseal keys |
| Vault unseal keys stored in encrypted etcd | ✓ `vault-init-keys` Secret; etcd encryption at rest |

#### Kubernetes hardening
| Control | Status |
|---|---|
| Pod Security Admission active | ✓ `baseline` enforced cluster-wide; `privileged` only where required by the workload |
| RBAC — least privilege | ✓ Each add-on runs with a scoped ServiceAccount |
| No anonymous API access | ✓ kube-apiserver default |
| etcd accessible only from CP nodes | ✓ HA setup; etcd not exposed externally |

#### What is NOT hardened by default
| Gap | Mitigation |
|---|---|
| No network policy between namespaces | Install Kyverno or add NetworkPolicies manually; Cilium CNI supports this out of the box |
| Vault root token persisted in cluster | Run `proxkube vault auto-unseal enable`; move root token offline and delete the Secret after OIDC is confirmed working |
| Authentik is the single auth point | Back up Authentik DB (Longhorn snapshot or Velero) |

---

## OIDC Login with Authentik

proxkube integrates with [Authentik](https://goauthentik.io) to provide OIDC-based `kubectl` access. After installing the `authentik` add-on, run the OIDC setup:

```bash
proxkube --config k8s.env
# → OIDC → Setup (Authentik + kube-apiserver)
```

### What the OIDC setup does automatically

| Step | What happens |
|---|---|
| Authentik provider | Creates `kubernetes` OAuth2/OIDC provider with RS256 signing key |
| Email scope | Patches `email_verified: True` (Authentik ships with `False`) |
| Groups scope | Adds groups scope mapping to the provider |
| `k8s-admins` group | Creates group in Authentik, adds all admin users |
| kube-apiserver | Patches all CP nodes with `--oidc-issuer-url`, `--oidc-username-claim=email`, `--oidc-groups-claim=groups` |
| Hairpin NAT | Adds iptables OUTPUT rules on all CP nodes so apiserver can reach Authentik |
| ClusterRoleBinding | Creates `oidc-k8s-admins` → `cluster-admin` for the `k8s-admins` group |
| CA cert | Saves cluster CA to `~/.kube/proxkube/ca.crt` on the Proxmox host |

A full setup log is written to `<LogDir>/oidc-setup.log`.

### Set up kubectl on your local machine

After the OIDC setup completes, the log shows the exact commands to run. Copy them from the setup output or the log file:

```bash
cat /root/.k8s-cluster-logs/oidc-setup.log | grep -A 40 "Run on your local machine"
```

The commands look like this (values are filled in automatically):

```bash
# 1. Save CA certificate (fetch from Proxmox)
mkdir -p ~/.kube/proxkube
ssh root@<proxmox-host> "cat ~/.kube/proxkube/ca.crt" > ~/.kube/proxkube/ca.crt

# 2. Add cluster
kubectl config set-cluster k8s \
  --server=https://<public-ip>:6443 \
  --certificate-authority=$HOME/.kube/proxkube/ca.crt \
  --embed-certs=true

# 3. Add OIDC credentials
kubectl config set-credentials oidc-user \
  --exec-api-version=client.authentication.k8s.io/v1beta1 \
  --exec-command=kubelogin \
  --exec-arg=get-token \
  --exec-arg=--oidc-issuer-url=https://auth.<domain>/application/o/kubernetes/ \
  --exec-arg=--oidc-client-id=kubernetes \
  --exec-arg=--oidc-client-secret=<secret> \
  --exec-arg=--oidc-extra-scope=email \
  --exec-arg=--oidc-extra-scope=profile \
  --exec-arg=--oidc-extra-scope=groups

# 4. Add context
kubectl config set-context oidc@k8s --cluster=k8s --user=oidc-user
kubectl config use-context oidc@k8s
```

Then log in:

```bash
kubelogin clean
kubectl get nodes
```

A browser window opens for Authentik login. After logging in, `kubectl` works with your Authentik identity.

### Prerequisites

- [`kubelogin`](https://github.com/int128/kubelogin) installed locally (`kubectl krew install oidc-login` or package manager)
- `authentik` add-on installed and healthy
- Your Authentik user is in the `k8s-admins` group (see below)

---

## Single Sign-On — every UI on Authentik OIDC

When the `authentik` add-on is installed alongside any of the supported services, proxkube automatically wires up OIDC. No manual config, no editing ConfigMaps, no copy-pasting client secrets — the post-install hook creates the Authentik app, patches the service, and applies the right RBAC mapping so that members of the `k8s-admins` group always become admins.

### Coverage

| Service | k8s-admins → | Other Authentik users → | UI prompt |
|---|---|---|---|
| `kubectl` | `cluster-admin` | — | `kubelogin` browser flow |
| Vault | full access (`path "*"`) | rejected (`bound_claims`) | OIDC is the default login method |
| Headlamp | `cluster-admin` (via OIDC ID token) | — | "Sign In" button |
| Grafana | `GrafanaAdmin` | `Viewer` | auto-redirected to Authentik (no local form) |
| ArgoCD | `role:admin` | `role:readonly` | "Log in via Authentik" button |
| Gitea | admin + `proxkube/Owners` team | regular user (auto-created) | only OIDC button (local form hidden) |
| Woodpecker | (via Gitea OAuth2) | (via Gitea OAuth2) | flows through Gitea → Authentik |
| Harbor | admin | regular user (auto-onboarded) | "LOGIN VIA OIDC PROVIDER" button |

### Install order

proxkube handles both directions automatically. For each service the post-install hook also runs at the end of `addon install authentik`, so this works:

- **Authentik installed first, then service** — OIDC is configured at the end of the service install
- **Service installed first, then Authentik** — OIDC is configured at the end of the Authentik install

### What gets configured (per service)

| Service | Authentik app | Cluster-side change |
|---|---|---|
| Vault | `vault` provider + app | `auth/oidc` enabled, role `k8s-admins` with `bound_claims={"groups":["k8s-admins"]}`, `vault-admin` policy, `listing_visibility=unauth` |
| Headlamp | `headlamp` provider + app | Deployment patched with `OIDC_CLIENT_ID/SECRET/IDP_ISSUER_URL/SCOPES` |
| Grafana | `grafana` provider + app | Deployment patched with `GF_AUTH_GENERIC_OAUTH_*`, `GF_AUTH_OAUTH_AUTO_LOGIN=true`, `GF_AUTH_DISABLE_LOGIN_FORM=true`, role mapping via JMESPath |
| ArgoCD | `argocd` provider + app | `argocd-cm` patched with `oidc.config` + public `url`, `argocd-secret` gets the client secret, `argocd-rbac-cm` maps `g, k8s-admins, role:admin` with `policy.default=role:readonly` |
| Gitea | `gitea` provider + app | OAuth2 source `authentik` registered (`gitea admin auth add-oauth/update-oauth`) with `--admin-group k8s-admins --group-team-map {"k8s-admins":{"proxkube":["Owners"]}} --group-team-map-removal`. UI password form, registration button and public-Explore are disabled. Woodpecker uses Gitea OAuth2 as its own auth backend, so it inherits this automatically |
| Harbor | `harbor` provider + app | `/api/v2.0/configurations` PUT'd via the authentik-server pod (Harbor API not reachable from the Proxmox host due to hairpin NAT) — `auth_mode=oidc_auth`, `oidc_admin_group=k8s-admins`, `oidc_auto_onboard=true` |

### Manage access

- **Grant**: Add the user to the `k8s-admins` group in Authentik (`Admin → Groups → k8s-admins → Users`). Effective on next login.
- **Revoke**: Remove from `k8s-admins`. Most services re-evaluate group membership on the next login (Gitea uses `--group-team-map-removal` to also strip team membership).
- **Restrict to read-only**: Don't add the user to `k8s-admins` — they get the default reduced role on each service (Grafana Viewer, ArgoCD readonly, Harbor user, Gitea user).

---

## Managing OIDC access

### Grant a user kubectl access

1. Open Authentik UI at `https://auth.<domain>`
2. Go to **Admin → Groups → k8s-admins → Users**
3. Add the user

No Kubernetes-side changes needed — the `ClusterRoleBinding` grants `cluster-admin` to all members of `k8s-admins`.

### Revoke access

Remove the user from the `k8s-admins` group in Authentik. Access is revoked on the next token refresh (~1 hour) or immediately after `kubelogin clean` on their machine.

### Restrict access (read-only, namespace-scoped)

Create a separate Authentik group and a matching Kubernetes `RoleBinding`:

```bash
# In Authentik: create group "k8s-readonly"
# In Kubernetes:
kubectl create clusterrolebinding oidc-readonly \
  --clusterrole=view \
  --group=k8s-readonly
```

---

## Installation

### Download binary

```bash
curl -sL https://github.com/MarcelSchindel/proxkube/releases/latest/download/proxkube-linux-amd64 \
  -o /usr/local/bin/proxkube && chmod +x /usr/local/bin/proxkube
```

### Self-update

```bash
proxkube update
```

### Build from source

```bash
git clone https://github.com/MarcelSchindel/proxkube
cd proxkube
go build -o proxkube ./cmd/proxkube
```

---

## Commands

```
proxkube                       open interactive TUI menu
proxkube --config k8s.env      open menu with specific config
proxkube <command> [flags]     run command directly
```

### Cluster lifecycle

| Command | Description |
|---|---|
| `install` | Provision VMs and bootstrap a new cluster |
| `reinstall` | Tear down and recreate an existing cluster |
| `destroy` | Delete all cluster VMs (and optionally DNS, Tailscale) |
| `scale` | Add or remove worker nodes (`add <n>` · `remove <name>` · `prune [--dry-run]`) |
| `upgrade` | Guided Kubernetes version upgrade (TUI) |
| `upgrade-preflight` | Scan for deprecated APIs, node readiness, kubelet version skew |

### Observability

| Command | Description |
|---|---|
| `status` | Node and workload overview |
| `health` | Addon health probes (HTTP + pod status) |
| `audit` | Non-destructive cluster audit (`--json` · `--out <dir>`) |
| `cost` | Proxmox CPU/memory/disk usage per VM |
| `list` | List known clusters from local configs |
| `secrets` | Show generated credentials and tokens |
| `diagram` | Print ASCII cluster diagram |
| `check-urls` | Validate all addon ingress URLs |
| `check-updates` | Check for Kubernetes version drift |

### Security & diagnostics

| Command | Description |
|---|---|
| `security` | PSA posture, TLS status, Kyverno policies, backup coverage |
| `doctor` | Pre-flight checks — Proxmox API, template, storage, VMID/IP, DNS |

### Maintenance

| Command | Description |
|---|---|
| `cert-rotate` | Renew kubeadm certificates on all control planes (`--yes`) |
| `etcd-snap` | Manage etcd snapshots (`create` · `list` · `restore <name>`) |
| `vm-snap` | Manage Proxmox VM snapshots (`list` · `create [name]`) |
| `backup-schedule` | Schedule etcd + VM snapshots via cron |

### Add-ons

| Command | Description |
|---|---|
| `addon install <name>` | Install an add-on via Helm |
| `addon remove <name>` | Remove an add-on |
| `addon upgrade <name>` | Upgrade an add-on to the latest chart version |
| `addon list` | List all add-ons with install status |
| `addon values <name> [--json]` | Show the Helm values: generated by proxkube (secrets masked), your own overrides, and what is deployed |
| `addon values <name> --save <file\|->` / `--reset` | Store / remove your own values for an add-on |
| `addon expose <name> <public\|tailnet>` | Create an Ingress or Tailscale expose |

**Own Helm values.** Every add-on can get its own values file next to the cluster config
(`homelab.env` → `homelab.addon-values/<addon>.yaml`). It is passed as the last `--values` on
`addon install` and `addon upgrade`, so it wins over everything proxkube generates – including
the former `--set` arguments (Harbor, Vault, Authentik, Longhorn, …), which are now passed as a
values file too. An invalid file stops the install instead of being ignored. Removing a key from
your file takes effect on the next `addon install` (an upgrade reuses the deployed values).

### GitOps

| Command | Description |
|---|---|
| `gitops status` | Show ArgoCD sync status for all apps |
| `gitops setup` | Onboard a new app into ArgoCD |
| `logs [addon]` | Stream addon pod logs |
| `vault` | Vault bootstrap/unseal (`init` · `unseal` · `status` · `auto-unseal`) |

### Utility

| Command | Description |
|---|---|
| `completion <bash\|zsh\|fish>` | Generate shell completion |
| `update` | Update proxkube binary to latest release |
| `version` | Print version |

---

## Add-ons

proxkube ships 24 built-in add-ons. Each can be installed with `addon install <name>`.

| Category | Add-ons |
|---|---|
| **Networking** | traefik, metallb, external-dns, tailscale, hubble-ui |
| **Storage** | longhorn, harbor |
| **Security** | cert-manager, vault, external-secrets, kyverno, falco, vaultwarden, authentik |
| **GitOps** | gitea, argocd, woodpecker, renovate |
| **Observability** | monitoring (Prometheus/Grafana), loki, alertmanager, uptime-kuma, headlamp |
| **Runtime** | metrics-server, velero |

Post-install hooks automatically configure Ingress, DNS records, RBAC, TLS, and Uptime Kuma monitors where applicable.

---

## Configuration

proxkube is configured via a `.env` file. Auto-detection order (when launching the TUI without args): `~/.config/proxkube/proxkube.env` → `/etc/proxkube/proxkube.env` → first `*.env` (excluding `*.example.env`) in the current directory. For direct subcommands, pass `--config <path>` or run from a directory containing the file.

### Required

```bash
PROXMOX_HOST=192.168.1.10          # Proxmox host IP or hostname
PROXMOX_NODE=pve                   # Proxmox node name
PROXMOX_STORAGE=local-lvm          # local-lvm | local-zfs | ceph | dir
PROXMOX_BRIDGE=vmbr0               # Network bridge
PROXMOX_API_TOKEN_ID=root@pam!proxkube  # API token ID
PROXMOX_API_TOKEN_SECRET=<secret>       # API token secret

CLUSTER_NAME=homelab
TEMPLATE_VMID=9000                 # Template VM to clone

CP_COUNT=1                         # Control plane node count (1 or 3 for HA)
WORKER_COUNT=2
```

IPs are auto-detected from the Proxmox host subnet — no manual IP configuration needed.

### Optional

```bash
CLOUDFLARE_DOMAIN=k8s.example.com  # Base domain for Ingress/DNS
CLOUDFLARE_API_TOKEN=<token>        # Required for cert-manager and external-dns
CLOUDFLARE_EMAIL=<email>            # Let's Encrypt notifications
TAILSCALE_OAUTH_CLIENT_ID=<id>
TAILSCALE_OAUTH_CLIENT_SECRET=<secret>
CNI_PLUGIN=cilium                  # flannel | calico | cilium (default: flannel)
GITOPS_ENFORCE=true                # Block non-GitOps addon changes
APISERVER_EXTRA_SANS=1.2.3.4       # Extra IPs/hostnames for kube-apiserver TLS cert
                                   # (auto-detected from Proxmox public IP if not set)
```

See `configs/proxkube.env.example` for the full reference.

---

## Architecture

```
proxkube/
├── cmd/proxkube/          # CLI entry-point, command routing, thin shims
└── internal/
    ├── addon/             # Addon lifecycle, backup, post-install hooks, uptime-kuma
    ├── cluster/           # Status, pod listing, PVC, node discovery, diagram
    ├── components/        # Shared TUI components (panel, progress, spinner)
    ├── core/              # Config loading, k8s client factory
    ├── gitops/            # ArgoCD/Gitea integration
    ├── install/           # kubeadm bootstrap, cluster steps
    ├── k8s/               # kubectl wrappers, node/pod helpers
    ├── lifecycle/         # Scale, upgrade, cert, etcd, destroy, vault, OIDC
    ├── manifest/          # Embedded Go-template manifests (typed vars, registry)
    ├── observability/     # Health probes, audit, doctor, preflight, secrets, cost
    ├── proxmox/           # Proxmox REST client
    ├── ssh/               # SSH runners for PVE host and cluster VMs
    ├── theme/             # Lipgloss colour palette
    └── views/             # Bubbletea TUI views (menu, addon manager, gitops, homelab)
```

All `internal/` packages have unit tests. The `cmd/proxkube/` layer is a thin shim — logic lives in `internal/`.

---

## Requirements

- Proxmox VE 7+ with API token access
- A cloneable VM template (Debian/Ubuntu, cloud-init)
- SSH key access from the machine running proxkube to both Proxmox and cluster VMs
- `helm` and `kubectl` available on the control-plane node (bootstrapped automatically)
- For OIDC login: [`kubelogin`](https://github.com/int128/kubelogin) on the local machine

---

## License

MIT

---

## Disclaimer

proxkube is an independent open-source project. It is not affiliated with, endorsed by, or sponsored by Proxmox Server Solutions GmbH, Hetzner Online GmbH, or any other company or product mentioned in this repository. All trademarks are the property of their respective owners and are referenced here only for descriptive compatibility purposes (nominative fair use).
