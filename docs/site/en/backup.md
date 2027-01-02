# Backups
Three kinds, for three kinds of trouble.

| What | Helps when | Where it goes |
|---|---|---|
| **Data of the apps** | photos, documents or a whole app are gone, or the servers are | a NAS, a disk, S3 or a server with SSH, encrypted |
| **Cluster state** | settings in Kubernetes were lost | the control planes, and a file on your computer |
| **VM snapshots** | an upgrade went wrong | the same disks as the VMs |

The first one is the most important. The other two do not help when your server is broken, as long as they are only on it.

## The data of your apps

Choose a target once. From then on it runs every night:

```
proxkube app-backup setup --nas 192.168.1.5:/volume1/backup
proxkube app-backup setup --disk /mnt/usb
proxkube app-backup setup --s3 https://fsn1.your-objectstorage.com/my-bucket
proxkube app-backup setup --sftp user@host:/path
```

The apps are copied while they run. At the end each is stopped for some seconds, so that its database and files fit together.

> [!WARNING]
> The backup is encrypted. Without its password nobody can read it, you neither. It is in the configuration on your computer. Keep a copy somewhere else, such as in a password manager.

## Bring an app back

```
proxkube app-backup list
proxkube app-backup restore immich
```

This replaces the data of the app with that of the backup. It works on a new cluster too.

## Try it once

A backup you have never restored is only a hope. Create something in an app, save it with `proxkube app-backup run`, delete it and bring it back.

## The cluster state

```
proxkube etcd-snap create
proxkube etcd-snap verify                 # can it be restored?
proxkube etcd-snap download               # a copy on your computer
proxkube backup-schedule enable-etcd      # every night
```

It contains what Kubernetes knows, such as apps, settings and passwords, but not the data in the volumes. Going back resets the whole cluster to that time.

With the [production template](production) the passwords in it are encrypted. Then you also need the key `SECRETS_ENCRYPTION_KEY` from the configuration.

## VM snapshots

```
proxkube vm-snap create before-upgrade
proxkube vm-snap list
```

They are quick and good before an upgrade. Delete them afterwards, because they grow.
