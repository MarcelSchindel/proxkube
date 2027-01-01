package main

import (
	"fmt"

	upgradepkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/upgrade"
)

type osUpgradeNodeInfo = upgradepkg.NodeInfo

func gatherOSUpgradeNodes(cfg runtimeConfig) ([]osUpgradeNodeInfo, error) {
	return upgradepkg.GatherOSUpgradeNodes(cfg)
}

func rollingOSUpgrade(cfg runtimeConfig, snapBefore bool, onLine func(string)) error {
	if snapBefore {
		if err := createSnapshotAllVMs(cfg, safeSnapName("pre-os-update"), "automatic snapshot before a proxkube action", onLine); err != nil {
			return fmt.Errorf("snapshot: %w – nothing was changed", err)
		}
	}
	return upgradepkg.RollingOSUpgrade(cfg, onLine, nil)
}
