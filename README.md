<p align="center">
  <img src="docs/images/banner.en.png" alt="proxkube – Kubernetes for your Proxmox server">
</p>

<p align="center"><b>English</b> · <a href="README.de.md">Deutsch</a></p>

<p align="center">
  <a href="https://proxkube.dev/#windows"><b>Try the demo</b></a> ·
  <a href="https://proxkube.dev/docs/"><b>Documentation</b></a> ·
  <a href="#installation">Installation</a> ·
  <a href="#gitops">GitOps</a> ·
  <a href="#high-availability">High availability</a> ·
  <a href="#on-a-hetzner-server">Hetzner</a> ·
  <a href="desktop/README.md">Windows app</a> ·
  <a href="SECURITY.md">Security</a>
</p>

## What is this?

proxkube turns your Proxmox server into a Kubernetes cluster and installs your apps on it, with addresses, certificates, storage and backups.
You use it as a Windows app or in the terminal, both can do the same. An iPhone app shows how things are on the way.

- **Does the whole way.** VMs, load balancers, Kubernetes, network and add-ons. If the installation fails, it removes its new VMs again and you start once more.
- **Survives a failure.** Spread over several Proxmox hosts, the cluster keeps running when one of them fails, and one button tests that.
- **Stays yours.** No account and no cloud service in between. proxkube talks to your Proxmox server and nothing else needs to run on it.

[![The Windows app: overview of a cluster](docs/images/desktop.jpg)](https://proxkube.dev/#windows)

> [!NOTE]
> **As of January 2027**, on three rented Hetzner servers:
>
> - **Installed in one go.** From the bare servers to the production template with its add-ons, domain and certificates took 29 minutes, without a manual step.
> - **Login and isolation.** Grafana, Gitea, Argo CD and Longhorn use one login with Authentik. Other pods cannot reach the apps and their databases.
> - **Backups.** The apps were saved to S3, and one was brought back from there.
> - **GitOps with Argo CD.** A change in Git reached the cluster, and the earlier state came back. Flux has been tested in the lab only.
>
> In December 2026 proxkube had set up a highly available cluster there, and it survived all six simulated failures: a load balancer, a control plane, a worker, and all cluster VMs of each server in turn. The Kubernetes API was gone for 12 seconds at most, a test app had moved after 53 to 80 seconds.
> An app with data on Longhorn (Paperless-ngx) moved to another server after its worker was switched off, and was back with its document after about 8 minutes.
> Resetting the cluster to a backup and renewing the certificates one control plane after the other worked there too.
>
> **Not yet on real servers:** the Kubernetes upgrade and backups with Velero, both only in simulation, and several weeks of operation.

## What it does

| Cluster | Apps | Operation | Safety |
|---|---|---|---|
| VMs from one template | 29 add-ons, ready connected | Kubernetes upgrade, node by node | Your data every night to a NAS, a disk or S3, encrypted |
| 1 or 3 control planes | App catalog: Jellyfin, Immich, Nextcloud … | Add, resize and remove workers | Certificates that renew themselves |
| Load balancer pair | Your own `docker-compose.yml` | Problems with their solution | Single sign-on with Authentik |
| Flannel, Calico or Cilium | Your own Helm values | GitOps with Argo CD or Flux | Security scan of all images |
| Raspberry Pi or mini PC as an extra worker | What still fits into the memory | System updates for all nodes | Weekly maintenance by itself |

## From the server to the app

<table>
<tr>
<td align="center" width="25%"><img src="docs/images/step-1.jpg" alt="Step 1: prepare the server"><br><b>1. Prepare the server</b><br><sub>your own Proxmox, or a rented server</sub></td>
<td align="center" width="25%"><img src="docs/images/step-2.jpg" alt="Step 2: create the VMs"><br><b>2. Create the VMs</b><br><sub>sized to fit your hardware</sub></td>
<td align="center" width="25%"><img src="docs/images/step-3.jpg" alt="Step 3: start Kubernetes"><br><b>3. Start Kubernetes</b><br><sub>all nodes join by themselves</sub></td>
<td align="center" width="25%"><img src="docs/images/step-4.jpg" alt="Step 4: install apps"><br><b>4. Install apps</b><br><sub>one click each</sub></td>
</tr>
</table>

## Installation

You need Proxmox VE 7 or newer with root access over SSH, and free IP addresses for the VMs. A domain (Cloudflare) and Tailscale are optional.

**Windows:** download **[ProxkubeDesktop-Setup.exe](https://github.com/MarcelSchindel/proxkube/releases/latest/download/ProxkubeDesktop-Setup.exe)** and follow the four steps under "Setup". No admin rights needed.

**Linux:**

    curl -fsSL https://proxkube.dev/install.sh | sh
    proxkube           # connects with your server, suggests sizes and installs

<img src="landing/img/terminal.webp" alt="Terminal interface" width="640">

**iPhone:** `proxkube addon install mobile` puts an app on your home screen, with status, logs and notifications. It is private, over Tailscale.
Other programs such as Home Assistant can ask for the state too, over a [status API](https://proxkube.dev/docs/status-api) that can only read.

<img src="landing/img/phone-home.webp" alt="Overview on the iPhone" width="220"> <img src="landing/img/phone-proxmox.webp" alt="Proxmox hosts on the iPhone" width="220">

<details>
<summary><b>Commands for the terminal</b></summary>

    proxkube status                      # nodes, workloads, add-ons
    proxkube addon install traefik       # install an add-on
    proxkube addon values traefik        # show or override Helm values
    proxkube etcd-snap create            # back up the cluster state
    proxkube app-backup setup --nas 192.168.1.5:/volume1/backup   # the data of the apps, every night
    proxkube app-backup restore immich   # bring one app back
    proxkube app update nextcloud        # saves it first, and goes back if the new version does not work
    proxkube upgrade --plan              # what a Kubernetes upgrade would do
    proxkube os-upgrade                  # newest system packages, node by node
    proxkube node drain worker-1         # move all apps away, for work on a node
    proxkube maintenance on --day 0 --hour 3   # every Sunday: snapshot, tested backup, certificates
    proxkube help                        # all commands

`--config <file>` selects another cluster. The interface speaks English and German (Settings → Language). All options are explained in [`configs/proxkube.env.example`](configs/proxkube.env.example).

</details>

## Backups

Three kinds, for three kinds of trouble:

| What | Helps when | Where it goes |
|---|---|---|
| **Data of the apps** | photos, documents or a whole app are gone, or the servers are | a NAS, a disk in a Proxmox server, S3 or a server with SSH, encrypted |
| **Cluster state** (etcd) | settings in Kubernetes were lost | the control planes, and a file on your computer |
| **VM snapshots** | an upgrade went wrong | the same disks as the VMs, so they are no replacement for a backup |

The apps are copied while they run. At the end each is stopped for some seconds, so that its database and files fit together. An app can be brought back on its own, also on a new cluster.

> [!IMPORTANT]
> Without the password nobody can read the backup, you neither. It is in the configuration on your computer. Keep a copy somewhere else, such as in a password manager.

## GitOps

Your apps can follow a Git repository: you change a file, and the cluster does the same. Gitea stores the files, and Argo CD or Flux applies them, whichever you prefer.

    proxkube addon install gitea
    proxkube addon install argocd        # or flux
    proxkube gitops plan                 # a preview, changes nothing
    proxkube gitops setup

- **Apps follow Git, the foundation does not.** Storage, network and login are compared only, so a mistake in Git cannot take the cluster down.
- **No password gets into Git.** An add-on that needs one in its values stays outside. proxkube refuses to save a file with a password in it. Gitea itself does not check, so never type one there.
- **Nothing is deleted** because it is missing in Git, and your data is never part of it.
- **Every earlier state can be brought back**, and `proxkube gitops off` ends it while all apps keep running.

> [!WARNING]
> Do not use the delete button of Argo CD: it removes the app from the cluster. From version 1.6.71 on, proxkube blocks it once Argo CD is updated.

## Production template

One template for a cluster you want to rely on. In the Windows app it is under Cluster, in the terminal under Cluster → Production template:

    proxkube production plan     # what it would set, and what is still missing
    proxkube production setup    # write it into the configuration, with --domain k8s.example.net for your own domain
    proxkube production up       # install the cluster and everything that belongs to it

- **Encrypted**: Secrets in etcd and in cluster backups, and the traffic between the nodes.
- **Strict**: audit log, Pod Security in every namespace, separated apps, SSH only with a key, kernel settings, security updates by themselves.
- **Watched**: Kyverno, Falco, Prometheus and Grafana. With a domain also certificates and single sign-on.
- **Backed up**: the cluster every night, and maintenance every Sunday. For the data of the apps you choose a target.
- **Highly available** with three Proxmox hosts or more.

It is for a new cluster, because encryption and network are decided at the installation. `proxkube security` looks on the nodes whether the protection really works. What it does not cover is in [SECURITY.md](SECURITY.md).

## High availability

![Setup of three servers in the Windows app](docs/images/setup.jpg)

With three Proxmox hosts, each one carries a control plane and a worker, and two load balancers share one address. Any one host may fail.
With two hosts, a Raspberry Pi or mini PC gives the third vote.

    proxkube ha suggest --workers 3      # plan the VMs over your hosts
    proxkube ha status                   # what the failure of each host would mean
    proxkube ha test --all --yes         # act out the failures one after the other

> [!WARNING]
> The failure test switches off cluster VMs hard, like a power cut. It starts them again and waits until everything is healthy before the next one, but apps are gone for short times.

## On a Hetzner server

proxkube sets up rented dedicated servers from the rescue system: Debian 13, Proxmox VE 9 and the cluster. It can also order them, from the auction by the hour and with automatic cancellation. In the Windows app this is part of the setup.

<details>
<summary><b>In the terminal</b></summary>

    export HETZNER_ROBOT_USER='#ws+…' HETZNER_ROBOT_PASSWORD='…'   # Robot → Settings → Web service

    proxkube hetzner servers                                  # what you already rent
    proxkube hetzner setup --server 1234567 --install         # ERASES it, then sets it up
    proxkube hetzner setup --servers 1234567,1234568,1234569 --confirm <ip1>,<ip2>,<ip3> --replicated-storage --install

    proxkube hetzner offers --auction --min-ram 64 --ssd
    proxkube hetzner order --auction --product 2781001        # test only; --buy orders for real
    proxkube hetzner costs                                    # estimated costs so far

- An order is sent once, after you have seen the price and confirmed it by typing.
- A server costs money until it is cancelled in Robot. `proxkube destroy` only deletes the cluster.
- `--cancel-after 4` cancels four hours after the delivery. This computer has to be running for it.
- Three to eight servers must be at one location. They are joined through a private Hetzner vSwitch (free).
- Ports 80, 443 and 6443 lead to the cluster, SSH accepts keys only. The Proxmox interface on port 8006 can be reached from the internet, so set a long password.

</details>

> [!IMPORTANT]
> **Not affiliated with Hetzner.** proxkube is an independent project, neither made, endorsed nor supported by Hetzner Online GmbH. It only uses their public interfaces, with your own account. Orders and their costs are a matter between you and Hetzner.

## With Claude

Claude on your computer can look after the cluster over the Model Context Protocol: state, logs, backups, apps.
In the Windows app or in the terminal you choose under "Settings" → "Claude" what it may do, and get the command to connect it.

| Level | What Claude can do |
|---|---|
| Look only | state, checks, logs, backups |
| Install and back up too | apps, add-ons, backups, more workers |
| Dangerous actions too | resets, upgrades, failure tests, deletions. You confirm each one |

It gets no passwords, and it cannot order or cancel anything at Hetzner. What Claude reads goes to Anthropic. proxkube hides passwords in it as far as it recognizes them.
It acts only while the Windows app or the terminal interface is open.

## If something does not work

- **"Problems and solutions"** names the cause and what helps: in the Windows app on the overview, in the terminal under "Health".
- The installation of the cluster failed: start it again, proxkube has removed its new VMs. If the computer went off in the middle, the next start finds the unfinished VMs, removes them and begins again. It only touches VMs that it made itself in that attempt.
- The setup of a rented server or an upgrade was interrupted: start it again, it continues where it stopped.
- `proxkube doctor` checks access, storage, addresses and DNS before an installation.

## What is where?

| Folder | Content |
|---|---|
| `cmd/proxkube/` | commands and the terminal interface |
| `internal/` | the engine: Proxmox, Kubernetes, add-ons, high availability, Hetzner |
| `internal/mobile/` | the iPhone app |
| `desktop/` | [Windows app](desktop/README.md) (WinUI 3) |
| `configs/` | example configuration with all options |
| `docs/site/` | the texts of the [documentation](https://proxkube.dev/docs/). `go test ./cmd/proxkube -run TestDocsSite -update` makes the pages |
| `landing/` | the website [proxkube.dev](https://proxkube.dev) |

## Building it yourself

    git clone https://github.com/MarcelSchindel/proxkube
    cd proxkube
    go build -o proxkube ./cmd/proxkube
    go test ./...

## License

[MIT](LICENSE). Included third-party parts keep their own licenses.

---

<p align="center">
  <img src="docs/images/symbol.svg" alt="" width="56"><br>
  <b>proxkube</b> by Marcel Schindel<br>
  <sub>Private project, not affiliated with Proxmox Server Solutions GmbH, Hetzner Online GmbH or any other company mentioned here. All names and logos belong to their owners.</sub>
</p>
