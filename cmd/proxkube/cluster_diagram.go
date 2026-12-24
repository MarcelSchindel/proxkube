package main

import (
	diagrampkg "github.com/MarcelSchindel/proxkube/internal/cluster/diagram"
)

// ── type aliases ──────────────────────────────────────────────────────────────

// clusterDiagramData is the complete cluster diagram state.
type clusterDiagramData = diagrampkg.Data

// diagramNodeInfo describes one cluster node for the diagram view.
type diagramNodeInfo = diagrampkg.NodeInfo

// ── shims ─────────────────────────────────────────────────────────────────────

func gatherClusterDiagram(cfg runtimeConfig) (clusterDiagramData, error) {
	return diagrampkg.GatherData(cfg, &diagrampkg.Deps{
		NewK8sClient: newKubernetesClient,
		KubectlRun:   kubectlRun,
	})
}

func diagramFmtGiB(gib float64) string { return diagrampkg.FmtGiB(gib) }
