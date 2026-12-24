package main

import (
	podspkg "github.com/MarcelSchindel/proxkube/internal/cluster/pods"
)

// ── type aliases ──────────────────────────────────────────────────────────────

// podHealthData is the complete result of a pod-health gather.
type podHealthData = podspkg.HealthData

// nodeMaintenanceInfo describes one cluster node for maintenance operations.
type nodeMaintenanceInfo = podspkg.NodeMaintenanceInfo

// ── shims ─────────────────────────────────────────────────────────────────────

func buildPodsDeps() *podspkg.Deps {
	return &podspkg.Deps{
		NewK8sClient:      newKubernetesClient,
		KubectlRunTimeout: kubectlRunTimeout,
	}
}

func gatherPodHealth(cfg runtimeConfig) (podHealthData, error) {
	return podspkg.GatherPodHealth(cfg, buildPodsDeps())
}

func describePod(cfg runtimeConfig, namespace, name string) ([]string, error) {
	return podspkg.DescribePod(cfg, buildPodsDeps(), namespace, name)
}

func restartPod(cfg runtimeConfig, namespace, name string) error {
	return podspkg.RestartPod(cfg, buildPodsDeps(), namespace, name)
}

func allNodeInfos(cfg runtimeConfig) ([]nodeMaintenanceInfo, error) {
	return podspkg.AllNodeInfos(cfg, buildPodsDeps())
}
