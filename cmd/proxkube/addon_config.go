package main

// addon_config.go — thin shim; all logic lives in internal/addon/postinstall.

import (
	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
)

func argocdValuesYAML(cfg runtimeConfig) string {
	return pi.ArgocdValuesYAML(cfg)
}

func headlampValuesYAML(cfg runtimeConfig) string {
	return pi.HeadlampValuesYAML(cfg)
}

func homepageValuesYAML(cfg runtimeConfig) string {
	return pi.HomepageValuesYAML(buildPostInstallDeps(), cfg)
}

func harborValuesYAML(cfg runtimeConfig) string {
	return pi.HarborValuesYAML(buildPostInstallDeps(), cfg)
}

func metricsServerValuesYAML(cfg runtimeConfig) string {
	return pi.MetricsServerValuesYAML(cfg)
}

func falcoResponseMode(cfg runtimeConfig) string { return pi.FalcoResponseMode(cfg) }

func falcoValuesYAML(cfg runtimeConfig) string { return pi.FalcoValuesYAML(cfg) }

func clusterDomain(cfg runtimeConfig) string { return pi.ClusterDomain(cfg) }

func isAddonInstalled(cfg runtimeConfig, name string) bool {
	return pi.IsAddonInstalled(buildPostInstallDeps(), cfg, name)
}

func storageClassForAddon(cfg runtimeConfig, envKey string) string {
	return pi.StorageClassForAddon(buildPostInstallDeps(), cfg, envKey)
}

func traefikValuesYAML(cfg runtimeConfig) string {
	return pi.TraefikValuesYAML(buildPostInstallDeps(), cfg)
}

func monitoringValuesYAML(cfg runtimeConfig) string { return pi.MonitoringValuesYAML(cfg) }

func giteaValuesYAML(cfg runtimeConfig) string {
	return pi.GiteaValuesYAML(buildPostInstallDeps(), cfg)
}

func woodpeckerValuesYAML(cfg runtimeConfig) string {
	return pi.WoodpeckerValuesYAML(buildPostInstallDeps(), cfg)
}

func certManagerSetArgs() []string { return pi.CertManagerSetArgs() }

func longhornSetArgs(cfg runtimeConfig) []string { return pi.LonghornSetArgs(cfg) }

func externalDNSSetArgs(cfg runtimeConfig) []string { return pi.ExternalDNSSetArgs(cfg) }

func harborSetArgs(cfg runtimeConfig) []string {
	return pi.HarborSetArgs(buildPostInstallDeps(), cfg)
}

func vaultSetArgs(cfg runtimeConfig) []string {
	return pi.VaultSetArgs(buildPostInstallDeps(), cfg)
}

func authentikSetArgs(cfg runtimeConfig) []string {
	return pi.AuthentikSetArgs(buildPostInstallDeps(), cfg)
}

func lokiValuesYAML(cfg runtimeConfig) string {
	return pi.LokiValuesYAML(buildPostInstallDeps(), cfg)
}
