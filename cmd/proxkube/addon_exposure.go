package main

// addon_exposure.go — per-addon exposure mode resolution.
//
// Addons that serve a web UI (grafana, longhorn, headlamp, ...) can be exposed
// two ways:
//
//   public  — ingressClassName=traefik, reachable from the public internet
//             (behind cert-manager TLS + external-dns DNS record)
//   tailnet — ingressClassName=traefik-internal, reachable only over Tailscale
//             (same custom domain + cert, but LoadBalancer binds to tailnet IP)
//
// The Gateway-Tailnet design keeps `<addon>.<CLOUDFLARE_DOMAIN>` URLs in both
// modes — only the resolving IP differs (public A-record vs. tailnet CNAME).

import (
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/addon"
)

// addonExposure is an alias for addon.ExposureMode.
type addonExposure = addon.ExposureMode

const (
	exposurePublic  addonExposure = addon.ExposurePublic
	exposureTailnet addonExposure = addon.ExposureTailnet

	ingressClassPublic  = addon.IngressClassPublic
	ingressClassTailnet = addon.IngressClassTailnet
)

// resolveAddonExposure decides how a given addon should be reachable.
//
// Priority (highest first):
//  1. Per-addon override: ADDON_<X>_EXPOSURE=public|tailnet
//  2. Cluster default:    ADDONS_DEFAULT_EXPOSURE
//  3. Hard-coded default: public
//
// If tailnet is requested but the Tailscale operator addon is disabled, we
// fall back to public and surface a warning via preflightExposure().
func resolveAddonExposure(cfg runtimeConfig, addon string) addonExposure {
	mode := string(exposurePublic)
	if cfg.AddonsDefaultExposure != "" {
		mode = cfg.AddonsDefaultExposure
	}
	if key := addonEnvKey(addon); key != "" {
		if v := strings.TrimSpace(envString(cfg, key+"_EXPOSURE")); v != "" {
			mode = v
		}
	}
	switch strings.ToLower(mode) {
	case "tailnet", "tailscale", "private":
		return exposureTailnet
	default:
		return exposurePublic
	}
}

// ingressClassForExposure maps an exposure mode to a Kubernetes IngressClass
// name. Both classes resolve to the same Traefik Deployment — only the
// front-door LoadBalancer Service differs.
func ingressClassForExposure(mode addonExposure) string {
	if mode == exposureTailnet {
		return ingressClassTailnet
	}
	return ingressClassPublic
}

// addonIngressClass is the one-liner most call sites need.
func addonIngressClass(cfg runtimeConfig, addon string) string {
	return ingressClassForExposure(resolveAddonExposure(cfg, addon))
}

// anyAddonUsesTailnet reports whether at least one addon in the current env
// set requests tailnet exposure. Used by the installer/CLI to decide whether
// to deploy the Traefik-internal LoadBalancer + IngressClass at all.
func anyAddonUsesTailnet(cfg runtimeConfig) bool {
	if strings.EqualFold(strings.TrimSpace(cfg.AddonsDefaultExposure), "tailnet") {
		return true
	}
	for _, name := range homelabStack {
		if resolveAddonExposure(cfg, name) == exposureTailnet {
			return true
		}
	}
	return false
}
