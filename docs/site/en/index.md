# What proxkube is
Kubernetes on your own Proxmox server, with apps, addresses and backups.

proxkube creates the VMs on your Proxmox server, builds a Kubernetes cluster out of them and installs your apps. You do not need to know Kubernetes for that. Nothing but VMs is added to your server, and no account or cloud service sits in between.

You use it in one of two ways. Both can do the same:

- as a **Windows app**
- in the **terminal on Linux**, with menus or with single commands

An [iPhone app](first-steps#the-iphone-app) shows you on the way how the cluster is doing.

## Where to start

| You want to … | Read |
|---|---|
| set up your first cluster | [Installation](install) |
| know what to do after that | [First steps](first-steps) |
| install Jellyfin, Immich or your own container | [Apps](apps) |
| reach your apps under your own domain | [Domain and login](domain) |
| be sure that nothing gets lost | [Backups](backup) |
| survive the failure of a server | [High availability](high-availability) |
| solve a problem | [If something does not work](troubleshooting) |

## Some words

| Word | Meaning |
|---|---|
| **Node** | one of the VMs the cluster runs on |
| **Control plane** | the node that runs Kubernetes itself |
| **Worker** | a node that runs your apps |
| **Pod** | a running app, or a part of one |
| **Add-on** | what the cluster gets on top, such as storage, certificates or monitoring |
| **App** | what you actually want to use, such as Nextcloud |

## How mature it is

proxkube is a private project. What has been tested on real servers, and what has not, is always in the [README](https://github.com/MarcelSchindel/proxkube#what-is-this). Keep [backups](backup) of everything you cannot lose.
