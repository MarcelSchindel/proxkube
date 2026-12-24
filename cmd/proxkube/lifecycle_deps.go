package main

// lifecycle_deps.go — wires main-package helpers into the lifecycle.Deps
// struct consumed by internal/addon/lifecycle entry points.

import (
	lc "github.com/MarcelSchindel/proxkube/internal/addon/lifecycle"
)

func buildLifecycleDeps() *lc.Deps {
	return &lc.Deps{
		BlockIfGitopsEnforced:  blockIfGitopsEnforced,
		MaybeGitopsOnboard:     maybeGitopsOnboard,
		AddonPreInstall:        addonPreInstall,
		AddonPostInstall:       addonPostInstall,
		ApplyPodSecurityLabels: applyPodSecurityLabels,
		ApplyNetworkPolicies:   applyNetworkPolicies,
		RunManifestOnlyAddon:   installManifestOnlyAddon,
		FetchAddonStatus:       fetchAddonStatus,
		PickLatestChartVersion: pickLatestChartVersion,
		FetchOCIChartTags:      fetchOCIChartTags,
	}
}
