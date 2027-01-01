package scale

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

type fakePVE struct {
	proxmox.Client
	vms     []proxmox.VMStatus
	deleted []int
}

func (f *fakePVE) ListNodes(context.Context) ([]proxmox.NodeStatus, error) { return nil, nil }
func (f *fakePVE) ListQemuVMs(context.Context, string) ([]proxmox.VMStatus, error) {
	return f.vms, nil
}
func (f *fakePVE) StopVM(context.Context, string, int) error { return nil }
func (f *fakePVE) DeleteVM(_ context.Context, _ string, id int) error {
	f.deleted = append(f.deleted, id)
	return nil
}

const copyOf = `{"spec":{"volumeName":"%v","nodeID":"%n","healthyAt":"x","failedAt":""}}`

func replicas(pairs ...string) string {
	var out []string
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, strings.NewReplacer("%v", pairs[i], "%n", pairs[i+1]).Replace(copyOf))
	}
	return `{"items":[` + strings.Join(out, ",") + `]}`
}

type kube struct {
	log      []string
	replicas []string // one answer after the other, the last one stays
	pvs      string
	fail     string
}

func (k *kube) run(args ...string) (string, error) {
	line := strings.Join(args, " ")
	if k.fail != "" && strings.Contains(line, k.fail) {
		k.log = append(k.log, line)
		return "broken", errors.New("exit 1")
	}
	switch {
	case strings.Contains(line, "get pv"):
		if k.pvs == "" {
			return `{"items":[]}`, nil
		}
		return k.pvs, nil
	case strings.Contains(line, "get crd"):
		return "crd", nil
	case strings.Contains(line, "get replicas"):
		r := k.replicas[0]
		if len(k.replicas) > 1 {
			k.replicas = k.replicas[1:]
		}
		return r, nil
	}
	k.log = append(k.log, line)
	return "", nil
}

func remove(t *testing.T, k *kube, status string, force bool) ([]int, error) {
	t.Helper()
	copyTick, copyTimeout = time.Millisecond, 30*time.Millisecond
	pve := &fakePVE{vms: []proxmox.VMStatus{{VMID: 210, Name: "c-worker-1"}, {VMID: 999, Name: "other"}}}
	err := RemoveWorker(core.Config{ClusterName: "c", ProxmoxNode: "pve"}, Deps{PC: pve, Kubectl: k.run}, WorkerNodeInfo{Name: "c-worker-1", VMID: 999, Status: status}, force, func(string) {})
	return pve.deleted, err
}

func TestRemoveWorkerMovesTheDataFirst(t *testing.T) {
	k := &kube{replicas: []string{replicas("a", "c-worker-1", "b", "c-worker-1", "b", "c-worker-2"), replicas("a", "c-worker-1", "a", "c-worker-2", "b", "c-worker-2")}}
	deleted, err := remove(t, k, "Ready", false)
	if err != nil || len(deleted) != 1 || deleted[0] != 210 { // by name, not by the number the caller believes
		t.Fatalf("%v, deleted %v", err, deleted)
	}
	log := strings.Join(k.log, "\n")
	if !strings.Contains(log, `"evictionRequested":true`) || strings.Index(log, "evictionRequested") > strings.Index(log, "drain") || strings.Index(log, "drain") > strings.Index(log, "delete node") {
		t.Errorf("wrong order:\n%s", log)
	}
}

// Whatever goes wrong before the end: the disk must not be deleted.
func TestRemoveWorkerKeepsTheVM(t *testing.T) {
	local := `{"items":[{"spec":{"claimRef":{"namespace":"apps","name":"db"},"nodeAffinity":{"required":{"nodeSelectorTerms":[{"matchExpressions":[{"key":"kubernetes.io/hostname","values":["c-worker-1"]}]}]}}},"status":{"phase":"Bound"}}]}`
	safe, onlyOne := replicas("a", "c-worker-2"), replicas("a", "c-worker-1")
	for name, k := range map[string]*kube{
		"drain":       {replicas: []string{safe}, fail: "drain"},
		"cordon":      {replicas: []string{safe}, fail: "cordon"},
		"volumes":     {replicas: []string{safe}, fail: "get pv"},
		"longhorn":    {replicas: []string{safe}, fail: "get crd"},
		"copies":      {replicas: []string{safe}, fail: "get replicas"},
		"delete node": {replicas: []string{safe}, fail: "delete node"},
		"only copy":   {replicas: []string{onlyOne}},
		"local disk":  {replicas: []string{safe}, pvs: local},
	} {
		deleted, err := remove(t, k, "Ready", false)
		if err == nil || len(deleted) > 0 {
			t.Errorf("%s: err = %v, deleted = %v", name, err, deleted)
		}
		if !strings.Contains(strings.Join(k.log, "\n"), "uncordon c-worker-1") {
			t.Errorf("%s: the worker stays closed: %v", name, k.log)
		}
	}
}

func TestRemoveDeadWorkerNeedsForce(t *testing.T) {
	if deleted, err := remove(t, &kube{replicas: []string{replicas("a", "c-worker-1")}}, "NotReady", false); err == nil || len(deleted) > 0 {
		t.Errorf("err = %v, deleted = %v", err, deleted)
	}
	if deleted, err := remove(t, &kube{replicas: []string{replicas("a", "c-worker-1")}, fail: "drain"}, "NotReady", true); err != nil || len(deleted) != 1 {
		t.Errorf("force: err = %v, deleted = %v", err, deleted)
	}
}

// Without an answer from Kubernetes every VM looks orphaned.
func TestOrphansNeedAnAnswer(t *testing.T) {
	pve := &fakePVE{vms: []proxmox.VMStatus{{VMID: 200, Name: "c-cp-1"}, {VMID: 210, Name: "c-worker-1"}, {VMID: 211, Name: "c-worker-2"}}}
	cfg := core.Config{ClusterName: "c", ProxmoxNode: "pve"}
	down := fake.NewClientset()
	down.PrependReactor("list", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("connection refused")
	})
	node := func(n string) runtime.Object { return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: n}} }
	for name, c := range map[string]*fake.Clientset{"no answer": down, "another cluster": fake.NewClientset(node("x-cp-1"))} {
		destroyed := 0
		got, err := PruneOrphans(cfg, pve, c, false, func(OrphanVM, string) error { destroyed++; return nil }, func(string) {})
		if err == nil || len(got) > 0 || destroyed > 0 {
			t.Errorf("%s: %v %v, destroyed %d", name, got, err, destroyed)
		}
	}
	got, err := FindOrphanVMs(cfg, pve, fake.NewClientset(node("c-cp-1"), node("c-worker-1")))
	if err != nil || len(got) != 1 || got[0].VMID != 211 {
		t.Errorf("%v %v", got, err)
	}
}
