package main

// addon_post_install_helpers.go — thin shim; all logic lives in internal/addon/postinstall.

import (
	"time"

	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
)

func kubectlRun(cfg runtimeConfig, args ...string) (string, error) {
	return pi.KubectlRun(cfg, args...)
}

func kubectlRunTimeout(cfg runtimeConfig, timeout time.Duration, args ...string) (string, error) {
	return pi.KubectlRunTimeout(cfg, timeout, args...)
}

func kubectlArgs(cfg runtimeConfig, args ...string) []string { return pi.KubectlArgs(cfg, args...) }

func manifestApply(cfg runtimeConfig, name string, vars any) error {
	return pi.ManifestApply(cfg, name, vars)
}

func createOrUpdateSecret(cfg runtimeConfig, namespace, name string, stringData map[string]string) error {
	return pi.CreateOrUpdateSecret(cfg, namespace, name, stringData)
}

func ensureNamespace(cfg runtimeConfig, ns string) { pi.EnsureNamespace(cfg, ns) }

func podSecurityLabelsForAddon(addon string) map[string]string {
	return pi.PodSecurityLabelsForAddon(addon)
}

func applyPodSecurityLabels(cfg runtimeConfig, ns, addon string) {
	pi.ApplyPodSecurityLabels(cfg, ns, addon)
}

func applyNetworkPolicies(cfg runtimeConfig, ns, addon string) {
	pi.ApplyNetworkPolicies(buildPostInstallDeps(), cfg, ns, addon)
}

func tlsSection(cfg runtimeConfig, domain string) string {
	return pi.TLSSection(cfg, domain)
}

func issuerAnnotation(cfg runtimeConfig) string {
	return pi.IssuerAnnotation(cfg)
}

func externalDNSAnnotationFor(cfg runtimeConfig, fqdn, addon string) string {
	return pi.ExternalDNSAnnotationFor(buildPostInstallDeps(), cfg, fqdn, addon)
}

func addonPostInstall(cfg runtimeConfig, addon string) error {
	return pi.AddonPostInstall(buildPostInstallDeps(), cfg, addon)
}

func printAddonURL(cfg runtimeConfig, addon string) {
	pi.PrintAddonURL(buildPostInstallDeps(), cfg, addon)
}

func addonURL(cfg runtimeConfig, addon, domain string) string {
	return pi.AddonURL(cfg, addon, domain)
}

func approveKubeletCSRs(cfg runtimeConfig) (int, []string) { return pi.ApproveKubeletCSRs(cfg) }

func labelNamespaceIfExists(cfg runtimeConfig, ns, enforce string) {
	pi.LabelNamespaceIfExists(cfg, ns, enforce)
}
