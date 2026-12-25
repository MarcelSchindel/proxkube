package main

// addon_post_install_infra.go — thin shim; all logic lives in internal/addon/postinstall.

import (
	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
)

func traefikPostInstall(cfg runtimeConfig) error {
	return pi.TraefikPostInstall(buildPostInstallDeps(), cfg)
}

func metallbPostInstall(cfg runtimeConfig) error { return pi.MetallbPostInstall(cfg) }

func certManagerPostInstall(cfg runtimeConfig) error { return pi.CertManagerPostInstall(cfg) }

func falcoPostInstall(cfg runtimeConfig) error { return pi.FalcoPostInstall(cfg) }

func kyvernoPostInstall(cfg runtimeConfig) error { return pi.KyvernoPostInstall(cfg) }

func externalDNSPostInstall(cfg runtimeConfig) error {
	return pi.ExternalDNSPostInstall(buildPostInstallDeps(), cfg)
}

func externalSecretsPostInstall(cfg runtimeConfig) error { return pi.ExternalSecretsPostInstall(cfg) }

func longhornPostInstall(cfg runtimeConfig) error {
	return pi.LonghornPostInstall(buildPostInstallDeps(), cfg)
}

func veleroPreInstall(cfg runtimeConfig) error { return pi.VeleroPreInstall(cfg) }

func veleroPostInstall(cfg runtimeConfig) error { return pi.VeleroPostInstall(cfg) }

func veleroValuesYAML(cfg runtimeConfig) string { return pi.VeleroValuesYAML(cfg) }

func runHubbleUIInstall(cfg runtimeConfig) error {
	return pi.RunHubbleUIInstall(buildPostInstallDeps(), cfg)
}

func tailscalePostInstall(cfg runtimeConfig) error {
	return pi.TailscalePostInstall(buildPostInstallDeps(), cfg)
}
