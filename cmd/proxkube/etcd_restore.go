package main

// etcd_restore.go — migration shim: delegates to internal/lifecycle/etcd.

import "github.com/MarcelSchindel/proxkube/internal/lifecycle/etcd"

func restoreEtcdSnapshot(cfg runtimeConfig, snapName string, onLine func(string)) error {
	return etcd.RestoreSnapshot(cfg, snapName, onLine)
}
