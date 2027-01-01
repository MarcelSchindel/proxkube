package install

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

type notedHost struct {
	liveHost
	notes map[int]string
	gone  *[]int
}

func (h notedHost) VMDescription(_ context.Context, _ string, vmid int) (string, error) {
	return h.notes[vmid], nil
}

func (h notedHost) ListQemuVMs(context.Context, string) ([]proxmox.VMStatus, error) {
	var out []proxmox.VMStatus
	for _, vm := range h.vms {
		left := true
		for _, g := range *h.gone {
			left = left && g != vm.VMID
		}
		if left {
			out = append(out, vm)
		}
	}
	return out, nil
}

// After an interruption only the VMs of that installation are removed.
func TestUnfinishedInstallation(t *testing.T) {
	const mark = "Made by proxkube for k (abc)"
	cfg := core.Config{ClusterName: "k", ProxmoxNode: "pve", CPCount: 1, CPVMIDStart: 200, CPIPStart: "10.0.0.1", WorkerCount: 1, WorkerVMIDStart: 210, WorkerIPStart: "10.0.0.2"}
	cp, worker := proxmox.VMStatus{VMID: 200, Name: "k-cp-1"}, proxmox.VMStatus{VMID: 210, Name: "k-worker-1"}
	nas := proxmox.VMStatus{VMID: 100, Name: "nas"}
	for name, c := range map[string]struct {
		state string
		vms   []proxmox.VMStatus
		notes map[int]string
		gone  int
		ok    bool
	}{
		"cut off":                 {mark, []proxmox.VMStatus{cp, worker, nas}, map[int]string{200: mark, 210: mark + "\n", 100: mark}, 2, true},
		"only one was made":       {mark, []proxmox.VMStatus{cp, nas}, map[int]string{200: mark}, 1, true},
		"finished cluster":        {"", []proxmox.VMStatus{cp, worker}, map[int]string{200: mark, 210: mark}, 0, false},
		"another installation":    {mark, []proxmox.VMStatus{cp, worker}, map[int]string{200: mark, 210: "Made by proxkube for k (xyz)"}, 0, false},
		"foreign VM in between":   {mark, []proxmox.VMStatus{cp, {VMID: 210, Name: "plex"}}, map[int]string{200: mark, 210: mark}, 0, false},
		"no notes":                {mark, []proxmox.VMStatus{cp}, nil, 0, false},
		"nothing was made so far": {mark, []proxmox.VMStatus{nas}, nil, 0, true},
	} {
		var gone []int
		h := notedHost{liveHost{vms: c.vms}, c.notes, &gone}
		deps := Deps{DestroyVM: func(_ core.Config, _ proxmox.Client, vm DestroyVM) error { gone = append(gone, vm.VMID); return nil }}
		err := StepPreflightVMIDConflicts(deps)(t.Context(), cfg, h, Options{unfinished: c.state}, nopReporter{LineReporter(func(string) {})})
		if len(gone) != c.gone || (err == nil) != c.ok {
			t.Errorf("%s: removed %v, err %v", name, gone, err)
		}
	}
}

func TestStateKeepsTheMark(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.json")
	if ReadState(p).Building != "" {
		t.Error("a mark without a state")
	}
	if err := WriteState(p, State{Building: "m"}); err != nil || ReadState(p).Building != "m" {
		t.Error(err)
	}
	if err := os.WriteFile(p, []byte(`{"last_completed_step":"inventory"}`), 0o600); err != nil || ReadState(p).Building != "" {
		t.Error("an older state has a mark")
	}
	if a, b := newBuildMark("k"), newBuildMark("k"); a == b || !strings.Contains(a, "proxkube") {
		t.Error(a, b)
	}
}
