package main

// addon_remove.go — thin shim; all logic lives in internal/addon/lifecycle.

import lc "github.com/MarcelSchindel/proxkube/internal/addon/lifecycle"

// runAddonRemoveNoConfirm removes an addon without the interactive stdin prompt.
// Use from TUI contexts where confirmation is handled separately.
func runAddonRemoveNoConfirm(cfg runtimeConfig, addon string) error {
	return lc.RunAddonRemoveNoConfirm(buildLifecycleDeps(), cfg, addon)
}

func runAddonRemove(cfg runtimeConfig, addon string, hasAddon bool) error {
	return lc.RunAddonRemove(buildLifecycleDeps(), cfg, addon, hasAddon)
}

func needsDangerConfirm(addon string) bool {
	return lc.NeedsDangerConfirm(addon)
}
