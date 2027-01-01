package main

import (
	upgradepkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/upgrade"

	"context"
	"fmt"
	"time"

	"github.com/MarcelSchindel/proxkube/internal/proxmox"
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

func resizeVMNode(cfg runtimeConfig, node vmResizeNodeInfo, newCores, newMemoryMB int, onLine func(string)) error {
	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return err
	}
	return upgradepkg.Resize(cfg, pc, upgradepkg.ResizeVM{Node: node.name, PVENode: node.pveNode, VMID: node.vmid, Cores: newCores, MemoryMB: newMemoryMB}, onLine)
}
