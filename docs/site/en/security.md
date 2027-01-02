# Security
What is protected, and what is up to you.

proxkube is a homelab tool and not certified. The full list with all details is in [SECURITY.md](https://github.com/MarcelSchindel/proxkube/blob/main/SECURITY.md).

## Without doing anything

- Passwords that you do not set are generated, and never appear in the log of an installation.
- The Windows app encrypts the configuration with your Windows account.
- Vaultwarden and Gitea let nobody sign up by themselves.
- Every add-on runs with the rules for pods that it can work with.

## What depends on your choice

| Topic | What you need |
|---|---|
| **Separate apps from each other** | Cilium or Calico. With Flannel the rules have no effect, and every app reaches every other one |
| **Encrypt passwords in Kubernetes** | the [production template](production) |
| **Certificates** | a [domain](domain) |
| **One login** | the add-on `authentik` |
| **Notice attacks** | the add-on `falco` |

## Protect Proxmox

Whoever controls Proxmox controls everything on it.

- Use a long password for the web interface, and keys for SSH.
- Never make port 8006 reachable from the internet at home. On a [rented server](hetzner) it is: restrict it with a firewall, or reach it over Tailscale.
- Install the updates of Proxmox.

## Keep your secrets

- Never put `*.env` files into Git. They contain tokens and passwords.
- The kubeconfig and the SSH key give full access to the cluster.

## Check it

```
proxkube security
proxkube audit
```

In the Windows app: **Health** → **Check everything**.

## Report a vulnerability

Please do not open a public issue. Use the [private form on GitHub](https://github.com/MarcelSchindel/proxkube/security/advisories/new).
