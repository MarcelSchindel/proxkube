package doctor

import (
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// Three servers with their own disks: each needs room for its VMs only.
func TestSpaceCountsPerServer(t *testing.T) {
	const gb = 1 << 30
	deps := Deps{ParseDiskSizeBytes: func(s string) (int64, error) {
		return map[string]int64{"209G": 209 * gb, "50G": 50 * gb, "25G": 25 * gb}[s], nil
	}, FmtBytes: func(uint64) string { return "x" }}
	cfg := core.Config{ClusterName: "a", ProxmoxNode: "pve1", CPCount: 3, CPDisk: "50G", CPIPStart: "10.0.0.1", CPPveNodes: "pve1,pve2,pve3",
		WorkerCount: 3, WorkerDisk: "209G", WorkerIPStart: "10.0.0.10", WorkerPveNodes: "pve1,pve2,pve3", RawEnv: map[string]string{}}
	need := neededBytes(cfg, deps, false)
	if len(need) != 3 || need["pve1"] != 259*gb || need["pve3"] != 259*gb {
		t.Fatalf("%v", need)
	}
	if all := neededBytes(cfg, deps, true); len(all) != 1 || all["pve1"] != 3*259*gb {
		t.Errorf("a shared storage holds all: %v", all)
	}
	for avail, want := range map[int64]Status{349: OK, 300: Warn, 200: Fail, 0: Warn} {
		if it := spaceItem("available", proxmox.StorageStatus{Avail: avail * gb}, need["pve1"], deps); it.Status != want {
			t.Errorf("%d GB: %+v", avail, it)
		}
	}
	if it := spaceItem("available", proxmox.StorageStatus{Avail: gb}, 2*gb, deps); !strings.Contains(it.Value, "NOT ENOUGH") {
		t.Error(it)
	}
}
