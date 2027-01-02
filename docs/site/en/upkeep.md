# Keep it running
Updates, maintenance and more room.

## proxkube itself

The Windows app updates itself under **Updates**. In the terminal: `proxkube update`.

## Kubernetes

```
proxkube upgrade --plan            # what would happen
proxkube upgrade --to v1.38.0
```

One node after the other is emptied and updated, so apps move and are gone for a short time. Make a [snapshot](backup#vm-snapshots) first.

## The operating system

```
proxkube os-upgrade
```

Installs the newest packages, node by node, and restarts where it is needed.

## Once a week by itself

```
proxkube maintenance on --day 0 --hour 3
```

Every Sunday at 3: a snapshot, a tested backup and the certificates. With `--updates` also updates of the add-ons.

## Work on a server

```
proxkube node drain worker-1       # move all apps away
proxkube node uncordon worker-1    # open it again
```

## More workers

```
proxkube scale add 1
proxkube scale remove worker-3
```

A Raspberry Pi or mini PC without Proxmox can join too, with Ubuntu or Debian:

```
proxkube node-join --host 192.168.1.50 --user pi --name pi1
```

## More memory or CPU

```
proxkube vm-resize --list
proxkube vm-resize worker-1 --memory 8192 --cores 4
```

## Certificates of Kubernetes

They are valid for a year. The weekly maintenance renews them. By hand: `proxkube cert-rotate`.

## Delete the cluster

```
proxkube destroy
```

This deletes all VMs of the cluster **with all data**. You confirm it with its name. Rented servers keep running and cost money until you cancel them.
