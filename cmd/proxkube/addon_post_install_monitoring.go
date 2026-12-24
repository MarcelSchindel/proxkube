package main

// addon_post_install_monitoring.go — thin shim; all logic lives in internal/addon/postinstall.

import (
	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
)

func monitoringPostInstall(cfg runtimeConfig) error {
	return pi.MonitoringPostInstall(buildPostInstallDeps(), cfg)
}

func monitoringPreInstall(cfg runtimeConfig) error {
	return pi.MonitoringEnsureGrafanaOIDCPlaceholderSecret(cfg)
}
