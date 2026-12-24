package main

// list.go — shim: pure inventory-parsing helpers live in internal/cluster/list.
// CLI orchestration (runList) stays here because it calls cmd-level pveSSH.

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	listpkg "github.com/MarcelSchindel/proxkube/internal/cluster/list"
)

func runList(cfg runtimeConfig) error {
	fmt.Println("Known clusters")

	pattern := filepath.Join(cfg.LogDir, "*-inventory.yaml")
	invs, _ := filepath.Glob(pattern)
	sort.Strings(invs)
	if len(invs) == 0 {
		fmt.Printf("No cluster inventories found in %s.\n", cfg.LogDir)
		return nil
	}

	for _, inv := range invs {
		name := strings.TrimSuffix(filepath.Base(inv), "-inventory.yaml")
		fmt.Println()
		fmt.Println(" ", name)
		lines, err := extractInventorySummary(inv)
		if err != nil {
			fmt.Printf("    (failed to read inventory: %v)\n", err)
			continue
		}
		if len(lines) == 0 {
			fmt.Println("    (no summary fields found)")
			continue
		}
		for _, l := range lines {
			fmt.Println("   ", l)
		}
	}

	if cfg.KubectlOnProxmox {
		fmt.Printf("\nkubeconfigs on Proxmox host (%s):\n", cfg.ProxmoxHost)
		out, err := pveSSH(cfg, "ls /root/.kube/config-* 2>/dev/null | while read f; do echo \"  $(basename $f)\"; done || echo '  (none)'")
		if err != nil && strings.TrimSpace(out) == "" {
			fmt.Println("  (Proxmox not reachable)")
			return nil
		}
		fmt.Print(out)
	}

	return nil
}

// extractInventorySummary delegates to the internal package.
func extractInventorySummary(path string) ([]string, error) {
	return listpkg.ExtractInventorySummary(path)
}
