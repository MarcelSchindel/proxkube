// Package addon contains the type definitions and registry for all addons
// known to proxkube. It has no dependencies on cmd/proxkube unexported helpers;
// hook functions (PreInstall, PostInstall, ValuesYAML, ExtraArgs) are wired by
// the main package via init() to avoid import cycles.
package addon

import "github.com/MarcelSchindel/proxkube/internal/core"

// Severity classifies how blocking a dependency violation is.
type Severity int

const (
	// Hard blocks installation — the dependency must be resolved first.
	Hard Severity = iota
	// Warn shows a warning but the user can proceed anyway.
	Warn
)

// Def is the single source of truth for every property of an addon.
// Adding a new addon requires editing only the registry in registry.go.
type Def struct {
	Name         string
	EnvKey       string
	InstallOrder int // 0 = not in homelabStack

	// Helm (empty = non-Helm addon)
	HelmRelease      string
	HelmNamespace    string
	HelmChart        string
	ManifestFallback bool

	// Primary runtime namespace
	Namespace string

	// Pod security: "privileged" | "baseline" | "baseline-only"
	PodSecurity string

	// Web UI
	DomainPrefix      string // "grafana" → "grafana.{domain}", "" = no URL
	DomainEnvOverride string // env key for custom domain override, e.g. "GITEA_DOMAIN"

	// Cluster-internal service URL for uptime-kuma [int] monitors
	InternURL string

	// Uptime Kuma accepted HTTP status codes (empty = "200-299")
	AcceptedExt string
	AcceptedInt string

	// Health TUI
	HealthLabel    string // display label; defaults to Name if empty
	HealthCategory string // "Infrastructure"|"Storage"|"Security"|"Observability"|"GitOps & Dev"|"Apps"
	ForwardAuth    bool   // protected by Authentik — show "FwdAuth" instead of probing
	IsCronJob      bool   // backed by a CronJob — healthy when CronJob exists, even with 0 running pods

	// Behaviour
	Exposable        bool
	DangerRemove     bool
	DeleteNSOnRemove bool

	// GitOps
	GitOpsBootstrap    bool
	GitOpsManifestOnly bool

	// Hooks — wired by the main package in init() to avoid import cycles.
	// The hook functions live in cmd/proxkube and reference many unexported helpers.
	PreInstall  func(cfg core.Config) error
	PostInstall func(cfg core.Config) error
	ValuesYAML  func(cfg core.Config) string
	ExtraArgs   func(cfg core.Config) []string
}

// Row is the status of one addon as seen from the cluster.
type Row struct {
	Name             string `json:"name"`
	Status           string `json:"status"`
	Chart            string `json:"chart,omitempty"`
	Namespace        string `json:"namespace,omitempty"`
	InstalledVersion string `json:"installed_version,omitempty"`
	LatestVersion    string `json:"latest_version,omitempty"`
}

// Dep describes a single dependency for an addon.
// Either Addon or EnvKey must be set (or both).
type Dep struct {
	Addon    string   // required addon (checked via fetchAddonStatus)
	EnvKey   string   // required env-var key (checked non-empty in cfg.RawEnv)
	Reason   string   // short human-readable reason shown in TUI
	Severity Severity // Hard or Warn
}

// Violation is a single unmet dependency.
type Violation struct {
	Label    string   // display label ("addon: longhorn" or "env: CF_API_TOKEN")
	Reason   string   // why it is needed
	Severity Severity // Hard or Warn
}

// ExposureMode indicates how an addon should be reachable from outside the cluster.
type ExposureMode string

const (
	// ExposurePublic means the addon is reachable from the public internet via Traefik.
	ExposurePublic ExposureMode = "public"
	// ExposureTailnet means the addon is reachable only over Tailscale.
	ExposureTailnet ExposureMode = "tailnet"

	// IngressClassPublic is the Traefik IngressClass name for public exposure.
	IngressClassPublic = "traefik"
	// IngressClassTailnet is the Traefik IngressClass name for tailnet exposure.
	IngressClassTailnet = "traefik-internal"
)
