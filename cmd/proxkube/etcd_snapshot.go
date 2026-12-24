package main

// etcd_snapshot.go — migration shim: delegates to internal/lifecycle/etcd.

import "github.com/MarcelSchindel/proxkube/internal/lifecycle/etcd"

type etcdSnapshotData = etcd.SnapshotData

func gatherEtcdSnapshots(cfg runtimeConfig) (etcd.SnapshotData, error) {
	return etcd.GatherSnapshots(cfg)
}

func createEtcdSnapshot(cfg runtimeConfig, onLine func(string)) error {
	return etcd.CreateSnapshot(cfg, onLine)
}

func deleteEtcdSnapshot(cfg runtimeConfig, snapName string) error {
	return etcd.DeleteSnapshot(cfg, snapName)
}
