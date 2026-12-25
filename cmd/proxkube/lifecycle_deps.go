package main

// lifecycle_deps.go — wires main-package helpers into the lifecycle.Deps
// struct consumed by internal/addon/lifecycle entry points.

import (
	lc "github.com/MarcelSchindel/proxkube/internal/addon/lifecycle"
	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
	"github.com/MarcelSchindel/proxkube/internal/core"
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
		MobileCleanup:          func(cfg core.Config) { pi.MobileCleanup(buildPostInstallDeps(), cfg) },
		FetchAddonStatus:       fetchAddonStatus,
		PickLatestChartVersion: pickLatestChartVersion,
		FetchOCIChartTags:      fetchOCIChartTags,
	}
}
