# Security Overview

This document describes the **security posture of a cluster deployed by the
`proxkube` HomeLab Installer** — what's hardened out of the box, what you
must still do yourself, and the baseline your cluster meets after a fresh
install.

> **Reporting a vulnerability:** open a private security advisory at
> [github.com/MarcelSchindel/proxkube/security/advisories/new](https://github.com/MarcelSchindel/proxkube/security/advisories/new)
> or email `mail@marcelschindel.de`. Please do not file a public
> issue for suspected vulnerabilities.

---

## 1. What the HomeLab Installer secures for you

A freshly installed cluster (`proxkube install` or the **HomeLab Installer**
one-shot flow) comes up with the following defaults applied automatically —
you do not need to configure any of this.

### Control plane (kubeadm defaults, Kubernetes 1.33)

- **mTLS between all components** — apiserver ↔ kubelet, apiserver ↔ etcd,
  controller-manager ↔ apiserver, scheduler ↔ apiserver.
- **RBAC enabled** with the standard `system:*` bootstrap roles.
- **NodeRestriction admission** plugin active — kubelets can only mutate
  their own `Node`/`Pod` objects.
- **Service account token projection** with bound tokens (1h TTL).
- **etcd on a dedicated subnet**, accessible only from control-plane nodes
  over mTLS.
- **anonymous-auth = false** on the apiserver and kubelet.
- **Read-only kubelet port disabled** (`--read-only-port=0`).
- **TLS cert rotation** — kubelet certs auto-rotate; control-plane certs
  rotate on `kubeadm upgrade`.

### Pod Security Admission (PSA)

Every namespace that `proxkube` creates for an addon is **labelled with a
Pod Security tier** — see
[cmd/proxkube/addon_post_install_helpers.go:99-121](cmd/proxkube/addon_post_install_helpers.go#L99-L121):

| Tier            | Applied to                                                                              | Meaning                                          |
| --------------- | --------------------------------------------------------------------------------------- | ------------------------------------------------ |
| `privileged`    | `cilium`, `calico`, `flannel`, `hubble-ui`, `metallb`, `longhorn`, `falco`, `tailscale`, `monitoring`, `loki` | System workloads that need host namespaces / CAP_SYS_ADMIN |
| `baseline`      | `vaultwarden` (image runs as root upstream)                                             | No root-exploit vectors, but root UID allowed    |
| `restricted` (audit/warn) + `baseline` (enforce) | **all other addons** (default)                                        | Reject privileged, warn on non-restricted        |

In **GitOps mode** these labels are delivered through ArgoCD's
`managedNamespaceMetadata` — they're in Git, not applied imperatively, so
namespace re-creation can't silently drop them.

### Secret management

- **ArgoCD `ignoreDifferences`** on `Secret.data` — ArgoCD won't overwrite
  generated credentials (TLS keys, dashboard admin passwords, database
  passwords) on re-sync.
- **Sealed-secrets** addon available — store encrypted secrets in Git,
  decrypt only in-cluster.
- **External-secrets + Vault** combination available for secrets sourced
  from HashiCorp Vault.

### Network

- **CNI with NetworkPolicy support** — Cilium (default) or Calico. Both
  can enforce L3/L4 policy; Cilium also supports L7 rules via Hubble.
- **Default-deny-ingress NetworkPolicies** are applied automatically to
  every application namespace when an addon is installed (controlled by
  `NETWORK_POLICIES_ENABLED`, default **on**). The baseline set is:
  - `default-deny-ingress` — drop all inbound traffic.
  - `allow-dns-egress` — pods can still resolve DNS.
  - `allow-same-namespace` — intra-namespace traffic remains allowed.
  - `allow-traefik-ingress` — only when Traefik is installed; lets the
    ingress controller reach app pods.
  - `allow-prometheus-scrape` — only when the monitoring stack is
    installed; lets Prometheus scrape metrics.
  System / CNI / storage / security namespaces (kube-system, cilium,
  longhorn-system, falco, tailscale, cert-manager, argocd, kyverno,
  external-secrets, vault, sealed-secrets, monitoring, loki, metallb,
  hubble-ui) are **skipped** — their datapath is managed by the CNI or
  operator and a deny-all would break the cluster. See
  [cmd/proxkube/addon_post_install_helpers.go](cmd/proxkube/addon_post_install_helpers.go).
- **Optional strict egress** (`NETWORK_POLICIES_STRICT_EGRESS=true`) adds
  a `default-deny-all` policy on top. Advanced — requires per-addon egress
  rules and may break package pulls / external APIs.
- **Optional eBPF dataplane** (opt-in) — kube-proxy is removed and pod↔
  service traffic bypasses iptables. Reduces the attack surface (no long
  iptables chains to pollute) and closes the NAT-bypass class of kube-proxy
  CVEs. Disabled by default because the removal step is disruptive — see
  [README.md#Core settings](README.md) for the env vars.

### Ingress / TLS

- **cert-manager + Let's Encrypt** issues TLS certs automatically for every
  publicly-exposed addon — no manual cert handling.
- **Traefik Gateway API** with optional **forward-auth via Authentik**
  acts as an SSO reverse-proxy in front of any addon you choose.
- **Cloudflare Tunnel** addon available as an alternative to direct
  exposure — your home IP never appears in DNS.

### Storage

- **Longhorn replica factor ≥ 2** by default (configurable) — single-disk
  failure doesn't lose data.
- **`ReadWriteOncePod`** on SQLite-backed PVCs (Authentik, Uptime Kuma,
  Vaultwarden) — prevents dual-writer corruption during Pod restarts.
- **Snapshots & backups** — Longhorn supports periodic snapshots and
  S3 backup targets out of the box.

### Runtime / supply chain

- **Kyverno** (addon) enforces policy at admission time — default policy
  set includes "disallow `:latest` tag", "require resource limits",
  "disallow privileged containers" (for non-privileged namespaces), and
  **"restrict privileged namespaces"** which audits any new namespace that
  labels itself `pod-security.kubernetes.io/enforce=privileged` outside
  the known allowlist. All policies run in Audit mode by default so a
  false-positive does not block legitimate workloads in a homelab.
- **Falco** (addon) provides runtime syscall detection + Falcosidekick
  alerting. When `FALCO_RESPONSE_MODE` is set to `annotate` or `kill`, a
  responder CronJob is deployed that reads Falco's Kubernetes Events and
  annotates or deletes the offending pod. Default mode is `off` — the
  homelab operator should opt in only after tuning Falco rules, because
  a false-positive in `kill` mode can delete real workloads. `annotate`
  is the recommended first step; swap to `kill` only once you trust the
  rule set.
- **Harbor** (addon) offers a private registry with **Trivy** image
  scanning on push.
- **renovate.json** at the repo root keeps Helm chart pins up to date; the
  built-in addon manager shows a "latest version available" column.

### Operational hardening

- **Resource requests + limits** on every addon's Helm release — no
  unbounded CPU/memory consumption.
- **Hardened `securityContext` defaults** on non-privileged addons:
  `runAsNonRoot: true`, `readOnlyRootFilesystem: true`,
  `allowPrivilegeEscalation: false`, `capabilities.drop: [ALL]` where the
  chart supports it.
- **etcd snapshots** on demand via `proxkube etcd-snap create` and before
  every `proxkube upgrade`.
- **VM snapshots** via `proxkube vm-snap create` — full Proxmox-level
  rollback point.

---

## 2. What you must still do yourself

The installer cannot secure anything *above* the cluster or *outside* its
boundary. These are your responsibility:

### Proxmox host

- **SSH key-only auth**, no password login (`PasswordAuthentication no`).
- **`pveum` for fine-grained Proxmox API access** — the account used by
  `proxkube` only needs `VM.*` and `Datastore.Allocate`; don't use `root@pam`.
- **Firewall** in front of Proxmox (pfSense, OPNsense, the Proxmox
  built-in FW). Only expose 8006/tcp to your admin network.
- **Automatic security updates** for the Proxmox host (`unattended-upgrades`).
- **Separate VLAN** for cluster traffic if possible.

### Secrets hygiene

- **`k8s.env` / `secrets.env` must never be committed.** They're in
  `.gitignore`; check `git status` before any commit that touches configs.
- **Rotate the admin `kubeconfig` annually.** `kubeadm certs renew` does
  the control-plane side; copy the new admin.conf to your workstation.
- **Rotate Proxmox API token** at least yearly.
- **Generate strong initial passwords.** The installer generates 32-char
  random passwords for every addon; never change them to something shorter.

### External exposure

- **Review every ingress before enabling `PUBLIC=true`.** Addons like
  Vaultwarden and Grafana are sensitive — put them behind Authentik
  forward-auth or keep them on the internal domain.
- **`Vaultwarden` runs at PSA baseline, not restricted** — the upstream
  image uses root. That's fine locally but don't expose it naked to the
  internet.
- **Privileged namespaces are privileged.** Any pod scheduled into
  `kube-system`, `longhorn-system`, `falco`, `tailscale`, or the CNI
  namespace has root + host namespaces. Don't let random workloads land
  there.

### Tailnet-only exposure for admin UIs

proxkube supports per-addon tailnet exposure — admin UIs stay on the
same `<addon>.<domain>` URL but resolve only inside your Tailnet. This
is the recommended posture for anything sensitive:

- **Defense in depth.** Even with a broken IdP or misconfigured ingress,
  the service is unreachable from the public internet because DNS points
  to a MagicDNS hostname that only resolves inside the tailnet.
- **No public attack surface for internal tools.** Longhorn,
  Headlamp, Grafana, Hubble UI, Vault UI and Authentik have no reason
  to accept traffic from arbitrary IPs — flip them to tailnet mode.
- **Certificates remain valid.** cert-manager issues via DNS01 over
  Cloudflare, so certs are independent of the LoadBalancer's IP. HTTPS
  works identically in both modes.

Recommended baseline for a home lab / small team:

```bash
# Secure preset — admin tools on tailnet, end-user apps public.
proxkube addon expose grafana     tailnet
proxkube addon expose longhorn    tailnet
proxkube addon expose headlamp    tailnet
proxkube addon expose argocd      tailnet
proxkube addon expose vault       tailnet
proxkube addon expose hubble-ui   tailnet
proxkube addon expose authentik   tailnet
```

The HomeLab Installer's exposure picker offers the same preset under
`s` (secure). Verify with `dig @1.1.1.1 <addon>.<domain>` — the answer
should be a `CNAME` to `<cluster>-gw.<tailnet>.ts.net`, not a public
A-record.

**Caveat:** Tailnet-only services are only as safe as your Tailscale
ACLs. Review `tagOwners` and per-tag ACLs — don't let `tag:mobile` or
similar reach `tag:k8s-operator` unless you mean it.

### Runtime monitoring

- **Watch `proxkube health`** — it surfaces TLS cert expiry, disk usage,
  Kyverno violations, and pod failures in one view.
- **Subscribe to the Falcosidekick webhook** (if Falco installed) so
  runtime alerts reach a channel you actually read.
- **Check `proxkube ingress`** after every new addon — any rule with a
  `—` in the TLS column is exposed without encryption.

### Backups

- **etcd snapshots are stored on the control-plane disk by default.**
  Ship them offsite. `proxkube etcd-snap create` emits the path.
- **Longhorn → S3 backup target** should point to an off-site bucket with
  object-lock / immutability.
- **Test your restore at least once.** A backup you've never restored is
  not a backup.

---

## 3. Baseline after deployment — what "secure" means here

After `proxkube install` + the HomeLab Installer completes successfully,
your cluster meets the following baseline:

| Control                                                    | Status                         |
| ---------------------------------------------------------- | ------------------------------ |
| Kubernetes version currently supported upstream            | ✓ (K8s 1.33 at time of writing) |
| All control-plane components use mTLS                      | ✓ (kubeadm default)            |
| RBAC enabled, no `cluster-admin` bindings for humans       | ✓ (only `admin.conf`)          |
| anonymous-auth disabled on apiserver + kubelet             | ✓                              |
| Kubelet read-only port disabled                            | ✓                              |
| PSA `baseline` (enforce) minimum on every addon namespace  | ✓                              |
| PSA `restricted` (audit+warn) on application workloads     | ✓                              |
| CNI with NetworkPolicy support installed                   | ✓ (Cilium or Calico)           |
| Default-deny-ingress NetworkPolicies per app namespace     | ✓ (`NETWORK_POLICIES_ENABLED=true`, default) |
| TLS on every public ingress                                | ✓ (cert-manager + Let's Encrypt) |
| Per-addon tailnet-only exposure for admin UIs              | ✓ (`proxkube addon expose <addon> tailnet`) |
| No `:latest` image tags in installed charts                | ✓ (all charts pinned)          |
| Resource requests + limits on every addon Pod              | ✓                              |
| Hardened `securityContext` on non-privileged addons        | ✓                              |
| ArgoCD `ignoreDifferences` protects generated Secrets      | ✓                              |
| etcd snapshots available on demand                         | ✓ (`proxkube etcd-snap create`) |
| VM-level rollback available                                | ✓ (`proxkube vm-snap create`)   |
| `renovate.json` tracks upstream Helm chart updates         | ✓                              |

### Where this maps to recognised standards

This baseline is **not a formal certification** — a HomeLab cluster is
not an enterprise compliance target — but it aligns with the following
benchmarks in the areas noted:

- **CIS Kubernetes Benchmark v1.9** — control-plane section (§ 1), etcd
  (§ 2), and worker node (§ 4) defaults match. The policy section (§ 5)
  passes when Kyverno is installed.
- **Pod Security Standards v1.33** — namespace-level enforcement wired
  up as described above.
- **NIST SP 800-190 (Application Container Security)** — image scanning
  (Harbor+Trivy), runtime detection (Falco), and network segmentation
  (CNI + NetworkPolicy) are all available as addons.

### What this baseline does *not* claim

- It does not claim FedRAMP, SOC2, ISO 27001, or PCI-DSS conformance —
  those require auditing processes far beyond a HomeLab setup.
- It does not protect against a compromised Proxmox host; the cluster's
  trust anchor is the hypervisor, and that's yours to defend.
- It does not protect against a compromised laptop holding `admin.conf`.
- It does not prevent an addon's upstream image from containing malware;
  the Harbor+Trivy combo gives you *detection*, not immunity.

---

## 4. Verifying the baseline

Run `proxkube security` (or **Security Overview** in the TUI) to verify
the live cluster against this document. The check performs:

- apiserver reachability + anonymous-auth flag
- kubelet read-only-port flag on every node
- PSA label presence on every addon namespace
- CNI installed and reporting Ready
- cert-manager present + TLS cert expiry
- Kyverno present + PolicyReport violation count
- Falco present (if enabled)
- ArgoCD present (GitOps mode)

It produces a pass/fail report you can diff against this document.

---

## 5. Changelog

- **2026-04** — initial Security Overview published.
- **2026-04** — added default-deny-ingress NetworkPolicies, Kyverno
  "restrict-privileged-namespaces" audit policy, and an opt-in Falco
  response engine (annotate-only default).
- **2026-04** — added per-addon tailnet-only exposure (Gateway-Tailnet
  design): admin UIs stay on the same custom domain but are resolvable
  and reachable only from inside the Tailnet. Switched via
  `proxkube addon expose <addon> tailnet`, the Addon Manager TUI, or
  the HomeLab Installer's exposure picker.
