package main

import (
	"fmt"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
)

// ─── dependency type aliases ──────────────────────────────────────────────────

const (
	depHard = addon.Hard // blocks install — must be resolved first
	depWarn = addon.Warn // shows warning — user can continue anyway
)

// addonDep is an alias for addon.Dep.
type addonDep = addon.Dep

// depViolation is an alias for addon.Violation.
type depViolation = addon.Violation

// addonDeps returns the dependency list for an addon.
// Hard deps (depHard) block install; soft deps (depWarn) show a yellow warning
// but the user can proceed anyway.
func addonDeps(name string, cfg runtimeConfig) []addonDep {
	const (
		needsStorage = "persistent storage for data (PVCs)"
		needsIngress = "ingress / TLS termination"
		needsLB      = "LoadBalancer IP assignment"
	)
	isHetzner := strings.EqualFold(strings.TrimSpace(cfg.EnvString("DEPLOY_TARGET")), "hetzner")
	switch name {
	// ── traefik ────────────────────────────────────────────────────────────
	case "traefik":
		if isHetzner {
			return nil // Hetzner uses NodePort via public IP — MetalLB not needed
		}
		return []addonDep{
			{Addon: "metallb", Reason: needsLB + " (NodePort fallback available)", Severity: depWarn},
		}

	// ── cert-manager ───────────────────────────────────────────────────────
	case "cert-manager":
		return []addonDep{
			{Addon: "traefik", Reason: needsIngress + " for HTTP01 ACME challenge", Severity: depWarn},
		}

	// ── external-dns ───────────────────────────────────────────────────────
	case "external-dns":
		return []addonDep{
			{EnvKey: "CLOUDFLARE_API_TOKEN", Reason: "Cloudflare DNS provider credentials", Severity: depHard},
			{EnvKey: "CLOUDFLARE_DOMAIN", Reason: "domain filter for DNS entries", Severity: depHard},
			{Addon: "traefik", Reason: needsIngress + " to discover IngressRoutes", Severity: depWarn},
		}

	// ── argocd ─────────────────────────────────────────────────────────────
	case "argocd":
		return []addonDep{
			{Addon: "traefik", Reason: needsIngress + " to expose the ArgoCD UI", Severity: depWarn},
		}

	// ── longhorn ───────────────────────────────────────────────────────────
	// Longhorn itself has no addon deps — open-iscsi is installed during cluster setup.
	case "longhorn":
		return nil

	// ── headlamp ───────────────────────────────────────────────────────────
	case "headlamp":
		return []addonDep{
			{Addon: "traefik", Reason: needsIngress + " to expose the Headlamp UI", Severity: depWarn},
		}

	// ── monitoring ─────────────────────────────────────────────────────────
	case "monitoring":
		return []addonDep{
			{Addon: "traefik", Reason: needsIngress + " to expose Grafana", Severity: depWarn},
			{Addon: "longhorn", Reason: needsStorage + " for Prometheus retention", Severity: depWarn},
		}

	// ── authentik ──────────────────────────────────────────────────────────
	case "authentik":
		return []addonDep{
			{Addon: "longhorn", Reason: needsStorage + " for PostgreSQL + Redis (data loss on pod restart without PVCs)", Severity: depWarn},
			{Addon: "traefik", Reason: needsIngress + " to expose the Authentik UI and forward-auth endpoint", Severity: depWarn},
		}

	// ── velero ─────────────────────────────────────────────────────────────
	case "velero":
		return []addonDep{
			// At least one backend must be configured.
			{EnvKey: "VELERO_S3_ACCESS_KEY", Reason: "S3-compatible backup target (or set VELERO_BACKEND=pbs for Proxmox Backup Server)", Severity: depHard},
		}

	// ── tailscale ──────────────────────────────────────────────────────────
	case "tailscale":
		return []addonDep{
			{EnvKey: "TAILSCALE_OAUTH_CLIENT_ID", Reason: "Tailscale OAuth2 client ID", Severity: depHard},
			{EnvKey: "TAILSCALE_OAUTH_CLIENT_SECRET", Reason: "Tailscale OAuth2 client secret", Severity: depHard},
		}

	// ── kyverno ────────────────────────────────────────────────────────────
	case "kyverno":
		return nil

	// ── harbor ─────────────────────────────────────────────────────────────
	case "harbor":
		return []addonDep{
			{Addon: "longhorn", Reason: needsStorage + " for registry, database and Redis (multiple PVCs)", Severity: depWarn},
			{Addon: "traefik", Reason: needsIngress + " to expose the Harbor UI and push/pull endpoint", Severity: depWarn},
		}

	// ── vault ──────────────────────────────────────────────────────────────
	case "vault":
		return []addonDep{
			{Addon: "longhorn", Reason: needsStorage + " for Raft data — data is lost on pod restart without a PVC", Severity: depWarn},
			{Addon: "traefik", Reason: needsIngress + " to expose the Vault UI", Severity: depWarn},
		}

	// ── external-secrets ───────────────────────────────────────────────────
	case "external-secrets":
		return nil

	// ── gitea ──────────────────────────────────────────────────────────────
	case "gitea":
		return []addonDep{
			{Addon: "longhorn", Reason: needsStorage + " for repository data, PostgreSQL and Valkey — data is lost on pod restart without PVCs", Severity: depWarn},
			{Addon: "traefik", Reason: needsIngress + " to expose the Gitea UI and Git-over-HTTPS", Severity: depWarn},
		}

	// ── woodpecker ─────────────────────────────────────────────────────────
	case "woodpecker":
		return []addonDep{
			{Addon: "gitea", Reason: "OAuth2 identity provider — Woodpecker authenticates only via Gitea", Severity: depHard},
			{EnvKey: "WOODPECKER_GITEA_CLIENT", Reason: "Gitea OAuth2 client ID (register app in Gitea → Settings → Applications → OAuth2 Apps)", Severity: depHard},
			{EnvKey: "WOODPECKER_GITEA_SECRET", Reason: "Gitea OAuth2 client secret", Severity: depHard},
			{Addon: "longhorn", Reason: needsStorage + " for build-history persistence", Severity: depWarn},
			{Addon: "traefik", Reason: needsIngress + " to expose the Woodpecker UI", Severity: depWarn},
		}

	// ── falco ──────────────────────────────────────────────────────────────
	case "falco":
		return nil

	// ── vaultwarden ────────────────────────────────────────────────────────
	case "vaultwarden":
		return []addonDep{
			{Addon: "longhorn", Reason: needsStorage + " for the password vault database — without it data is lost on pod restart", Severity: depWarn},
			{Addon: "traefik", Reason: needsIngress + " to expose Vaultwarden (HTTPS required by the Bitwarden clients)", Severity: depWarn},
		}

	// ── uptime-kuma ────────────────────────────────────────────────────────
	case "uptime-kuma":
		return []addonDep{
			{Addon: "longhorn", Reason: needsStorage + " for monitor configuration and history", Severity: depWarn},
			{Addon: "traefik", Reason: needsIngress + " to expose the status page", Severity: depWarn},
		}

	// ── mobile ─────────────────────────────────────────────────────────────
	case "mobile":
		if pi.MobileUsesDomain(cfg) {
			return []addonDep{
				{Addon: "traefik", Reason: needsIngress + " to publish the app on your domain", Severity: depHard},
				{Addon: "authentik", Reason: "Login in front of the app (MOBILE_ACCESS=domain)", Severity: depHard},
			}
		}
		return []addonDep{
			{Addon: "tailscale", Reason: "The app is only published inside your tailnet (or set MOBILE_ACCESS=domain)", Severity: depHard},
			{Addon: "metrics-server", Reason: "CPU and memory usage of the nodes", Severity: depWarn},
		}

	// ── metallb ────────────────────────────────────────────────────────────
	case "metallb":
		return []addonDep{
			{EnvKey: "METALLB_IP_RANGE", Reason: "IP address pool for LoadBalancer services (e.g. 192.168.1.200-192.168.1.220)", Severity: depHard},
		}
	}
	return nil
}

// ─── dependency checker ───────────────────────────────────────────────────────

// checkAddonDeps evaluates the dependency list for addon against the current
// cluster state and env config. Returns hard (blocking) and warn violations.
func checkAddonDeps(cfg runtimeConfig, addon string) (hard, warn []depViolation) {
	deps := addonDeps(addon, cfg)
	if len(deps) == 0 {
		return nil, nil
	}

	// Fetch installed addons once.
	installed := map[string]bool{}
	if rows, err := fetchAddonStatus(cfg); err == nil {
		for _, r := range rows {
			if r.Status == "installed" {
				installed[r.Name] = true
			}
		}
	}

	for _, d := range deps {
		if storageDepSatisfied(d, installed) {
			continue
		}
		missing, label := evaluateDepMissing(cfg, d, installed)
		if !missing {
			continue
		}
		v := depViolation{Label: label, Reason: d.Reason, Severity: d.Severity}
		if d.Severity == depHard {
			hard = append(hard, v)
		} else {
			warn = append(warn, v)
		}
	}
	return hard, warn
}

// evaluateDepMissing checks a single addonDep against the installed addon set
// and env config. Returns whether the dep is missing and a display label.
func evaluateDepMissing(cfg runtimeConfig, d addonDep, installed map[string]bool) (missing bool, label string) {
	switch {
	case d.Addon != "" && d.EnvKey != "":
		return evalCombinedDep(cfg, d, installed)
	case d.Addon != "":
		return !installed[d.Addon], "addon: " + d.Addon
	case d.EnvKey != "":
		return evalEnvDep(cfg, d)
	}
	return false, ""
}

// evalCombinedDep checks a dep that requires both an addon and an env key.
func evalCombinedDep(cfg runtimeConfig, d addonDep, installed map[string]bool) (missing bool, label string) {
	addonOK := installed[d.Addon]
	envOK := strings.TrimSpace(envString(cfg, d.EnvKey)) != ""
	missing = !addonOK || !envOK
	switch {
	case !addonOK && !envOK:
		label = "addon: " + d.Addon + "  +  env: " + d.EnvKey
	case !addonOK:
		label = "addon: " + d.Addon
	default:
		label = "env: " + d.EnvKey
	}
	return missing, label
}

// evalEnvDep checks a dep that requires only an env key. Includes the special
// case for velero where VELERO_BACKEND=pbs is an accepted alternative.
func evalEnvDep(cfg runtimeConfig, d addonDep) (missing bool, label string) {
	if d.EnvKey == "VELERO_S3_ACCESS_KEY" {
		label = "env: VELERO_S3_ACCESS_KEY + VELERO_S3_SECRET_KEY"
		if strings.TrimSpace(envString(cfg, "VELERO_BACKEND")) == "pbs" {
			return false, label
		}
		return strings.TrimSpace(envString(cfg, "VELERO_S3_ACCESS_KEY")) == "" || strings.TrimSpace(envString(cfg, "VELERO_S3_SECRET_KEY")) == "", label
	}
	missing = strings.TrimSpace(envString(cfg, d.EnvKey)) == ""
	return missing, "env: " + d.EnvKey
}

// storageDepSatisfied: a "longhorn for persistent storage" dependency is also
// met by the lightweight local-path StorageClass.
func storageDepSatisfied(d addonDep, installed map[string]bool) bool {
	return d.Addon == "longhorn" && d.EnvKey == "" && installed["local-path"]
}

// depsError formats hard dependency violations as an install error (nil when
// there are none). Soft ones are printed as warnings by the caller.
func depsError(addon string, hard []depViolation) error {
	if len(hard) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "addon '%s' is missing required dependencies:", addon)
	for _, v := range hard {
		fmt.Fprintf(&b, "\n  - %s — %s", v.Label, v.Reason)
	}
	return fmt.Errorf("%s", b.String())
}

// checkInstallDeps runs the same dependency check as the TUI before a CLI
// install: hard violations abort, soft ones are printed as warnings.
func checkInstallDeps(cfg runtimeConfig, addon string) error {
	hard, warn := checkAddonDeps(cfg, addon)
	for _, v := range warn {
		fmt.Printf("  ⚠ recommended: %s — %s\n", v.Label, v.Reason)
	}
	return depsError(addon, hard)
}

// addonNeed is one missing requirement in the output of 'addon check'.
type addonNeed struct {
	Label    string `json:"label"` // "addon: x", "env: Y" or both
	Reason   string `json:"reason"`
	Required bool   `json:"required"`
}

// runAddonCheck tells what an addon is missing without changing anything, so
// that the Desktop can say so before it takes a snapshot.
func runAddonCheck(cfg runtimeConfig, addon string, asJSON bool) error {
	hard, warn := checkAddonDeps(cfg, addon)
	needs := make([]addonNeed, 0, len(hard)+len(warn))
	for _, v := range append(hard, warn...) {
		needs = append(needs, addonNeed{Label: v.Label, Reason: v.Reason, Required: v.Severity == depHard})
	}
	if asJSON {
		return printJSON(needs)
	}
	if len(needs) == 0 {
		fmt.Printf("%s: nothing missing\n", addon)
	}
	for _, n := range needs {
		kind := "recommended"
		if n.Required {
			kind = "required"
		}
		fmt.Printf("  %-11s %s — %s\n", kind, n.Label, n.Reason)
	}
	return nil
}
