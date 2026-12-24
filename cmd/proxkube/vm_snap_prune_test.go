package main

import (
	"reflect"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/lifecycle/vmsnap"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

func TestPreSnapshotsToPrune(t *testing.T) {
	data := clusterSnapData{VMs: []vmsnap.VMSnapInfo{{
		VMID: 200,
		Snapshots: []proxmox.VMSnapshot{
			{Name: "pre-harbor", SnapTime: 100},
			{Name: "manual-1", SnapTime: 50},
			{Name: "pre-vault", SnapTime: 300},
			{Name: "pre-gitea", SnapTime: 200},
		},
	}}}
	got := preSnapshotsToPrune(data, 2)
	if !reflect.DeepEqual(got, []string{"pre-harbor"}) {
		t.Errorf("want only the oldest pre- snapshot pruned, got %v", got)
	}
	if got := preSnapshotsToPrune(data, 5); got != nil {
		t.Errorf("nothing to prune when under the limit, got %v", got)
	}
}
