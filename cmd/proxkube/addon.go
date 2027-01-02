package main

// addon.go — thin shim; all logic lives in internal/addon/lifecycle.

import (
	"github.com/MarcelSchindel/proxkube/internal/addon"
	lc "github.com/MarcelSchindel/proxkube/internal/addon/lifecycle"
)

// helmRepoURLs exposes the registry map to gitops_deps.go and gitops_setup_manifests.go.
var helmRepoURLs = addon.HelmRepoURLs

// addonRow is an alias for addon.Row.
type addonRow = addon.Row

// fetchAddonStatus returns the status of all known addons without printing anything.
func fetchAddonStatus(cfg runtimeConfig) ([]addonRow, error) {
	return lc.FetchAddonStatus(cfg)
}

// fetchLatestHelmVersions fetches the latest chart version for each installed helm addon.
func fetchLatestHelmVersions(rows []addonRow) map[string]string {
	return lc.FetchLatestHelmVersions(buildLifecycleDeps(), rows)
}

func runAddonList(cfg runtimeConfig, asJSON bool) error {
	return lc.RunAddonList(cfg, asJSON)
}

func addonHelmInfo(name string) (release, ns string, ok bool) {
	return lc.AddonHelmInfo(name)
}

func addonNameValid(name string) bool { return lc.AddonNameValid(name) }

func chartRefForAddon(name string) string { return lc.ChartRefForAddon(name) }

func addonNamespace(name string) string {
	if d := addonByName(name); d != nil {
		return d.Namespace
	}
	return ""
}

func addonEnvKey(name string) string {
	if d := addonByName(name); d != nil {
		return d.EnvKey
	}
	return ""
}

// addonInstallType says how an installed add-on got into the cluster.
func addonInstallType(row addonRow) string {
	switch {
	case row.Status != "installed":
		return ""
	case row.Chart != "" && row.Chart != "(manifest)":
		return "helm"
	}
	return "manifest"
}
