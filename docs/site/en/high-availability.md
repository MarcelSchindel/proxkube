# High availability
The cluster keeps running when a server fails.

## What you need

Three Proxmox servers in one Proxmox cluster. Each then carries a control plane and a worker. Two load balancers share one address. Any one server may fail.

With two servers, a Raspberry Pi or mini PC gives the third vote.

## Plan it

```
proxkube ha discover               # what is there
proxkube ha suggest --workers 3    # how the VMs would be spread
proxkube ha check
```

In the Windows app the setup does this for several servers.

## Storage

An app can only move if its data is on another server too. With Longhorn you set how many copies there are with `LONGHORN_REPLICA_COUNT`. Two or three make sense here. Every copy needs the same space again.

## What a failure means

```
proxkube ha status
```

This shows for every server what would happen without it.

- **Kubernetes** answers again after seconds.
- **Apps without data** move after about a minute.
- **Apps with data** need several minutes, because the cluster first has to be sure that the old server is really gone.

High availability is no [backup](backup). If you delete a photo, it is deleted on all servers.

## Test it

```
proxkube ha test --all --yes
```

> [!WARNING]
> The test switches off VMs hard, like a power cut. It starts them again and waits until everything is healthy before the next one. Apps are gone for short times.
