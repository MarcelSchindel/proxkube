package scale

// orphans.go — finding and pruning Proxmox VMs that match the cluster naming
// convention but are not joined to Kubernetes.

import (
	"context"
	"fmt"
	"strings"
	"time"

	cluster "github.com/MarcelSchindel/proxkube/internal/cluster"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// OrphanVM is a Proxmox VM that matches the cluster name prefix but is not
// present in Kubernetes.
type OrphanVM struct {
	VMID int
	Name string
	Node string
}

// FindOrphanVMs lists Proxmox VMs that match the cluster naming convention but
// are absent from the Kubernetes node registry. Without an answer from
// Kubernetes there is no result: every VM of the cluster would look orphaned.
func FindOrphanVMs(cfg core.Config, pc proxmox.Client, k8sClient kubernetes.Interface) ([]OrphanVM, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	vms, err := proxmox.ListAllVMs(ctx, pc, proxmox.SearchNodes(ctx, pc, cfg.ProxmoxNode, cfg.ProxmoxNodes, cfg.CPPveNodes, cfg.WorkerPveNodes))
	if err != nil {
		return nil, fmt.Errorf("list proxmox VMs: %w", err)
	}

	listCtx, listCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer listCancel()
	nodeList, err := k8sClient.CoreV1().Nodes().List(listCtx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("Kubernetes does not answer, so it is not known which VMs are in use: %w", err) //nolint:staticcheck // a name
	}
	k8sNames := map[string]bool{}
	for _, n := range nodeList.Items {
		k8sNames[n.Name] = true
	}

	workerPfx := cluster.VMPrefixWorker(cfg.ClusterName)
	cpPfx := cluster.VMPrefixCP(cfg.ClusterName)
	var orphans []OrphanVM
	inUse := 0
	for _, vm := range vms {
		name := strings.TrimSpace(vm.Name)
		if !strings.HasPrefix(name, workerPfx) && !strings.HasPrefix(name, cpPfx) {
			continue
		}
		if k8sNames[name] {
			inUse++
			continue
		}
		orphans = append(orphans, OrphanVM{VMID: vm.VMID, Name: name, Node: vm.Node})
	}
	if len(orphans) > 0 && inUse == 0 {
		return nil, fmt.Errorf("none of the %d VMs of %q is a node of this Kubernetes cluster – the kubeconfig probably belongs to another one", len(orphans), cfg.ClusterName)
	}
	return orphans, nil
}

// PruneOrphans finds orphan VMs and, unless dryRun is true, destroys them via
// destroyFn. Lines of human-readable progress are sent to onLine.
func PruneOrphans(cfg core.Config, pc proxmox.Client, k8sClient kubernetes.Interface, dryRun bool, destroyFn func(vmid int, node string) error, onLine func(string)) ([]OrphanVM, error) {
	orphans, err := FindOrphanVMs(cfg, pc, k8sClient)
	if err != nil {
		return nil, err
	}
	if len(orphans) == 0 {
		onLine("✓ No orphan VMs found — all cluster-named VMs are joined to Kubernetes.")
		return orphans, nil
	}

	onLine(fmt.Sprintf("Found %d orphan VM(s) on Proxmox (name matches cluster but not joined to k8s):", len(orphans)))
	for _, o := range orphans {
		onLine(fmt.Sprintf("  - VMID %d  %s", o.VMID, o.Name))
	}
	if dryRun {
		onLine("")
		onLine("(dry-run — nothing was destroyed)")
		return orphans, nil
	}

	for _, o := range orphans {
		onLine("")
		onLine(fmt.Sprintf("→ Destroying orphan VMID %d (%s)…", o.VMID, o.Name))
		if err := destroyFn(o.VMID, nodeOr(o.Node, cfg.ProxmoxNode)); err != nil {
			onLine(fmt.Sprintf("  ⚠ destroy failed: %v", err))
			continue
		}
		onLine(fmt.Sprintf("  ✓ VMID %d destroyed", o.VMID))
	}
	onLine("")
	onLine(fmt.Sprintf("✓ Prune complete — %d orphan VM(s) removed", len(orphans)))
	return orphans, nil
}
