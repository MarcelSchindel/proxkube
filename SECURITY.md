# Security

> **Reporting a vulnerability:** open a private advisory at
> [github.com/MarcelSchindel/proxkube/security/advisories/new](https://github.com/MarcelSchindel/proxkube/security/advisories/new)
> or email `mail@marcelschindel.de`. Please do not file a public issue.

This page says what a cluster made by proxkube protects, and what it does not.
It is a homelab tool, not a certified baseline. Check a running cluster with
"Health" → "Check everything" in the Windows app or with `proxkube security`.

## What you get without doing anything

**Control plane** (defaults of kubeadm)

- The components talk to each other over mutual TLS, RBAC and NodeRestriction are active.
- The kubelet accepts no anonymous requests, and its read-only port is off.
- The API server answers anonymous requests only for health and version, RBAC refuses everything else.
- The certificates of the control plane are valid for a year. `proxkube cert-rotate` renews them, the Windows app reminds you 30 days before.

**Pods**

- Every add-on namespace has a Pod Security level: `baseline` is enforced, for most of them `restricted` is audited too. These run without that protection (`privileged`): the network plugin, MetalLB, Longhorn, local-path, Falco, Tailscale, Velero, monitoring, Loki, external-dns, Hubble UI and everything in `kube-system`.
- Vaultwarden and Uptime Kuma have volumes that only one pod can use at a time (`ReadWriteOncePod`).

**Passwords**

- Passwords that you do not set are generated. They are in Kubernetes Secrets, never in the log of an installation.
- The Windows app encrypts the configuration files with your Windows account.

## What depends on your choice

| Topic | State |
|---|---|
| **Network policies** | proxkube creates default-deny rules for incoming traffic in the namespaces of add-ons, except for system ones such as storage and monitoring. **Only Cilium and Calico enforce them. With Flannel, the default, they have no effect** and every pod reaches every other one. Set `CNI_PLUGIN` before the installation |
| **TLS** | Needs a domain and the add-on cert-manager |
| **Single sign-on** | Needs the add-on Authentik |
| **Policies for images and pods** | Need the add-on Kyverno. It rejects images with `:latest`, the other rules only report |
| **Detection at runtime** | Needs the add-on Falco. It reports, and acts only with `FALCO_RESPONSE_MODE` |
| **Copies of the data** | Longhorn keeps one copy (`LONGHORN_REPLICA_COUNT`), on Hetzner clusters over several servers more |
| **Backups of the data** | Need the add-on Velero with a storage outside the cluster |
| **Private addresses** | `proxkube addon expose <addon> tailnet` makes an add-on reachable over Tailscale only |

## What proxkube does not do

- **Secrets are not encrypted in etcd.** Whoever gets a cluster backup or the disk of a control plane can read them. This includes the unseal keys of Vault, which are stored in a Secret.
- **Cluster backups stay on the control planes.** They contain Kubernetes, not the data in volumes. Copy them elsewhere, and test a restore.
- **No network separation without Cilium or Calico**, see above.
- **It does not protect against a compromised Proxmox host**, nor against a computer that holds the kubeconfig or the SSH key: both have full access.

## What you should do

- Protect the Proxmox host: SSH with keys only, a long password for the web interface, a firewall in front of port 8006, automatic updates. proxkube itself needs root over SSH and an API token.
- On a Hetzner server the Proxmox interface is reachable from the internet. Restrict it, or reach it over Tailscale.
- Put admin interfaces such as Longhorn, Grafana or Argo CD behind Authentik or on the tailnet before you publish them on a domain.
- Never commit `*.env` files, they contain tokens.
- Renew the Proxmox API token now and then.

## Claude (MCP)

Off by default. The levels and limits are described in the [README](README.md#with-claude).
What Claude reads goes to Anthropic. Passwords in it are hidden as far as proxkube recognizes them.
The confirmation in the app protects against mistakes, not against a program that already runs with your user account.
