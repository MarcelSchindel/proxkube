package main

// cost.go — migration shim: delegates to internal/observability/cost.

import costpkg "github.com/MarcelSchindel/proxkube/internal/observability/cost"

type vmCostRow = costpkg.VMRow
type clusterCostData = costpkg.ClusterData

func gatherClusterCost(cfg runtimeConfig) (costpkg.ClusterData, error) {
	return costpkg.GatherClusterData(cfg)
}

func fmtBytes(b uint64) string { return costpkg.FmtBytes(b) }
