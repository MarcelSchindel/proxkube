package main

// logs.go — thin shim; all logic lives in internal/cluster/logs.

import (
	clusterlogs "github.com/MarcelSchindel/proxkube/internal/cluster/logs"
)

// addonSelector is kept as a local type alias so logs_ui.go compiles unchanged.
type addonSelector = clusterlogs.Selector

func buildLogsDeps() *clusterlogs.Deps {
	return &clusterlogs.Deps{
		AddonNames:   addonNames,
		NewK8sClient: newKubernetesClient,
	}
}

func runLogs(cfg runtimeConfig, addon string, tail int, hasAddon bool) error {
	return clusterlogs.Run(cfg, addon, tail, hasAddon, buildLogsDeps())
}

func runLogsCapture(cfg runtimeConfig, addon string, tail int) ([]string, error) {
	return clusterlogs.Capture(cfg, addon, tail, buildLogsDeps())
}

// addonLogSelector is called by logs_ui.go to check whether an addon has a
// log selector defined.
func addonLogSelector(name string) (addonSelector, bool) {
	return clusterlogs.AddonSelector(name)
}
