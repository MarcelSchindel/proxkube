package main

// destroy.go — shim: all destroy logic lives in internal/lifecycle/destroy.

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"

	destroypkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/destroy"
)

type destroyVM = destroypkg.DestroyVM

func runDestroy(cfg runtimeConfig, cfgPath string) error {
	fmt.Printf("Deleting cluster: %s\n", cfg.ClusterName)
	fmt.Println("WARNING: Deletes ALL VMs and kubeconfig.")
	fmt.Printf("Enter cluster name [%s/N]: ", cfg.ClusterName)
	reader := bufio.NewReader(os.Stdin)
	answer, _ := reader.ReadString('\n')
	if strings.TrimSpace(answer) != cfg.ClusterName {
		fmt.Println("Aborted.")
		return nil
	}

	cp1 := incrementIPv4(cfg.CPIPStart, 0)
	exportWildcardTLS(cfg, cp1)

	pc, err := newProxmoxClient(cfg)
	if err != nil {
		return err
	}
	for _, vm := range destroyVMPlan(cfg) {
		if err := destroyVMByID(cfg, pc, vm.VMID, vm.Node); err != nil {
			fmt.Printf("  warn: destroy vm %d (%s): %v\n", vm.VMID, vm.Name, err)
		}
	}

	if err := cleanupLocalFiles(cfg, cfgPath); err != nil {
		fmt.Printf("  warn: local cleanup: %v\n", err)
	}
	cleanupKnownHostsLocal(cfg)
	cleanupKubeConfigContextLocal(cfg)
	if cfg.KubectlOnProxmox {
		cleanupKubectlOnProxmox(cfg)
		cleanupKnownHostsOnProxmox(cfg)
	}
	cleanupTemplateVM(cfg, pc)
	cleanupHelmOnProxmox(cfg)
	cleanupHetznerPortForwarding(cfg)
	if _, err := cleanupCloudflareRecords(cfg); err != nil {
		fmt.Printf("  warn: cloudflare cleanup: %v\n", err)
	}
	if err := cleanupTailscaleDevices(cfg); err != nil {
		fmt.Printf("  warn: tailscale cleanup: %v\n", err)
	}
	fmt.Printf("Cluster %s deleted.\n", cfg.ClusterName)
	if note := hetznerCostNote(cfg); note != "" {
		fmt.Println(note)
	}
	return nil
}

func exportWildcardTLS(cfg runtimeConfig, cp1 string) {
	destroypkg.ExportWildcardTLS(cfg, cp1)
}

func destroyVMPlan(cfg runtimeConfig) []destroyVM {
	return destroypkg.VMPlan(cfg, newProxmoxClient)
}

func destroyVMByID(cfg runtimeConfig, pc ProxmoxClient, vmid int, preferredNode string) error {
	return destroypkg.DestroyVMByID(cfg, pc, vmid, preferredNode, func(s string) { installEventf("%s", s) })
}

func cleanupLocalFiles(cfg runtimeConfig, cfgPath string) error {
	return destroypkg.CleanupLocalFiles(cfg, cfgPath, installerStatePath(cfgPath))
}

func cleanupKnownHostsLocal(cfg runtimeConfig) { destroypkg.CleanupKnownHostsLocal(cfg) }
func cleanupKnownHostsOnProxmox(cfg runtimeConfig) {
	destroypkg.CleanupKnownHostsOnProxmox(cfg)
}
func cleanupKubeConfigContextLocal(cfg runtimeConfig) {
	destroypkg.CleanupKubeConfigContextLocal(cfg)
}
func cleanupKubectlOnProxmox(cfg runtimeConfig) {
	destroypkg.CleanupKubectlOnProxmox(cfg, shellEscape)
}
func cleanupTemplateVM(cfg runtimeConfig, pc ProxmoxClient) {
	destroypkg.CleanupTemplateVM(cfg, pc)
}
func cleanupHelmOnProxmox(cfg runtimeConfig) {
	destroypkg.CleanupHelmOnProxmox(cfg)
}
func cleanupHetznerPortForwarding(cfg runtimeConfig) {
	destroypkg.CleanupHetznerPortForwarding(cfg)
}
func cleanupCloudflareRecords(cfg runtimeConfig) ([]string, error) {
	return destroypkg.CleanupCloudflareRecords(cfg, 10*time.Second)
}
func cleanupTailscaleDevices(cfg runtimeConfig) error {
	return destroypkg.CleanupTailscaleDevices(cfg, 10*time.Second)
}

// hetznerCostNote reminds that a rented server goes on without the cluster.
func hetznerCostNote(cfg runtimeConfig) string {
	n := strings.TrimSpace(cfg.EnvString("HETZNER_SERVER_NUMBER"))
	if n == "" {
		return ""
	}
	return "NOTE: Hetzner server " + n + " keeps running and COSTS MONEY until you cancel it: https://robot.hetzner.com/server"
}
