package scale

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/proxmox"
)

// remove.go – takes a worker out of the cluster. Its disk is deleted in the
// end, so everything before that must have worked.

const longhornNS = "longhorn-system"

// how long the copies of the data may take, and the time between two looks
var (
	copyTimeout = 90 * time.Minute
	copyTick    = 10 * time.Second
)

// RemoveWorker moves the data and the workloads of a worker to other nodes,
// takes it out of Kubernetes and deletes its VM. If one of these steps fails,
// the VM stays and the worker goes on working.
//
// force is for a worker that is broken for good: it goes even if it cannot be
// emptied any more. What was stored only there is lost then.
func RemoveWorker(cfg core.Config, deps Deps, worker WorkerNodeInfo, force bool, onLine func(string)) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
	defer cancel()
	onLine(fmt.Sprintf("Removing worker: %s", worker.Name))

	vm, err := findVM(ctx, cfg, deps.PC, worker.Name)
	if err != nil {
		return err
	}
	if worker.Status != "Ready" && !force {
		return fmt.Errorf("%s does not answer (%s), so its data cannot be moved and nothing was removed. If it will not come back: proxkube scale remove %s --force. Data that is stored only there is lost then", worker.Name, worker.Status, worker.Name)
	}
	if err := empty(deps, worker.Name, onLine); err != nil {
		if !force {
			reopen(deps, worker.Name, onLine)
			return fmt.Errorf("%w – nothing was removed, %s goes on working", err, worker.Name)
		}
		onLine("  ⚠ " + err.Error() + " (going on because of --force)")
	}

	onLine("  → Taking the node out of Kubernetes…")
	if out, err := deps.Kubectl("delete", "node", worker.Name, "--ignore-not-found", "--timeout=60s"); err != nil {
		if !force {
			reopen(deps, worker.Name, onLine)
			return fmt.Errorf("delete node: %w: %s – the VM was not deleted", err, strings.TrimSpace(out))
		}
		onLine("  ⚠ " + strings.TrimSpace(out))
	}

	if vm == nil {
		onLine(fmt.Sprintf("✓ %s is removed. It had no VM on Proxmox", worker.Name))
		onLine("  To clean up the device itself, run there: sudo kubeadm reset")
		return nil
	}
	onLine(fmt.Sprintf("  → Deleting VM %d on %s…", vm.VMID, vm.Node))
	if err := deps.PC.StopVM(ctx, vm.Node, vm.VMID); err != nil {
		onLine(fmt.Sprintf("  ⚠ stop: %v", err))
	}
	time.Sleep(min(3*time.Second, copyTick))
	if err := deps.PC.DeleteVM(ctx, vm.Node, vm.VMID); err != nil {
		return fmt.Errorf("%s left the cluster, but its VM %d is still there: %w", worker.Name, vm.VMID, err)
	}
	onLine("")
	onLine(fmt.Sprintf("✓ Worker %s removed", worker.Name))
	return nil
}

// findVM looks the VM up by its name. The number alone could belong to
// another VM by now. nil: the worker has no VM.
func findVM(ctx context.Context, cfg core.Config, pc proxmox.Client, name string) (*proxmox.PlacedVM, error) {
	vms, err := proxmox.ListAllVMs(ctx, pc, proxmox.SearchNodes(ctx, pc, cfg.ProxmoxNode, cfg.ProxmoxNodes, cfg.WorkerPveNodes, cfg.CPPveNodes))
	if err != nil {
		return nil, fmt.Errorf("list the VMs: %w", err)
	}
	for i := range vms {
		if strings.TrimSpace(vms[i].Name) == name {
			return &vms[i], nil
		}
	}
	return nil, nil //nolint:nilnil // no VM is a valid answer
}

// empty moves everything away from a node.
func empty(deps Deps, node string, onLine func(string)) error {
	local, err := localVolumes(deps, node)
	if err != nil {
		return err
	}
	if len(local) > 0 {
		return fmt.Errorf("these volumes are stored only on %s and would be deleted with it: %s", node, strings.Join(local, ", "))
	}
	if out, err := deps.Kubectl("cordon", node); err != nil {
		return fmt.Errorf("cordon: %w: %s", err, strings.TrimSpace(out))
	}
	if err := copyAway(deps, node, onLine); err != nil {
		return err
	}
	onLine("  → Moving the workloads to other nodes…")
	if out, err := deps.Kubectl("drain", node, "--ignore-daemonsets", "--delete-emptydir-data", "--force", "--timeout=10m"); err != nil {
		lines := strings.Split(strings.TrimSpace(out), "\n")
		return fmt.Errorf("the workloads could not be moved: %w: %s", err, lines[len(lines)-1])
	}
	onLine("  ✓ The node is empty")
	// a volume may have got a new copy here in the meantime
	return copyAway(deps, node, onLine)
}

// reopen undoes what empty did to a node that stays.
func reopen(deps Deps, node string, onLine func(string)) {
	_ = evict(deps, node, false)
	if _, err := deps.Kubectl("uncordon", node); err != nil {
		onLine(fmt.Sprintf("  ⚠ %s is still closed for new workloads: kubectl uncordon %s", node, node))
	}
}

// localVolumes finds volumes that exist only on this node (local-path).
func localVolumes(deps Deps, node string) ([]string, error) {
	out, err := deps.Kubectl("get", "pv", "-o", "json")
	if err != nil {
		return nil, fmt.Errorf("list the volumes: %w: %s", err, strings.TrimSpace(out))
	}
	var list struct {
		Items []struct {
			Spec struct {
				ClaimRef *struct {
					Namespace string `json:"namespace"`
					Name      string `json:"name"`
				} `json:"claimRef"`
				NodeAffinity struct {
					Required struct {
						Terms []struct {
							Match []struct {
								Key    string   `json:"key"`
								Values []string `json:"values"`
							} `json:"matchExpressions"`
						} `json:"nodeSelectorTerms"`
					} `json:"required"`
				} `json:"nodeAffinity"`
			} `json:"spec"`
			Status struct {
				Phase string `json:"phase"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, fmt.Errorf("list the volumes: %w", err)
	}
	var found []string
	for _, pv := range list.Items {
		if pv.Status.Phase != "Bound" || pv.Spec.ClaimRef == nil {
			continue
		}
		for _, t := range pv.Spec.NodeAffinity.Required.Terms {
			for _, m := range t.Match {
				if m.Key == "kubernetes.io/hostname" && len(m.Values) == 1 && m.Values[0] == node {
					found = append(found, pv.Spec.ClaimRef.Namespace+"/"+pv.Spec.ClaimRef.Name)
				}
			}
		}
	}
	return found, nil
}

// copyAway waits until every Longhorn volume has a good copy on another node,
// and asks Longhorn to make the ones that are missing.
func copyAway(deps Deps, node string, onLine func(string)) error {
	out, err := deps.Kubectl("get", "crd", "replicas.longhorn.io", "--ignore-not-found", "-o", "name")
	if err != nil {
		return fmt.Errorf("look for Longhorn: %w: %s", err, strings.TrimSpace(out))
	}
	if strings.TrimSpace(out) == "" {
		return nil
	}
	only, err := onlyHere(deps, node)
	if err != nil || len(only) == 0 {
		return err
	}
	onLine(fmt.Sprintf("  → %d volume(s) have their only copy here, Longhorn copies them to other nodes…", len(only)))
	if err := evict(deps, node, true); err != nil {
		return err
	}
	last, since := len(only), time.Now()
	for len(only) > 0 {
		if time.Since(since) > copyTimeout {
			return fmt.Errorf("these volumes still have their only copy on %s: %s. Is there enough space on the other nodes?", node, strings.Join(only, ", "))
		}
		time.Sleep(copyTick)
		if only, err = onlyHere(deps, node); err != nil {
			return err
		}
		if len(only) < last {
			last, since = len(only), time.Now()
			onLine(fmt.Sprintf("    %d left", last))
		}
	}
	onLine("  ✓ All data has a copy on another node")
	return nil
}

func evict(deps Deps, node string, on bool) error {
	out, err := deps.Kubectl("-n", longhornNS, "patch", "nodes.longhorn.io", node, "--type", "merge", "-p",
		fmt.Sprintf(`{"spec":{"allowScheduling":%t,"evictionRequested":%t}}`, !on, on))
	if err != nil {
		return fmt.Errorf("Longhorn node: %w: %s", err, strings.TrimSpace(out)) //nolint:staticcheck // a name
	}
	return nil
}

// onlyHere lists the volumes without a good copy on another node.
func onlyHere(deps Deps, node string) ([]string, error) {
	out, err := deps.Kubectl("-n", longhornNS, "get", "replicas.longhorn.io", "-o", "json")
	if err != nil {
		return nil, fmt.Errorf("list the copies of the volumes: %w: %s", err, strings.TrimSpace(out))
	}
	var list struct {
		Items []struct {
			Spec struct {
				Volume    string `json:"volumeName"`
				Node      string `json:"nodeID"`
				HealthyAt string `json:"healthyAt"`
				FailedAt  string `json:"failedAt"`
			} `json:"spec"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, errors.New("list the copies of the volumes: no valid answer")
	}
	here, safe := map[string]bool{}, map[string]bool{}
	for _, r := range list.Items {
		switch {
		case r.Spec.Node == node:
			here[r.Spec.Volume] = true
		case r.Spec.Node != "" && r.Spec.HealthyAt != "" && r.Spec.FailedAt == "":
			safe[r.Spec.Volume] = true
		}
	}
	var only []string
	for v := range here {
		if !safe[v] {
			only = append(only, v)
		}
	}
	slices.Sort(only)
	return only, nil
}
