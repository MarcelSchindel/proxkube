package addon

import "sort"

// Registry is the canonical list of all addons known to proxkube.
// Every static property is defined once here; hook fields (PreInstall,
// PostInstall, ValuesYAML, ExtraArgs) are intentionally left nil and must be
// wired by the caller (cmd/proxkube init()) to avoid Go init-cycle detection,
// which traces function references in composite literals even when the
// functions are never called at init time.
var Registry = []Def{
	{
		Name: "metrics-server", EnvKey: "ADDON_METRICS_SERVER", InstallOrder: 1,
		HelmRelease: "metrics-server", HelmNamespace: "kube-system", HelmChart: "metrics-server/metrics-server",
		Namespace:      "kube-system",
		PodSecurity:    "privileged",
		HealthLabel:    "Metrics Server",
		HealthCategory: "Infrastructure",
	},
	{
		Name: "metallb", EnvKey: "ADDON_METALLB", InstallOrder: 2,
		HelmRelease: "metallb", HelmNamespace: "metallb-system", HelmChart: "metallb/metallb",
		Namespace:        "metallb-system",
		PodSecurity:      "privileged",
		HealthLabel:      "MetalLB",
		HealthCategory:   "Infrastructure",
		DeleteNSOnRemove: true,
		GitOpsBootstrap:  true,
	},
	{
		Name: "cert-manager", EnvKey: "ADDON_CERT_MANAGER", InstallOrder: 3,
		HelmRelease: "cert-manager", HelmNamespace: "cert-manager", HelmChart: "jetstack/cert-manager",
		Namespace:        "cert-manager",
		PodSecurity:      "baseline",
		HealthLabel:      "Cert-Manager",
		HealthCategory:   "Infrastructure",
		DeleteNSOnRemove: true,
		GitOpsBootstrap:  true,
	},
	{
		Name: "longhorn", EnvKey: "ADDON_LONGHORN", InstallOrder: 4,
		HelmRelease: "longhorn", HelmNamespace: "longhorn-system", HelmChart: "longhorn/longhorn",
		Namespace:        "longhorn-system",
		PodSecurity:      "privileged",
		DomainPrefix:     "longhorn",
		InternURL:        "http://longhorn-frontend.longhorn-system.svc.cluster.local:80",
		AcceptedExt:      "200-399",
		AcceptedInt:      "200-399",
		HealthLabel:      "Longhorn",
		HealthCategory:   "Storage",
		Exposable:        true,
		DangerRemove:     true,
		DeleteNSOnRemove: true,
	},
	{
		Name: "traefik", EnvKey: "ADDON_TRAEFIK", InstallOrder: 5,
		HelmRelease: "traefik", HelmNamespace: "traefik", HelmChart: "traefik/traefik",
		Namespace:        "traefik",
		PodSecurity:      "baseline",
		DomainPrefix:     "traefik",
		InternURL:        "http://traefik.traefik.svc.cluster.local:80",
		AcceptedExt:      "200-401",
		AcceptedInt:      "200-404",
		HealthLabel:      "Traefik",
		HealthCategory:   "Infrastructure",
		Exposable:        true,
		DeleteNSOnRemove: true,
		GitOpsBootstrap:  true,
	},
	{
		Name: "external-dns", EnvKey: "ADDON_EXTERNAL_DNS", InstallOrder: 6,
		HelmRelease: "external-dns", HelmNamespace: "kube-system", HelmChart: "external-dns/external-dns",
		Namespace:       "kube-system",
		PodSecurity:     "privileged",
		HealthLabel:     "External-DNS",
		HealthCategory:  "Infrastructure",
		GitOpsBootstrap: true,
	},
	{
		Name: "tailscale", EnvKey: "ADDON_TAILSCALE", InstallOrder: 7,
		HelmRelease: "tailscale-operator", HelmNamespace: "tailscale", HelmChart: "tailscale/tailscale-operator",
		Namespace:        "tailscale",
		PodSecurity:      "privileged",
		HealthLabel:      "Tailscale",
		HealthCategory:   "Infrastructure",
		DeleteNSOnRemove: true,
	},
	{
		Name: "hubble-ui", EnvKey: "ADDON_HUBBLE_UI", InstallOrder: 8,
		// No Helm chart — manifest-only
		Namespace:          "kube-system",
		PodSecurity:        "privileged",
		DomainPrefix:       "hubble",
		InternURL:          "http://hubble-ui.kube-system.svc.cluster.local:80",
		AcceptedExt:        "200-399",
		AcceptedInt:        "200-399",
		HealthLabel:        "Hubble UI",
		HealthCategory:     "Observability",
		ForwardAuth:        true,
		Exposable:          true,
		GitOpsManifestOnly: true,
	},
	{
		Name: "gitea", EnvKey: "ADDON_GITEA", InstallOrder: 9,
		HelmRelease: "gitea", HelmNamespace: "gitea", HelmChart: "gitea-charts/gitea",
		Namespace: "gitea",
		// "baseline-only" suppresses warn/audit at restricted level — Gitea's
		// upstream chart ships init containers without runAsNonRoot etc., and
		// the warning is not actionable from our side.
		PodSecurity:       "baseline-only",
		DomainPrefix:      "git",
		DomainEnvOverride: "GITEA_DOMAIN",
		InternURL:         "http://gitea-http.gitea.svc.cluster.local:3000",
		HealthLabel:       "Gitea",
		HealthCategory:    "GitOps & Dev",
		Exposable:         true,
		DangerRemove:      true,
		DeleteNSOnRemove:  true,
		GitOpsBootstrap:   true,
	},
	{
		Name: "argocd", EnvKey: "ADDON_ARGOCD", InstallOrder: 10,
		HelmRelease: "argocd", HelmNamespace: "argocd", HelmChart: "argo/argo-cd",
		ManifestFallback: true,
		Namespace:        "argocd",
		PodSecurity:      "baseline",
		DomainPrefix:     "argocd",
		InternURL:        "http://argocd-server.argocd.svc.cluster.local:80",
		HealthLabel:      "ArgoCD",
		HealthCategory:   "GitOps & Dev",
		Exposable:        true,
		DeleteNSOnRemove: true,
		GitOpsBootstrap:  true,
	},
	{
		Name: "flux", EnvKey: "ADDON_FLUX", InstallOrder: 11,
		Namespace:        "flux-system",
		PodSecurity:      "baseline",
		HealthLabel:      "Flux",
		HealthCategory:   "GitOps & Dev",
		DeleteNSOnRemove: true,
	},
	{
		Name: "woodpecker", EnvKey: "ADDON_WOODPECKER", InstallOrder: 12,
		HelmRelease: "woodpecker", HelmNamespace: "woodpecker", HelmChart: "oci://ghcr.io/woodpecker-ci/helm/woodpecker",
		Namespace:         "woodpecker",
		PodSecurity:       "baseline",
		DomainPrefix:      "ci",
		DomainEnvOverride: "WOODPECKER_DOMAIN",
		InternURL:         "http://woodpecker-server.woodpecker.svc.cluster.local:80",
		HealthLabel:       "Woodpecker",
		HealthCategory:    "GitOps & Dev",
		Exposable:         true,
		DeleteNSOnRemove:  true,
	},
	{
		Name: "renovate", EnvKey: "ADDON_RENOVATE", InstallOrder: 13,
		Namespace:          "renovate",
		PodSecurity:        "baseline",
		HealthLabel:        "Renovate",
		HealthCategory:     "GitOps & Dev",
		IsCronJob:          true,
		DeleteNSOnRemove:   true,
		GitOpsManifestOnly: true,
	},
	{
		Name: "authentik", EnvKey: "ADDON_AUTHENTIK", InstallOrder: 14,
		HelmRelease: "authentik", HelmNamespace: "authentik", HelmChart: "authentik/authentik",
		Namespace:        "authentik",
		PodSecurity:      "baseline",
		DomainPrefix:     "auth",
		InternURL:        "http://authentik-server.authentik.svc.cluster.local:80/-/health/live/",
		HealthLabel:      "Authentik",
		HealthCategory:   "Security",
		Exposable:        true,
		DangerRemove:     true,
		DeleteNSOnRemove: true,
	},
	{
		Name: "vault", EnvKey: "ADDON_VAULT", InstallOrder: 15,
		HelmRelease: "vault", HelmNamespace: "vault", HelmChart: "hashicorp/vault",
		Namespace:        "vault",
		PodSecurity:      "baseline",
		DomainPrefix:     "vault",
		InternURL:        "http://vault.vault.svc.cluster.local:8200/v1/sys/health",
		AcceptedInt:      "200-429",
		HealthLabel:      "Vault",
		HealthCategory:   "Security",
		Exposable:        true,
		DangerRemove:     true,
		DeleteNSOnRemove: true,
	},
	{
		Name: "external-secrets", EnvKey: "ADDON_EXTERNAL_SECRETS", InstallOrder: 16,
		HelmRelease: "external-secrets", HelmNamespace: "external-secrets", HelmChart: "external-secrets/external-secrets",
		Namespace:        "external-secrets",
		PodSecurity:      "baseline",
		HealthLabel:      "External-Secrets",
		HealthCategory:   "Security",
		DeleteNSOnRemove: true,
	},
	{
		Name: "monitoring", EnvKey: "ADDON_MONITORING", InstallOrder: 17,
		HelmRelease: "kube-prometheus-stack", HelmNamespace: "monitoring", HelmChart: "prometheus-community/kube-prometheus-stack",
		Namespace:        "monitoring",
		PodSecurity:      "privileged",
		DomainPrefix:     "grafana",
		InternURL:        "http://kube-prometheus-stack-grafana.monitoring.svc.cluster.local:80",
		HealthLabel:      "Monitoring",
		HealthCategory:   "Observability",
		Exposable:        true,
		DangerRemove:     true,
		DeleteNSOnRemove: true,
	},
	{
		Name: "harbor", EnvKey: "ADDON_HARBOR", InstallOrder: 18,
		HelmRelease: "harbor", HelmNamespace: "harbor", HelmChart: "harbor/harbor",
		Namespace:         "harbor",
		PodSecurity:       "baseline",
		DomainPrefix:      "harbor",
		DomainEnvOverride: "HARBOR_DOMAIN",
		InternURL:         "http://harbor-portal.harbor.svc.cluster.local:80",
		HealthLabel:       "Harbor",
		HealthCategory:    "Apps",
		Exposable:         true,
		DangerRemove:      true,
		DeleteNSOnRemove:  true,
	},
	{
		Name: "vaultwarden", EnvKey: "ADDON_VAULTWARDEN", InstallOrder: 19,
		Namespace:          "vaultwarden",
		PodSecurity:        "baseline-only",
		DomainPrefix:       "vaultwarden",
		DomainEnvOverride:  "VAULTWARDEN_DOMAIN",
		InternURL:          "http://vaultwarden.vaultwarden.svc.cluster.local:80",
		HealthLabel:        "Vaultwarden",
		HealthCategory:     "Security",
		Exposable:          true,
		DeleteNSOnRemove:   true,
		GitOpsManifestOnly: true,
	},
	{
		Name: "uptime-kuma", EnvKey: "ADDON_UPTIME_KUMA", InstallOrder: 20,
		Namespace:          "uptime-kuma",
		PodSecurity:        "baseline",
		DomainPrefix:       "status",
		HealthLabel:        "Uptime Kuma",
		HealthCategory:     "Observability",
		Exposable:          true,
		DeleteNSOnRemove:   true,
		GitOpsManifestOnly: true,
	},
	{
		Name: "headlamp", EnvKey: "ADDON_HEADLAMP", InstallOrder: 21,
		HelmRelease: "headlamp", HelmNamespace: "headlamp", HelmChart: "headlamp/headlamp",
		Namespace:        "headlamp",
		PodSecurity:      "baseline",
		DomainPrefix:     "headlamp",
		InternURL:        "http://headlamp.headlamp.svc.cluster.local:4466",
		HealthLabel:      "Headlamp",
		HealthCategory:   "Apps",
		Exposable:        true,
		DeleteNSOnRemove: true,
	},
	{
		Name: "mobile", EnvKey: "ADDON_MOBILE", InstallOrder: 23,
		Namespace:        "proxkube-mobile",
		PodSecurity:      "baseline",
		HealthLabel:      "proxkube Mobile",
		HealthCategory:   "Apps",
		DeleteNSOnRemove: true,
	},
	{
		Name: "homepage", EnvKey: "ADDON_HOMEPAGE", InstallOrder: 22,
		HelmRelease: "homepage", HelmNamespace: "homepage", HelmChart: "jameswynn/homepage",
		Namespace:        "homepage",
		PodSecurity:      "baseline",
		DomainPrefix:     "home",
		InternURL:        "http://homepage.homepage.svc.cluster.local:3000",
		HealthLabel:      "Homepage",
		HealthCategory:   "Apps",
		Exposable:        true,
		DeleteNSOnRemove: true,
	},
	// ── addons not in homelabStack (InstallOrder = 0) ────────────────────────
	// (local-path is listed here but takes part in the homelab stack.)
	{
		// Lightweight node-local StorageClass (Rancher local-path-provisioner)
		// for small / single-node clusters where Longhorn is too heavy.
		// InstallOrder 4 (like longhorn): storage before any addon with a PVC.
		Name: "local-path", EnvKey: "ADDON_LOCAL_PATH", InstallOrder: 4,
		Namespace:          "local-path-storage",
		PodSecurity:        "privileged",
		HealthLabel:        "Local Path Storage",
		HealthCategory:     "Storage",
		DangerRemove:       true,
		DeleteNSOnRemove:   true,
		GitOpsManifestOnly: true,
	},
	{
		Name: "falco", EnvKey: "ADDON_FALCO", InstallOrder: 0,
		HelmRelease:      "falco",
		HelmNamespace:    "falco",
		HelmChart:        "falcosecurity/falco",
		Namespace:        "falco",
		PodSecurity:      "privileged",
		HealthLabel:      "Falco",
		HealthCategory:   "Security",
		DeleteNSOnRemove: true,
	},
	{
		Name: "velero", EnvKey: "ADDON_VELERO", InstallOrder: 0,
		HelmRelease:      "velero",
		HelmNamespace:    "velero",
		HelmChart:        "vmware-tanzu/velero",
		Namespace:        "velero",
		PodSecurity:      "privileged", // the node agent reads the volumes on the host
		HealthLabel:      "Velero",
		HealthCategory:   "Storage",
		DeleteNSOnRemove: true,
	},
	{
		Name: "kyverno", EnvKey: "ADDON_KYVERNO", InstallOrder: 0,
		HelmRelease:      "kyverno",
		HelmNamespace:    "kyverno",
		HelmChart:        "kyverno/kyverno",
		Namespace:        "kyverno",
		PodSecurity:      "baseline",
		HealthLabel:      "Kyverno",
		HealthCategory:   "Security",
		DeleteNSOnRemove: true,
	},
	{
		Name: "loki", InstallOrder: 0,
		HelmRelease:    "loki",
		HelmNamespace:  "monitoring",
		HelmChart:      "grafana/loki",
		Namespace:      "monitoring",
		PodSecurity:    "privileged",
		InternURL:      "http://loki.monitoring.svc.cluster.local:3100/ready",
		HealthLabel:    "Loki",
		HealthCategory: "Observability",
	},
	{
		Name: "alertmanager", InstallOrder: 0,
		Namespace:      "monitoring",
		PodSecurity:    "privileged",
		InternURL:      "http://kube-prometheus-stack-alertmanager.monitoring.svc.cluster.local:9093",
		HealthLabel:    "Alertmanager",
		HealthCategory: "Observability",
	},
}

// ── lookup helpers ────────────────────────────────────────────────────────────

// ByName returns a pointer to the Def for name, or nil if not found.
func ByName(name string) *Def {
	for i := range Registry {
		if Registry[i].Name == name {
			return &Registry[i]
		}
	}
	return nil
}

// PodSecurityLabels converts a Def.PodSecurity field to namespace labels.
func PodSecurityLabels(level string) map[string]string {
	switch level {
	case "privileged":
		return map[string]string{
			"pod-security.kubernetes.io/enforce": "privileged",
		}
	case "baseline-only":
		return map[string]string{
			"pod-security.kubernetes.io/enforce": "baseline",
		}
	default: // "baseline"
		return map[string]string{
			"pod-security.kubernetes.io/enforce": "baseline",
			"pod-security.kubernetes.io/audit":   "restricted",
			"pod-security.kubernetes.io/warn":    "restricted",
		}
	}
}

// ── derived package-level vars ────────────────────────────────────────────────

// Names is the list of all addon names derived from the registry.
var Names = func() []string {
	names := make([]string, len(Registry))
	for i, d := range Registry {
		names[i] = d.Name
	}
	return names
}()

// HomelabStack is the ordered list of addons with InstallOrder > 0,
// sorted by InstallOrder ascending.
var HomelabStack = func() []string {
	type entry struct {
		order int
		name  string
	}
	var entries []entry
	for _, d := range Registry {
		if d.InstallOrder > 0 {
			entries = append(entries, entry{d.InstallOrder, d.Name})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].order < entries[j].order })
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.name
	}
	return names
}()

// ExposableAddons is the list of addons that have a web-UI Ingress managed
// by proxkube, in HomelabStack order for consistent TUI display.
var ExposableAddons = func() []string {
	var out []string
	for _, name := range HomelabStack {
		if d := ByName(name); d != nil && d.Exposable {
			out = append(out, name)
		}
	}
	return out
}()

// GitOpsBootstrapAddons is the set of addons that participate in GitOps bootstrap.
var GitOpsBootstrapAddons = func() map[string]bool {
	m := map[string]bool{}
	for _, d := range Registry {
		if d.GitOpsBootstrap {
			m[d.Name] = true
		}
	}
	return m
}()

// GitOpsManifestOnlyAddons is the set of addons that are installed via raw
// manifests pushed to Gitea (no Helm release).
var GitOpsManifestOnlyAddons = func() map[string]bool {
	m := map[string]bool{}
	for _, d := range Registry {
		if d.GitOpsManifestOnly {
			m[d.Name] = true
		}
	}
	return m
}()

// HelmRepoURLs maps Helm repo aliases to their index URL. Used by the
// installer to add repos before chart operations.
var HelmRepoURLs = map[string]string{
	"metrics-server":       "https://kubernetes-sigs.github.io/metrics-server/",
	"metallb":              "https://metallb.github.io/metallb",
	"traefik":              "https://traefik.github.io/charts",
	"jetstack":             "https://charts.jetstack.io",
	"external-dns":         "https://kubernetes-sigs.github.io/external-dns",
	"argo":                 "https://argoproj.github.io/argo-helm",
	"longhorn":             "https://charts.longhorn.io",
	"headlamp":             "https://kubernetes-sigs.github.io/headlamp/",
	"prometheus-community": "https://prometheus-community.github.io/helm-charts",
	"grafana":              "https://grafana.github.io/helm-charts",
	"falcosecurity":        "https://falcosecurity.github.io/charts",
	"authentik":            "https://charts.goauthentik.io",
	"vmware-tanzu":         "https://vmware-tanzu.github.io/helm-charts",
	"tailscale":            "https://pkgs.tailscale.com/helmcharts",
	"kyverno":              "https://kyverno.github.io/kyverno/",
	"harbor":               "https://helm.goharbor.io",
	"hashicorp":            "https://helm.releases.hashicorp.com",
	"external-secrets":     "https://charts.external-secrets.io",
	"gitea-charts":         "https://dl.gitea.com/charts/",
	"jameswynn":            "https://jameswynn.github.io/helm-charts",
}
