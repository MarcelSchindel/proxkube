package main

// addon_post_install_security.go — thin shim; all logic lives in internal/addon/postinstall.

import (
	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
)

func authentikPostInstall(cfg runtimeConfig) error {
	return pi.AuthentikPostInstall(buildPostInstallDeps(), cfg)
}

func authentikForwardAuthAnnotation(cfg runtimeConfig) string {
	return pi.AuthentikForwardAuthAnnotation(cfg)
}

func vaultPostInstall(cfg runtimeConfig) error {
	return pi.VaultPostInstall(buildPostInstallDeps(), cfg)
}

func vaultwardenPostInstall(cfg runtimeConfig) error {
	return pi.VaultwardenPostInstall(buildPostInstallDeps(), cfg)
}
