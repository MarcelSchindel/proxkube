package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/proxmox"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"
)

type vmResizeNodeInfo struct {
	name   string
	ip     string
	role   string // "control-plane" | "worker"
	vmid   int
	cores  int
	memory int // MiB
	// pveNode is the Proxmox node the VM runs on (clusters spread over several hosts)
	pveNode string
}

// proxmoxListAll lists the VMs of every Proxmox node the cluster may use.
func proxmoxListAll(ctx context.Context, cfg runtimeConfig, pc proxmox.Client) ([]proxmox.PlacedVM, error) {
	nodes := proxmox.SearchNodes(ctx, pc, cfg.ProxmoxNode, cfg.ProxmoxNodes, cfg.CPPveNodes, cfg.WorkerPveNodes, cfg.LBPveNodes)
	return proxmox.ListAllVMs(ctx, pc, nodes)
}

// gatherVMResizeNodes lists all cluster nodes with their current Proxmox CPU/memory.
func gatherVMResizeNodes(cfg runtimeConfig) ([]vmResizeNodeInfo, error) {
	nodes, err := gatherOSUpgradeNodes(cfg)
	if err != nil {
		return nil, err
	}

	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("proxmox client: %w", err)
	}

	lctx, lcancel := context.WithTimeout(context.Background(), 20*time.Second)
	placed, _ := proxmoxListAll(lctx, cfg, pc)
	lcancel()
	var out []vmResizeNodeInfo
	for _, n := range nodes {
		info := vmResizeNodeInfo{
			name: n.Name,
			ip:   n.IP,
			role: n.Role,
			vmid: n.VMID,
		}
		if n.VMID > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			info.pveNode = proxmox.NodeOf(placed, n.VMID, cfg.ProxmoxNode)
			st, stErr := pc.GetVMCurrentStatus(ctx, info.pveNode, n.VMID)
			cancel()
			if stErr == nil {
				info.cores = st.CPUs
				info.memory = int(st.MaxMem / 1024 / 1024)
			}
		}
		out = append(out, info)
	}
	return out, nil
}

// resizeVMNode drains/cordons the node, stops its Proxmox VM, applies the new
// cores+memory, restarts the VM, waits for it to re-join, then uncordons.
// evictNodeForResize drains a worker (or cordons a control plane) before its VM
// is stopped; failures are reported and the resize continues.
func evictNodeForResize(cfg runtimeConfig, node vmResizeNodeInfo, onLine func(string)) {
	if node.role != "worker" {
		onLine(fmt.Sprintf("  → Cordoning %s…", node.name))
		if _, err := kubectlRun(cfg, "cordon", node.name); err != nil {
			onLine(fmt.Sprintf("  ⚠ cordon warning: %v (continuing)", err))
		} else {
			onLine("  ✓ Cordoned")
		}
		return
	}
	onLine(fmt.Sprintf("  → Draining %s…", node.name))
	if _, err := kubectlRun(cfg, "drain", node.name,
		"--ignore-daemonsets", "--delete-emptydir-data", "--force"); err != nil {
		onLine(fmt.Sprintf("  ⚠ drain warning: %v (continuing)", err))
	} else {
		onLine("  ✓ Drained")
	}
}

func resizeVMNode(cfg runtimeConfig, node vmResizeNodeInfo, newCores, newMemoryMB int, onLine func(string)) error {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return fmt.Errorf("proxmox client: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
	defer cancel()
	pveNode := node.pveNode
	if pveNode == "" {
		placed, _ := proxmoxListAll(ctx, cfg, pc)
		pveNode = proxmox.NodeOf(placed, node.vmid, cfg.ProxmoxNode)
	}

	onLine(fmt.Sprintf("Resizing %s (VMID %d): %d→%d vCPU, %d→%d MiB",
		node.name, node.vmid, node.cores, newCores, node.memory, newMemoryMB))

	evictNodeForResize(cfg, node, onLine)

	onLine(fmt.Sprintf("  → Stopping VM %d…", node.vmid))
	if err := pc.StopVM(ctx, pveNode, node.vmid); err != nil {
		return fmt.Errorf("stop VM: %w", err)
	}
	time.Sleep(5 * time.Second)
	onLine("  ✓ VM stopped")

	onLine(fmt.Sprintf("  → Setting cores=%d memory=%dMiB on VMID %d…", newCores, newMemoryMB, node.vmid))
	params := map[string]string{
		"cores":  strconv.Itoa(newCores),
		"memory": strconv.Itoa(newMemoryMB),
	}
	cfgCtx, cfgCancel := context.WithTimeout(ctx, 30*time.Second)
	if err := pc.SetVMConfig(cfgCtx, pveNode, node.vmid, params); err != nil {
		cfgCancel()
		return fmt.Errorf("set VM config: %w", err)
	}
	cfgCancel()
	onLine("  ✓ VM config updated")

	onLine(fmt.Sprintf("  → Starting VM %d…", node.vmid))
	startCtx, startCancel := context.WithTimeout(ctx, 60*time.Second)
	if err := pc.StartVM(startCtx, pveNode, node.vmid); err != nil {
		startCancel()
		return fmt.Errorf("start VM: %w", err)
	}
	startCancel()

	if node.ip != "" {
		onLine(fmt.Sprintf("  → Waiting for SSH on %s (%s)…", node.name, node.ip))
		if err := sshpkg.WaitVM(ctx, cfg, node.ip, 5*time.Minute, 5*time.Second); err != nil {
			return fmt.Errorf("SSH timeout: %w", err)
		}
		onLine(fmt.Sprintf("  ✓ %s SSH reachable", node.name))
	}

	if node.role == "control-plane" {
		onLine("  → Waiting for API server /healthz…")
		if err := waitAPIServerHealthy(cfg, 120*time.Second); err != nil {
			return fmt.Errorf("API server did not recover: %w", err)
		}
		onLine("  ✓ API server healthy")
	}

	onLine(fmt.Sprintf("  → Uncordoning %s…", node.name))
	if _, err := kubectlRun(cfg, "uncordon", node.name); err != nil {
		onLine(fmt.Sprintf("  ⚠ uncordon: %v", err))
	} else {
		onLine("  ✓ Uncordoned")
	}

	onLine(fmt.Sprintf("✓ %s resized to %d vCPU / %d MiB.", node.name, newCores, newMemoryMB))
	_ = strings.TrimSpace("") // keep import
	return nil
}
