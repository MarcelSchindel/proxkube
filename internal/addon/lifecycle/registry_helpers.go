package lifecycle

import (
	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
)

// AddonNameValid reports whether name is in the addon registry.
func AddonNameValid(name string) bool {
	for _, a := range addonpkg.Names {
		if a == name {
			return true
		}
	}
	return false
}

// ChartRefForAddon returns the Helm chart reference for an addon, or "".
func ChartRefForAddon(name string) string {
	if d := addonpkg.ByName(name); d != nil {
		return d.HelmChart
	}
	return ""
}

// AddonHelmInfo returns (release, namespace, true) if the addon uses Helm.
func AddonHelmInfo(name string) (release, ns string, ok bool) {
	if d := addonpkg.ByName(name); d != nil && d.HelmRelease != "" {
		return d.HelmRelease, d.HelmNamespace, true
	}
	return "", "", false
}

func addonByName(name string) *addonpkg.Def {
	return addonpkg.ByName(name)
}

func addonNamespace(name string) string {
	if d := addonpkg.ByName(name); d != nil {
		return d.Namespace
	}
	return ""
}

func manifestFallbackForHelmMissing(name string) bool {
	if d := addonpkg.ByName(name); d != nil {
		return d.ManifestFallback
	}
	return false
}

func addonServiceInfo(name string) (svcName, ns string, ok bool) {
	if name == "hubble-ui" {
		return "hubble-ui", "kube-system", true
	}
	return "", "", false
}
