package main

// vm_snapshot.go — migration shim: delegates to internal/lifecycle/vmsnap so
// that existing callers in the main package compile unchanged.

import "github.com/MarcelSchindel/proxkube/internal/lifecycle/vmsnap"

type clusterSnapData = vmsnap.ClusterSnapData

func gatherVMSnapshots(cfg runtimeConfig) (vmsnap.ClusterSnapData, error) {
	return vmsnap.GatherSnapshots(cfg)
}

func createSnapshotAllVMs(cfg runtimeConfig, snapName, desc string, onLine func(string)) error {
	return vmsnap.CreateSnapshotAllVMs(cfg, snapName, desc, onLine)
}

func snapTimeFmt(epoch int64) string    { return vmsnap.SnapTimeFmt(epoch) }
func safeSnapName(prefix string) string { return vmsnap.SafeSnapName(prefix) }
