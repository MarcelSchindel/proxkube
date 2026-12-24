package main

import (
	"encoding/json"
	"fmt"
)

// vm_resize_cli.go — non-interactive front-end for the TUI's VM resize:
//
//	proxkube vm-resize --list --json            nodes with current vCPU/RAM
//	proxkube vm-resize <node> [--memory MB] [--cores N]
//
// Unset values keep the current size. Used by proxkube Desktop.

type vmResizeArgs struct {
	Name     string
	MemoryMB int
	Cores    int
}

func parseVMResizeArgs(args []string) (vmResizeArgs, error) {
	a := vmResizeArgs{Name: firstPositional(append([]string{"vm-resize"}, collectCommandArgs(args, "vm-resize")...))}
	a.MemoryMB = flagInt(args, "--memory", 0)
	a.Cores = flagInt(args, "--cores", 0)
	switch {
	case a.Name == "":
		return a, fmt.Errorf("usage: proxkube vm-resize <node> [--memory MB] [--cores N]  |  vm-resize --list --json")
	case a.MemoryMB == 0 && a.Cores == 0:
		return a, fmt.Errorf("nothing to change — pass --memory and/or --cores")
	case a.MemoryMB != 0 && a.MemoryMB < 1024:
		return a, fmt.Errorf("--memory %d is too small (at least 1024 MB for a Kubernetes node)", a.MemoryMB)
	case a.Cores < 0 || a.Cores > 64:
		return a, fmt.Errorf("--cores %d is out of range", a.Cores)
	}
	return a, nil
}

type vmResizeJSON struct {
	Name     string `json:"name"`
	IP       string `json:"ip"`
	Role     string `json:"role"`
	VMID     int    `json:"vmid"`
	Cores    int    `json:"cores"`
	MemoryMB int    `json:"memoryMB"`
}

func runVMResize(cfg runtimeConfig, args []string) error {
	nodes, err := gatherVMResizeNodes(cfg)
	if err != nil {
		return err
	}
	if hasFlag(args, "--list") {
		out := make([]vmResizeJSON, 0, len(nodes))
		for _, n := range nodes {
			out = append(out, vmResizeJSON{Name: n.name, IP: n.ip, Role: n.role, VMID: n.vmid, Cores: n.cores, MemoryMB: n.memory})
		}
		b, err := json.MarshalIndent(map[string]any{"nodes": out}, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	a, err := parseVMResizeArgs(args)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if n.name != a.Name {
			continue
		}
		if n.vmid == 0 {
			return fmt.Errorf("%s has no Proxmox VM", a.Name)
		}
		cores, mem := n.cores, n.memory
		if a.Cores > 0 {
			cores = a.Cores
		}
		if a.MemoryMB > 0 {
			mem = a.MemoryMB
		}
		if err := resizeVMNode(cfg, n, cores, mem, func(l string) { fmt.Println(l) }); err != nil {
			return err
		}
		fmt.Println("  Tip: update CP_MEMORY/WORKER_MEMORY (CP_CORES/WORKER_CORES) in the .env so new nodes get the same size.")
		return nil
	}
	return fmt.Errorf("node %s not found in cluster %s", a.Name, cfg.ClusterName)
}
