// Package lifecycle contains the install, remove, and status logic for addons.
// All dependencies on cmd-level state are injected via the Deps struct; the
// package itself has no import from cmd/proxkube.
package lifecycle

import (
	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
)

// Deps holds every cmd-level function that lifecycle logic needs but that
// cannot be imported directly (to avoid import cycles). Wire with
// buildLifecycleDeps() in cmd/proxkube.
type Deps struct {
	// BlockIfGitopsEnforced returns an error when GitOps enforcement prevents
	// the given action on the given addon.
	BlockIfGitopsEnforced func(cfg core.Config, action, addonName string) error

	// MaybeGitopsOnboard attempts to onboard the addon into the GitOps repo.
	MaybeGitopsOnboard func(cfg core.Config, addonName string)

	// AddonPreInstall runs pre-install hooks before the Helm chart is deployed.
	AddonPreInstall func(cfg core.Config, addonName string) error

	// AddonPostInstall runs post-install hooks after the Helm chart is deployed.
	AddonPostInstall func(cfg core.Config, addonName string) error

	// ApplyPodSecurityLabels patches namespace pod-security labels for an addon.
	ApplyPodSecurityLabels func(cfg core.Config, ns, addonName string)

	// ApplyNetworkPolicies installs the default-deny NetworkPolicy baseline.
	ApplyNetworkPolicies func(cfg core.Config, ns, addonName string)

	// RunManifestOnlyAddon installs an addon that has no Helm chart.
	// Returns (true, err) if handled, (false, nil) if not a manifest-only addon.
	RunManifestOnlyAddon func(cfg core.Config, addonName string) (bool, error)

	// MobileCleanup removes the cluster roles and the Proxmox user of the mobile addon.
	MobileCleanup func(cfg core.Config)

	// HubbleUIRemove switches Hubble off in Cilium and removes its address.
	HubbleUIRemove func(cfg core.Config) error

	// FetchAddonStatus returns the current install status of all addons.
	FetchAddonStatus func(cfg core.Config) ([]addon.Row, error)

	// PickLatestChartVersion selects the newest semver from a list of version
	// strings, preferring stable releases unless installed is a pre-release.
	PickLatestChartVersion func(versions []string, installed string) string

	// FetchOCIChartTags returns the list of tags for an OCI chart reference.
	FetchOCIChartTags func(ociRef string) ([]string, error)
}
