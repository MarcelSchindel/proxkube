package install

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

func haConfig() core.Config {
	return core.Config{
		ClusterName: "k8s", ProxmoxNode: "pve1",
		CPCount: 3, CPVMIDStart: 200, CPIPStart: "10.0.0.200",
		WorkerCount: 2, WorkerVMIDStart: 210, WorkerIPStart: "10.0.0.210",
		LBEnabled: true, LBCount: 2, LBVMID: 199, LB2VMID: 198, LBIP: "10.0.0.199", LBVIP: "10.0.0.196",
		CPPveNodes: "pve1,pve2,pve3", WorkerPveNodes: "pve2,pve3", LBPveNodes: "pve1,pve2",
	}
}

func TestBuildVMPlanPlacementAndLBPair(t *testing.T) {
	plan := BuildVMPlan(haConfig())
	got := map[string]string{}
	for _, p := range plan {
		got[p.Name] = p.Node + " " + p.IP
	}
	want := map[string]string{
		"k8s-lb":       "pve1 10.0.0.199",
		"k8s-lb-2":     "pve2 10.0.0.195",
		"k8s-cp-1":     "pve1 10.0.0.200",
		"k8s-cp-2":     "pve2 10.0.0.201",
		"k8s-cp-3":     "pve3 10.0.0.202",
		"k8s-worker-1": "pve2 10.0.0.210",
		"k8s-worker-2": "pve3 10.0.0.211",
	}
	if len(plan) != len(want) {
		t.Fatalf("plan has %d VMs: %v", len(plan), got)
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s = %q, want %q", name, got[name], w)
		}
	}
	if n := PlanNodes(haConfig()); strings.Join(n, ",") != "pve1,pve2,pve3" {
		t.Errorf("PlanNodes = %v", n)
	}
	if WorkerNode(haConfig(), 2) != "pve2" {
		t.Errorf("third worker should cycle back to pve2")
	}
}

func TestBuildVMPlanSingleNodeUnchanged(t *testing.T) {
	cfg := core.Config{ClusterName: "k", ProxmoxNode: "pve", CPCount: 1, CPVMIDStart: 200, CPIPStart: "10.0.0.200", LBCount: 1, LBEnabled: true}
	plan := BuildVMPlan(cfg)
	if len(plan) != 1 || plan[0].Node != "pve" || plan[0].Name != "k-cp-1" {
		t.Errorf("single node plan: %+v", plan)
	}
	// an external control plane makes the LB necessary even with one VM CP
	cfg.CPExternalIPs = "10.0.0.50"
	if lbs := LBPlans(cfg); len(lbs) != 1 {
		t.Errorf("external CP should enable the LB: %+v", lbs)
	}
}

// cloneFake records clone/migrate calls; clones with a foreign target fail like on local storage.
type cloneFake struct {
	proxmox.Client
	calls []string
}

func (f *cloneFake) CloneVM(_ context.Context, node string, _, vmid int, _, _, _, target, _ string) error {
	if target != "" && target != node {
		f.calls = append(f.calls, "clone-target-refused")
		return errors.New("can't clone to non-shared storage 'local-lvm'")
	}
	f.calls = append(f.calls, "clone@"+node)
	return nil
}

func (f *cloneFake) MigrateVM(_ context.Context, node string, _ int, target, _ string) error {
	f.calls = append(f.calls, "migrate "+node+"->"+target)
	return nil
}

type nopReporter struct{ LineReporter }

func TestCloneToNodeMigratesWithLocalStorage(t *testing.T) {
	cfg := haConfig()
	f := &cloneFake{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := CloneToNode(ctx, nopReporter{LineReporter(func(string) {})}, f, cfg, 202, "k8s-cp-3", "pve3"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, ","); got != "clone-target-refused,clone@pve1,migrate pve1->pve3" {
		t.Errorf("calls = %s", got)
	}
	f.calls = nil
	if err := CloneToNode(ctx, nopReporter{LineReporter(func(string) {})}, f, cfg, 200, "k8s-cp-1", "pve1"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, ","); got != "clone@pve1" {
		t.Errorf("local clone calls = %s", got)
	}
}
