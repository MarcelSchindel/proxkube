package main

import (
	upgradepkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/upgrade"
)

type osUpgradeNodeInfo = upgradepkg.NodeInfo

func gatherOSUpgradeNodes(cfg runtimeConfig) ([]osUpgradeNodeInfo, error) {
	return upgradepkg.GatherOSUpgradeNodes(cfg)
}
