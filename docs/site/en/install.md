# Installation
From an empty Proxmox server to a running cluster.

## What you need

- **Proxmox VE 7 or newer**, with root access over SSH
- **Free IP addresses** in your network for the VMs, outside of what your router hands out by itself (DHCP)
- **A computer that stays on** during the installation: Windows 10 or 11, or Linux on amd64

It has to reach Proxmox and the VMs: SSH, and port 6443 for Kubernetes. In your home network that is the case. A domain and Tailscale are optional and can come later.

No Proxmox server of your own? proxkube also sets up [rented servers from Hetzner](hetzner).

## Windows

1. Download [ProxkubeDesktop-Setup.exe](https://github.com/MarcelSchindel/proxkube/releases/latest/download/ProxkubeDesktop-Setup.exe) and run it. It needs no admin rights.
2. The app opens with the **Setup**. Enter the address of your Proxmox server.
3. Create a key and store it on the server. This asks for the root password once.
4. Let it look at the server. proxkube suggests sizes that fit your hardware.
5. Check the suggestion and start.

## Linux

```
curl -fsSL https://proxkube.dev/install.sh | sh
proxkube
```

`proxkube` connects with your server, suggests sizes and installs. If you prefer a file, `proxkube init` creates a commented configuration. All its options are under [Settings](settings).

Before you start, `proxkube doctor` checks access, storage, addresses and DNS.

## What happens

1. A template with the operating system is made in Proxmox.
2. The VMs are cloned from it.
3. Kubernetes is installed, and all nodes join.
4. The add-ons you have chosen follow.

If the installation of the cluster fails, proxkube removes the VMs it has just made. Start it again then.

## One or three control planes

| | One | Three |
|---|---|---|
| **Good for** | one Proxmox server | three Proxmox servers |
| **If it fails** | apps keep running, but nothing can be changed | nothing happens, the others take over |
| **Needs** | less memory | two load balancers on top |

Three control planes on a single server cost memory and do not help when that server fails. See [High availability](high-availability).

## The network between the apps

The network plugin is decided at the installation and cannot be changed later.

- **Flannel** is the default and needs the least.
- **Cilium** and **Calico** can also separate apps from each other. Choose one of them if apps should be reachable from the internet.
