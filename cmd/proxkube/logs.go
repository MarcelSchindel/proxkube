package main

// logs.go — thin shim; all logic lives in internal/cluster/logs.

import (
	clusterlogs "github.com/MarcelSchindel/proxkube/internal/cluster/logs"
)

func buildLogsDeps() *clusterlogs.Deps {
	return &clusterlogs.Deps{
		AddonNames:   addonNames,
		NewK8sClient: newKubernetesClient,
	}
}

func runLogs(cfg runtimeConfig, addon string, tail int, hasAddon bool) error {
	return clusterlogs.Run(cfg, addon, tail, hasAddon, buildLogsDeps())
}
