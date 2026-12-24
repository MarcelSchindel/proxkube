package main

// upgrade_preflight.go — thin shim; all logic lives in internal/lifecycle/upgrade.

import (
	"fmt"

	upgradepkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/upgrade"
	doc "github.com/MarcelSchindel/proxkube/internal/observability/doctor"
)

// upgradePreflightData is a type alias so upgrade_preflight_ui.go can name it.
type upgradePreflightData = upgradepkg.PreflightData

// gatherUpgradePreflight is the entry point used by the TUI health view.
func gatherUpgradePreflight(cfg runtimeConfig) (upgradepkg.PreflightData, error) {
	return upgradepkg.GatherPreflight(cfg)
}

// runUpgradePreflightCLI prints a text report and returns an error if any
// check failed.
func runUpgradePreflightCLI(cfg runtimeConfig) error {
	data, err := gatherUpgradePreflight(cfg)
	if err != nil {
		return err
	}
	fmt.Printf("Upgrade Preflight — %s\n", data.ClusterName)
	if data.CurrentVersion != "" {
		fmt.Printf("Current: %s (1.%d)\n", data.CurrentVersion, data.CurrentMinor)
	}
	fmt.Printf("%d pass  %d warn  %d fail\n\n", data.PassCount, data.WarnCount, data.FailCount)
	for _, sec := range data.Sections {
		fmt.Printf("── %s ── %s\n", sec.Title, sec.Summary)
		for _, it := range sec.Items {
			icon := "•"
			switch it.Status {
			case doc.OK:
				icon = "✓"
			case doc.Warn:
				icon = "!"
			case doc.Fail:
				icon = "✗"
			}
			indent := "  "
			if it.Value == "" {
				fmt.Printf("%s%s  %s\n", indent, icon, it.Label)
			} else {
				fmt.Printf("%s%s  %-40s  %s\n", indent, icon, it.Label, it.Value)
			}
		}
		fmt.Println()
	}
	if data.FailCount > 0 {
		return fmt.Errorf("%d preflight check(s) failed", data.FailCount)
	}
	return nil
}
