package main

// diagram.go — shim: NodeRow and node-discovery helpers live in
// internal/cluster/diagram.  Rendering (runDiagram, printDiagramMermaid)
// stays here because it calls cmd-level vmSSH / detectInstalledAddons.

import (
	"fmt"
	"strings"

	diagrampkg "github.com/MarcelSchindel/proxkube/internal/cluster/diagram"
)

// diagramNodeRow is a type alias for the internal NodeRow.
type diagramNodeRow = diagrampkg.NodeRow

func runDiagram(cfg runtimeConfig) error {
	cp1IP := incrementIPv4(cfg.CPIPStart, 0)
	k8sVersion := diagrampkg.K8sVersion(cfg, cp1IP, vmSSH)
	installed := diagrampkg.InstalledAddons(cfg, cp1IP, vmSSH, detectInstalledAddons)

	deployTarget := cfg.EnvString("DEPLOY_TARGET")
	if deployTarget == "" {
		deployTarget = "onprem"
	}
	cni := cfg.EnvString("CNI_PLUGIN")
	if cni == "" {
		cni = "?"
	}

	cps, workers := diagrampkg.DiscoverNodes(cfg, newKubernetesClient, incrementIPv4)

	fmt.Println()
	fmt.Printf("Cluster architecture  %s\n", cfg.ClusterName)
	fmt.Printf("  cluster: %s | target: %s | cni: %s\n", cfg.ClusterName, deployTarget, cni)
	fmt.Printf("  kubernetes server: %s\n", k8sVersion)
	fmt.Println()
	fmt.Println("  Control planes:")
	for _, cp := range cps {
		fmt.Printf("    - %s  %s\n", cp.Name, cp.IP)
	}
	fmt.Println("  Workers:")
	for _, w := range workers {
		fmt.Printf("    - %s  %s\n", w.Name, w.IP)
	}
	if cfg.LBEnabled && len(cps) > 1 {
		fmt.Printf("  LB VIP: %s (underlay %s)\n", cfg.EnvString("LB_VIP"), cfg.LBIP)
	}

	fmt.Println()
	if len(installed) > 0 {
		fmt.Printf("  Add-ons (detected): %s\n", strings.Join(installed, ", "))
	} else {
		fmt.Println("  Add-ons (detected): none")
	}

	printDiagramMermaid(cps, workers, installed)
	return nil
}

func printDiagramMermaid(cps, workers []diagramNodeRow, installed []string) {
	fmt.Println()
	fmt.Println("Mermaid (paste into Markdown)")
	fmt.Println("```mermaid")
	fmt.Println("flowchart TB")
	fmt.Printf("  clients[\"Internet / clients\"] --> api[\"Kubernetes API :6443\"]\n")
	fmt.Println("  api --> etcd[\"etcd on CPs\"]")
	fmt.Println("  subgraph cplane[\"Control plane\"]")
	for i, cp := range cps {
		fmt.Printf("    cp%d[\"%s %s\"]\n", i+1, cp.Name, cp.IP)
	}
	fmt.Println("  end")
	fmt.Println("  api --> cplane")
	if len(workers) > 0 {
		fmt.Println("  subgraph wplane[\"Workers\"]")
		for i, w := range workers {
			fmt.Printf("    w%d[\"%s %s\"]\n", i+1, w.Name, w.IP)
		}
		fmt.Println("  end")
		fmt.Println("  api --> wplane")
	}
	if len(installed) > 0 {
		label := strings.Join(installed, ", ")
		if len(label) > 180 {
			label = label[:177] + "..."
		}
		fmt.Printf("  addons[\"%s\"]\n", label)
		fmt.Println("  api --> addons")
	}
	fmt.Println("```")
	fmt.Println()
}
