# Production template
One template for a cluster you want to rely on.

```
proxkube production plan                            # what it sets, and what is missing
proxkube production setup --domain k8s.example.net
proxkube production up
```

In the Windows app you choose it in the setup, or under **Cluster**.

## What it sets

- **Encrypted**: passwords in Kubernetes and in its backups, and the traffic between the nodes
- **Strict**: a log of who changed what, rules for every app, SSH only with a key, security updates by themselves
- **Separated**: apps do not reach each other, only through the ways they need
- **Watched**: Kyverno, Falco, Prometheus and Grafana
- **Saved**: the cluster state every night, and maintenance every Sunday
- **Highly available** with three Proxmox servers or more

With a domain you also get certificates and one login for all.

## Only for a new cluster

Encryption and network are decided at the installation. An existing cluster cannot be changed to it. Set up a new one and bring your apps over with the [backup](backup).

## What is left for you

1. Choose a target for the [data of your apps](backup).
2. Keep a copy of the configuration in a safe place. The keys for the backups are in it.
3. Protect [Proxmox itself](security#protect-proxmox).

## Check it

```
proxkube security
```

This looks on the nodes whether the protection really works.
