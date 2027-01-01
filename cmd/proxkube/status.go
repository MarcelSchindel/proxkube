package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	statuspkg "github.com/MarcelSchindel/proxkube/internal/cluster/status"
	k8shelpers "github.com/MarcelSchindel/proxkube/internal/k8s"
	sshpkg "github.com/MarcelSchindel/proxkube/internal/ssh"

	corev1 "k8s.io/api/core/v1"
)

type statusData = statuspkg.Data

func runStatus(cfg runtimeConfig, asJSON bool) error {
	if asJSON {
		// Für die Desktop-App: dieselben Daten wie unten, ohne Textauswertung
		d, _ := gatherStatusData(cfg)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(d)
	}
	fmt.Printf("Cluster status: %s\n\n", cfg.ClusterName)

	d, _ := gatherStatusData(cfg)

	fmt.Println("VM-Status (Proxmox):")
	if d.VMAPIok {
		if len(d.VMs) == 0 {
			fmt.Printf("  (no VMs matching cluster prefix '%s-' found on node %s)\n", cfg.ClusterName, cfg.ProxmoxNode)
		}
		for _, vm := range d.VMs {
			if vm.Node != "" {
				fmt.Printf("  VMID %-6d  %s (%s) @%s\n", vm.VMID, vm.Status, vm.Name, vm.Node)
			} else {
				fmt.Printf("  VMID %-6d  %s (%s)\n", vm.VMID, vm.Status, vm.Name)
			}
		}
	} else {
		for _, vm := range d.VMs {
			fmt.Printf("  VMID %-6d  %s\n", vm.VMID, d.VMHint)
		}
	}

	if !d.K8sReachable {
		fmt.Printf("\nKubernetes Nodes:\n  Not reachable (%s)\n", d.K8sErr)
		fmt.Printf("\nSystem pods (kube-system):\n  Not reachable\n")
		fmt.Printf("\nNode resources:\n  Not reachable\n")
		fmt.Printf("\nInventory: %s\n", d.InventoryPath)
		return nil
	}

	fmt.Println("\nKubernetes Nodes:")
	fmt.Printf("  %-28s %-8s %-16s %-15s %s\n", "NAME", "STATUS", "ROLE", "INTERNAL-IP", "VERSION")
	for _, n := range d.Nodes {
		fmt.Printf("  %-28s %-8s %-16s %-15s %s\n",
			n.Name, n.Ready, n.Role, n.IP, n.Version)
	}

	fmt.Println("\nSystem pods (kube-system):")
	fmt.Printf("  %-44s %-8s %-14s %-8s %s\n", "NAME", "READY", "STATUS", "RESTARTS", "NODE")
	for _, p := range d.Pods {
		fmt.Printf("  %-44s %-8s %-14s %-8d %s\n",
			p.Name, p.Ready, p.Phase, p.Restarts, p.Node)
	}
	if d.PodsTrimmed > 0 {
		fmt.Printf("  ... %d more pods omitted\n", d.PodsTrimmed)
	}

	fmt.Println("\nNode resources:")
	fmt.Printf("  %-28s %-14s %-14s %-10s\n", "NAME", "CPU alloc/cap", "MEM alloc/cap", "PODS")
	for _, n := range d.NodeRes {
		fmt.Printf("  %-28s %-14s %-14s %-10s\n", n.Name, n.CPU, n.Mem, n.Pods)
	}

	fmt.Printf("\nInventory: %s\n", d.InventoryPath)
	return nil
}

func nodeReadyStatus(n corev1.Node) string { return k8shelpers.NodeReadyStatus(n) }
func nodeRole(n corev1.Node) string        { return k8shelpers.NodeRole(n) }
func podReady(p corev1.Pod) string         { return k8shelpers.PodReady(p) }

// ── SSH helpers (migration shims → internal/ssh) ──────────────────────────────

// PVERunner abstracts SSH access to the Proxmox host. Alias of ssh.PVERunner.
type PVERunner = sshpkg.PVERunner

// VMSSHRunner abstracts SSH access to cluster VMs. Alias of ssh.VMRunner.
type VMSSHRunner = sshpkg.VMRunner

func newPVERunner(cfg runtimeConfig) PVERunner     { return sshpkg.NewPVERunner(cfg) }
func newVMSSHRunner(cfg runtimeConfig) VMSSHRunner { return sshpkg.NewVMRunner(cfg) }

func pveSSH(cfg runtimeConfig, remoteCommand string) (string, error) {
	return sshpkg.Run(cfg, remoteCommand)
}

func vmSSH(cfg runtimeConfig, ip, cmd string) (string, error) { return sshpkg.VM(cfg, ip, cmd) }
func vmSSHCtx(ctx context.Context, cfg runtimeConfig, ip, cmd string) (string, error) {
	return sshpkg.VMCtx(ctx, cfg, ip, cmd)
}
func vmSSHStream(ctx context.Context, cfg runtimeConfig, ip, cmd string, onLine func(string)) error {
	return sshpkg.VMStream(ctx, cfg, ip, cmd, onLine)
}

// ── status data shims ─────────────────────────────────────────────────────────

func buildStatusDeps() *statuspkg.Deps {
	return &statuspkg.Deps{
		NewProxmoxClient: newProxmoxClient,
		NewK8sClient:     newKubernetesClient,
	}
}

func gatherStatusData(cfg runtimeConfig) (statuspkg.Data, error) {
	return statuspkg.GatherData(cfg, buildStatusDeps())
}
