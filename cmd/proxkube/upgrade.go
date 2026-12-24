package main

import upgradepkg "github.com/MarcelSchindel/proxkube/internal/lifecycle/upgrade"

type upgradeData = upgradepkg.Data

func gatherUpgradeData(cfg runtimeConfig) (upgradeData, error) {
	return upgradepkg.GatherData(cfg)
}

func runUpgradePipeline(cfg runtimeConfig, targetVersion string, onLine func(string)) error {
	return upgradepkg.RunUpgradePipeline(cfg, targetVersion, onLine)
}
