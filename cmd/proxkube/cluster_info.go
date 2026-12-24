package main

// cluster_info.go — thin shim; all logic lives in internal/cluster/info.

import (
	clusterinfo "github.com/MarcelSchindel/proxkube/internal/cluster/info"
)

func buildClusterInfoDeps() *clusterinfo.Deps {
	return &clusterinfo.Deps{
		AddonHelmInfo:          addonHelmInfo,
		NodeRole:               nodeRole,
		NodeReadyStatus:        nodeReadyStatus,
		ClusterServerVersion:   clusterServerVersion,
		K8sAPIServerCertExpiry: k8sAPIServerCertExpiry,
		NewK8sClient:           newKubernetesClient,
	}
}

func runClusterInfo(cfg runtimeConfig) error {
	return clusterinfo.Run(cfg, buildClusterInfoDeps())
}

// detectInstalledAddons is used by diagram.go for text-based detection.
func detectInstalledAddons(helmReleaseList, namespaceList string) []string {
	return clusterinfo.DetectInstalledAddons(helmReleaseList, namespaceList, buildClusterInfoDeps())
}

// humanSize delegates to the internal package (used by health.go / health_ui.go).
func humanSize(bytes int64) string { return clusterinfo.HumanSize(bytes) }

// parseHelmReleaseNameFromSecret delegates to the internal package.
// Used by addon.go and gitops_deps.go.
func parseHelmReleaseNameFromSecret(secretName string) string {
	return clusterinfo.ParseHelmReleaseNameFromSecret(secretName)
}
