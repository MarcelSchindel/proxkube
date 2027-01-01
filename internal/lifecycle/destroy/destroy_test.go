package destroy

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

type fakePVE struct {
	proxmox.Client
	vms     map[string][]proxmox.VMStatus
	deleted []string
	down    bool
}

func (f *fakePVE) ListQemuVMs(_ context.Context, node string) ([]proxmox.VMStatus, error) {
	if f.down {
		return nil, errors.New("no answer")
	}
	return f.vms[node], nil
}
func (f *fakePVE) StopVM(context.Context, string, int) error { return nil }
func (f *fakePVE) DeleteVM(_ context.Context, node string, id int) error {
	f.deleted = append(f.deleted, fmt.Sprintf("%d@%s", id, node))
	return nil
}

func TestDestroyLooksAtTheName(t *testing.T) {
	cfg := core.Config{ClusterName: "k", ProxmoxNode: "pve1", ProxmoxNodes: "pve1,pve2"}
	f := &fakePVE{vms: map[string][]proxmox.VMStatus{"pve1": {{VMID: 200, Name: "nas"}, {VMID: 9000, Name: "ubuntu-noble-template"}, {VMID: 9001, Name: "windows"}}, "pve2": {{VMID: 201, Name: "k-cp-2"}}}}
	for _, c := range []struct {
		vm      DestroyVM
		wantErr bool
		deleted string
	}{
		{DestroyVM{200, "k-cp-1", "pve1"}, true, "[]"}, // somebody else has the number
		{DestroyVM{202, "k-cp-3", "pve1"}, false, "[]"},
		{DestroyVM{201, "k-cp-2", "pve1"}, false, "[201@pve2]"}, // it was moved
		{DestroyVM{9000, TemplateName, "pve1"}, false, "[9000@pve1]"},
		{DestroyVM{9001, TemplateName, "pve1"}, true, "[]"},
	} {
		f.deleted = nil
		err := Destroy(cfg, f, c.vm, func(string) {})
		if (err != nil) != c.wantErr || fmt.Sprint(f.deleted) != c.deleted {
			t.Errorf("%+v: err %v, deleted %v", c.vm, err, f.deleted)
		}
	}
	f.down, f.deleted = true, nil
	if err := Destroy(cfg, f, DestroyVM{201, "k-cp-2", "pve2"}, func(string) {}); err == nil || f.deleted != nil {
		t.Error("deleted without knowing what it is")
	}
}
