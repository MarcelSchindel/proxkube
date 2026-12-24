package main

// vm_snapshot.go — migration shim: delegates to internal/lifecycle/vmsnap so
// that existing callers in the main package compile unchanged.

import "github.com/MarcelSchindel/proxkube/internal/lifecycle/vmsnap"

type vmSnapInfo = vmsnap.VMSnapInfo
type clusterSnapData = vmsnap.ClusterSnapData

func gatherVMSnapshots(cfg runtimeConfig) (vmsnap.ClusterSnapData, error) {
	return vmsnap.GatherSnapshots(cfg)
}

func createSnapshotAllVMs(cfg runtimeConfig, snapName, desc string, onLine func(string)) error {
	return vmsnap.CreateSnapshotAllVMs(cfg, snapName, desc, onLine)
}

func rollbackVMSnapshot(cfg runtimeConfig, vmid int, snapName string, onLine func(string)) error {
	return vmsnap.RollbackVMSnapshot(cfg, vmid, snapName, onLine)
}

func deleteVMSnapshot(cfg runtimeConfig, vmid int, snapName string) error {
	return vmsnap.DeleteVMSnapshot(cfg, vmid, snapName)
}

func snapTimeFmt(epoch int64) string    { return vmsnap.SnapTimeFmt(epoch) }
func safeSnapName(prefix string) string { return vmsnap.SafeSnapName(prefix) }
