package vmsnap

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

type fakePVE struct {
	proxmox.Client
	vms    []proxmox.VMStatus
	snaps  map[int]bool
	state  map[int]string
	log    []string
	mu     sync.Mutex
	fixed  map[int]bool
	refuse int
	broken map[int]string
}

func (f *fakePVE) ListNodes(context.Context) ([]proxmox.NodeStatus, error) {
	return []proxmox.NodeStatus{{Node: "pve", Status: "online"}}, nil
}
func (f *fakePVE) ListQemuVMs(context.Context, string) ([]proxmox.VMStatus, error) { return f.vms, nil }
func (f *fakePVE) ListVMSnapshots(_ context.Context, _ string, id int) ([]proxmox.VMSnapshot, error) {
	if f.snaps[id] {
		return []proxmox.VMSnapshot{{Name: "s1", SnapState: f.broken[id]}}, nil
	}
	return nil, nil
}
func (f *fakePVE) GetVMCurrentStatus(_ context.Context, _ string, id int) (proxmox.VMCurrentStatus, error) {
	return proxmox.VMCurrentStatus{Status: f.state[id]}, nil
}
func (f *fakePVE) set(id int, what, state string) error {
	f.log = append(f.log, fmt.Sprintf("%s %d", what, id))
	f.state[id] = state
	return nil
}
func (f *fakePVE) StopVM(_ context.Context, _ string, id int) error {
	return f.set(id, "stop", "stopped")
}
func (f *fakePVE) StartVM(_ context.Context, _ string, id int) error {
	return f.set(id, "start", "running")
}
func (f *fakePVE) RollbackVMSnapshot(_ context.Context, _ string, id int, _ string) error {
	for other, s := range f.state {
		if s == "running" && f.snaps[other] {
			return fmt.Errorf("VM %d still runs", other)
		}
	}
	return f.set(id, "back", "stopped")
}

func fakeCluster(t *testing.T) *fakePVE {
	f := &fakePVE{snaps: map[int]bool{200: true, 201: true, 210: true}, state: map[int]string{},
		vms: []proxmox.VMStatus{{VMID: 200, Name: "k-cp-1"}, {VMID: 201, Name: "k-cp-2"}, {VMID: 210, Name: "k-worker-1"}, {VMID: 211, Name: "nas"}}}
	for _, v := range f.vms {
		f.state[v.VMID] = "running"
	}
	oldC, oldP := newClient, pollEvery
	newClient, pollEvery = func(core.Config) (proxmox.Client, error) { return f, nil }, time.Millisecond
	t.Cleanup(func() { newClient, pollEvery = oldC, oldP })
	return f
}

// the config says worker 2 has number 211, which is the NAS by now
var cfg = core.Config{ClusterName: "k", ProxmoxNode: "pve", CPCount: 2, CPVMIDStart: 200, WorkerCount: 2, WorkerVMIDStart: 210}

func TestRollbackStopsAllFirst(t *testing.T) {
	f := fakeCluster(t)
	if err := RollbackAllVMs(cfg, "s1", func(string) {}); err != nil {
		t.Fatal(err)
	}
	want := "stop 200,stop 201,stop 210,back 200,back 201,back 210,start 200,start 201,start 210"
	if got := strings.Join(f.log, ","); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestRollbackNeedsAllControlPlanes(t *testing.T) {
	f := fakeCluster(t)
	f.snaps[201] = false
	if err := RollbackAllVMs(cfg, "s1", func(string) {}); err == nil || len(f.log) > 0 {
		t.Errorf("err %v, done: %v", err, f.log)
	}
}

func (f *fakePVE) SetVMConfig(_ context.Context, _ string, id int, p map[string]string) error {
	if id == f.refuse {
		return fmt.Errorf("locked")
	}
	if p["agent"] == "enabled=1,freeze-fs-on-backup=0" {
		f.fixed[id] = true
	}
	return nil
}

func (f *fakePVE) CreateVMSnapshot(_ context.Context, _ string, id int, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, fmt.Sprintf("snap %d", id))
	if len(f.fixed) != 3 {
		return fmt.Errorf("a VM would be frozen")
	}
	return nil
}

// VMs with Longhorn that are frozen together wait for each other for ever.
func TestSnapshotFreezesNothing(t *testing.T) {
	f := fakeCluster(t)
	f.fixed = map[int]bool{}
	if err := CreateSnapshotAllVMs(cfg, "s2", "", func(string) {}); err != nil || len(f.log) != 3 {
		t.Errorf("%v %v", err, f.log)
	}
	f.log, f.fixed, f.refuse = nil, map[int]bool{}, 210
	if err := CreateSnapshotAllVMs(cfg, "s2", "", func(string) {}); err == nil || len(f.log) != 0 {
		t.Errorf("a snapshot although one VM would freeze: %v %v", err, f.log)
	}
}

func (f *fakePVE) DeleteVMSnapshot(_ context.Context, _ string, id int, _ string, force bool) error {
	if id == f.refuse || (f.broken[id] != "") != force {
		return fmt.Errorf("no logical volume")
	}
	f.log = append(f.log, fmt.Sprintf("del %d", id))
	return nil
}

// A snapshot that was broken off is only an entry, without a disk.
func TestBrokenOffSnapshot(t *testing.T) {
	f := fakeCluster(t)
	f.broken = map[int]string{201: "prepare"}
	if err := RollbackAllVMs(cfg, "s1", func(string) {}); err == nil || len(f.log) != 0 {
		t.Errorf("went back to half a snapshot: %v %v", err, f.log)
	}
	f.refuse = 200
	err := DeleteSnapshotAllVMs(cfg, "s1", func(string) {})
	if err == nil || strings.Join(f.log, ",") != "del 201,del 210" {
		t.Errorf("one that fails must not keep the others: %v %v", err, f.log)
	}
}
