package main

import "github.com/MarcelSchindel/proxkube/internal/addon"

// ── type alias ────────────────────────────────────────────────────────────────

// addonDef is an alias for addon.Def.  All existing callers in cmd/proxkube
// continue to compile without changes.
type addonDef = addon.Def

// ── registry shims ────────────────────────────────────────────────────────────

// addonRegistry delegates to the canonical registry in internal/addon.
// The slice is a direct reference so init() hook-wiring below mutates the
// shared slice (addon.Registry), which is exactly what callers expect.
var addonRegistry = addon.Registry

// addonNames, homelabStack, exposableAddons, gitopsBootstrapAddons and
// gitopsManifestOnlyAddons are all derived from the canonical registry.
var (
	addonNames               = addon.Names
	homelabStack             = addon.HomelabStack
	exposableAddons          = addon.ExposableAddons
	gitopsBootstrapAddons    = addon.GitOpsBootstrapAddons
	gitopsManifestOnlyAddons = addon.GitOpsManifestOnlyAddons
)

// ── lookup helpers ────────────────────────────────────────────────────────────

func addonByName(name string) *addonDef {
	return addon.ByName(name)
}

// ── hook wiring ───────────────────────────────────────────────────────────────

// init wires the hook function pointers into the registry after all package-level
// vars are initialized. This avoids Go's init-cycle detection, which traces
// function references in composite literals even when the functions are never
// called at init time.
func init() {
	hooks := map[string]struct {
		pre        func(runtimeConfig) error
		post       func(runtimeConfig) error
		valuesYAML func(runtimeConfig) string
		extraArgs  func(runtimeConfig) []string
	}{
		"metrics-server": {valuesYAML: metricsServerValuesYAML},
		"metallb":        {post: metallbPostInstall},
		"cert-manager": {
			post:      certManagerPostInstall,
			extraArgs: func(cfg runtimeConfig) []string { return certManagerSetArgs() },
		},
		"longhorn": {
			post:      longhornPostInstall,
			extraArgs: longhornSetArgs,
		},
		"traefik": {
			post:       traefikPostInstall,
			valuesYAML: traefikValuesYAML,
		},
		"external-dns": {
			pre:       ensureCloudflareSecret,
			post:      externalDNSPostInstall,
			extraArgs: externalDNSSetArgs,
		},
		"tailscale": {
			post:      tailscalePostInstall,
			extraArgs: tailscaleExtraArgs,
		},
		"hubble-ui": {post: runHubbleUIInstall},
		"gitea": {
			post:       giteaPostInstall,
			valuesYAML: giteaValuesYAML,
		},
		"argocd": {post: argocdPostInstall, valuesYAML: argocdValuesYAML},
		"woodpecker": {
			pre:        woodpeckerPreInstall,
			post:       woodpeckerPostInstall,
			valuesYAML: woodpeckerValuesYAML,
		},
		"renovate": {post: renovatePostInstall},
		"authentik": {
			post:      authentikPostInstall,
			extraArgs: authentikSetArgs,
		},
		"vault": {
			post:      vaultPostInstall,
			extraArgs: vaultSetArgs,
		},
		"external-secrets": {post: externalSecretsPostInstall},
		"monitoring": {
			pre:        monitoringPreInstall,
			post:       monitoringPostInstall,
			valuesYAML: monitoringValuesYAML,
		},
		"harbor": {
			extraArgs:  harborSetArgs,
			post:       harborPostInstall,
			valuesYAML: harborValuesYAML,
		},
		"vaultwarden": {post: vaultwardenPostInstall},
		"uptime-kuma": {post: uptimeKumaPostInstall},
		"headlamp": {
			pre:        headlampPreInstall,
			post:       headlampPostInstall,
			valuesYAML: headlampValuesYAML,
		},
		"homepage": {
			pre:        homepagePreInstall,
			post:       homepagePostInstall,
			valuesYAML: homepageValuesYAML,
		},
		"falco": {
			post:       falcoPostInstall,
			valuesYAML: falcoValuesYAML,
		},
		"velero":  {pre: veleroPreInstall, post: veleroPostInstall, valuesYAML: veleroValuesYAML},
		"kyverno": {post: kyvernoPostInstall},
		"loki":    {valuesYAML: lokiValuesYAML},
	}

	for i := range addonRegistry {
		if h, ok := hooks[addonRegistry[i].Name]; ok {
			addonRegistry[i].PreInstall = h.pre
			addonRegistry[i].PostInstall = h.post
			addonRegistry[i].ValuesYAML = h.valuesYAML
			addonRegistry[i].ExtraArgs = h.extraArgs
		}
	}
}

// tailscaleExtraArgs builds the --set flags for the tailscale operator chart.
func tailscaleExtraArgs(cfg runtimeConfig) []string {
	id := envString(cfg, "TAILSCALE_OAUTH_CLIENT_ID")
	secret := envString(cfg, "TAILSCALE_OAUTH_CLIENT_SECRET")
	if id == "" || secret == "" {
		return nil
	}
	return []string{
		"--set", "oauth.clientId=" + id,
		"--set", "oauth.clientSecret=" + secret,
	}
}
