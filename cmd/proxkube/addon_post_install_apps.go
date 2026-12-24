package main

// addon_post_install_apps.go — thin shim; all logic lives in internal/addon/postinstall.

import (
	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
)

func headlampPostInstall(cfg runtimeConfig) error {
	return pi.HeadlampPostInstall(buildPostInstallDeps(), cfg)
}

func headlampPreInstall(cfg runtimeConfig) error {
	return pi.HeadlampEnsureOIDCPlaceholderSecret(cfg)
}

func harborPostInstall(cfg runtimeConfig) error {
	return pi.HarborPostInstall(buildPostInstallDeps(), cfg)
}

func uptimeKumaPostInstall(cfg runtimeConfig) error {
	return pi.UptimeKumaPostInstall(buildPostInstallDeps(), cfg)
}

func homepagePostInstall(cfg runtimeConfig) error {
	return pi.HomepagePostInstall(buildPostInstallDeps(), cfg)
}

func homepagePreInstall(cfg runtimeConfig) error {
	return pi.HomepageEnsureProxmoxPlaceholderSecret(cfg)
}
