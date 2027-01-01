package main

// addon_remove.go — thin shim; all logic lives in internal/addon/lifecycle.

import (
	"errors"
	"fmt"

	lc "github.com/MarcelSchindel/proxkube/internal/addon/lifecycle"
	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
)

// runAddonRemoveNoConfirm removes an addon without the interactive stdin prompt.
// Use from TUI contexts where confirmation is handled separately.
func runAddonRemoveNoConfirm(cfg runtimeConfig, addon string) error {
	return withoutMonitors(cfg, addon, func() error {
		if err := outOfGit(cfg, addon); err != nil {
			return err
		}
		return refreshed(cfg, addon, lc.RunAddonRemoveNoConfirm(buildLifecycleDeps(), cfg, addon))
	})
}

func runAddonRemove(cfg runtimeConfig, addon string, hasAddon bool) error {
	err := withoutMonitors(cfg, addon, func() error {
		return refreshed(cfg, addon, lc.RunAddonRemove(buildLifecycleDeps(), cfg, addon, hasAddon))
	})
	if errors.Is(err, lc.ErrAborted) {
		fmt.Println("Aborted.")
		return nil
	}
	return err
}

// refreshed takes the tile of a removed add-on off the start page.
func refreshed(cfg runtimeConfig, addon string, err error) error {
	if err == nil && addon != "homepage" {
		pi.HomepageRefresh(buildPostInstallDeps(), cfg)
	}
	return err
}

func needsDangerConfirm(addon string) bool {
	return lc.NeedsDangerConfirm(addon)
}

// withoutMonitors removes something and then its monitors in Uptime Kuma.
func withoutMonitors(cfg runtimeConfig, name string, remove func() error) error {
	if name == "uptime-kuma" || !uptimeKumaInstalled(cfg) {
		return remove()
	}
	deps := buildPostInstallDeps()
	monitors := pi.UptimeKumaMonitorsOf(deps, cfg, name)
	if err := remove(); err != nil {
		return err
	}
	if err := pi.UptimeKumaRemoveMonitors(deps, cfg, monitors); err != nil {
		fmt.Printf("  uptime-kuma: warn: the monitor of %s is still there, delete it in Uptime Kuma: %v\n", name, err)
	}
	return nil
}
