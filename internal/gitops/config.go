// Package gitops implements the proxkube GitOps bootstrap pipeline.
// It owns the Gitea client, Argo CD resource application, and manifest
// synchronisation logic.  The cmd/proxkube main package wires in the few
// remaining dependencies (addon registry helpers, traefik-internal deploy)
// via the Deps struct and replaces the original files with thin shims.
package gitops

import (
	"context"
	"fmt"
	"os"
	"strings"

	"k8s.io/client-go/kubernetes"

	"github.com/MarcelSchindel/proxkube/internal/core"
)

// SetupOptions controls the behaviour of RunSetup.
type SetupOptions struct {
	SyncMode        string // "force" | "preserve" | "prompt"  (default "force")
	ReportOnly      bool
	NoEnforcePrompt bool
}

// Deps contains the main-package callbacks that internal/gitops cannot import
// directly (they depend on cmd/proxkube unexported helpers).
type Deps struct {
	// AddonNames is the ordered list of all known addon names.
	AddonNames []string

	// IsBootstrapAddon reports whether an addon is a GitOps bootstrap addon
	// (e.g. gitea, argocd) that must always be installed imperatively.
	IsBootstrapAddon func(addon string) bool

	// AddonHelmInfo returns (release, namespace, true) for Helm-based addons.
	AddonHelmInfo func(name string) (release, ns string, ok bool)

	// AddonNamespace returns the primary namespace for a non-Helm addon.
	AddonNamespace func(name string) string

	// ManifestFallback returns true when an addon can fall back to manifests
	// when its Helm release is absent.
	ManifestFallback func(name string) bool

	// ChartRefForAddon returns the chart reference string (e.g. "traefik/traefik").
	ChartRefForAddon func(name string) string

	// PodSecurityLabels returns the pod-security labels for an addon's namespace.
	PodSecurityLabels func(name string) map[string]string

	// AddonHasLocalManifests returns true when manifests/<addon>/*.yaml exist.
	AddonHasLocalManifests func(name string) bool

	// GitOpsManifestOnlyAddons is the set of addons that are installed via
	// raw manifests only (no Helm chart).
	GitOpsManifestOnlyAddons map[string]bool

	// CollectHelmRows collects all Helm release rows from cluster secrets.
	CollectHelmRows func(ctx context.Context, client *kubernetes.Clientset) []HelmRow

	// CollectNamespaces returns the set of existing namespaces.
	CollectNamespaces func(ctx context.Context, client *kubernetes.Clientset) map[string]bool

	// FindHelmRelease looks up a release by name+namespace in a row slice.
	FindHelmRelease func(rows []HelmRow, release, ns string) (HelmRow, bool)

	// ParseHelmReleaseName parses the release name from a Helm secret name.
	ParseHelmReleaseName func(secretName string) string

	// KubectlRunTimeout runs kubectl with a deadline.
	KubectlRunTimeout func(cfg core.Config, args ...string) (string, error)

	// ClusterDomain returns the cluster's public domain, or empty string.
	ClusterDomain func(cfg core.Config) string

	// StorageClassForAddon returns the storage class override for an addon.
	StorageClassForAddon func(cfg core.Config, envKey string) string

	// AddonIngressClass returns the IngressClass for an addon.
	AddonIngressClass func(cfg core.Config, addon string) string

	// IssuerAnnotation returns the cert-manager annotation value.
	IssuerAnnotation func(cfg core.Config) string

	// ExternalDNSAnnotationFor returns the external-dns annotation value.
	ExternalDNSAnnotationFor func(cfg core.Config, fqdn, addon string) string

	// AuthentikForwardAuthAnnotation returns the Authentik forward-auth annotation.
	AuthentikForwardAuthAnnotation func(cfg core.Config) string

	// TLSSection returns the Ingress TLS block YAML.
	TLSSection func(cfg core.Config, domain string) string

	// ShouldSyncManifestFile returns false when a manifest file should be
	// excluded from the sync (e.g. optional dashboard ingress).
	ShouldSyncManifestFile func(cfg core.Config, addon, path string) bool

	// DetectExternalSecretsAPIVersion probes the cluster for the external-secrets API version.
	DetectExternalSecretsAPIVersion func(client *kubernetes.Clientset) string

	// ArgoAppIgnoreDiffs appends addon-specific ignoreDifferences entries.
	ArgoAppIgnoreDiffs func(addon string, base []any) []any

	// AnyAddonUsesTailnet returns true when any addon is configured for tailnet exposure.
	AnyAddonUsesTailnet func(cfg core.Config) bool

	// DeployTraefikInternal deploys the traefik-internal IngressClass.
	DeployTraefikInternal func(cfg core.Config) error

	// HelmRepoURLs maps Helm repo aliases to their index URL.
	HelmRepoURLs map[string]string
}

// HelmRow is the minimal helm release row used by the collector callbacks.
// It is defined here so cmd/proxkube can satisfy the Deps interface without
// creating a circular import.
type HelmRow struct {
	Release   string
	Namespace string
	Chart     string
	Status    string
}

// ——— config.go helpers ————————————————————————————————————————————————

func deriveGiteaAPIBases(cfg core.Config) []string {
	var out []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		for _, e := range out {
			if strings.EqualFold(e, v) {
				return
			}
		}
		out = append(out, v)
	}
	add(cfg.EnvString("GITEA_URL"))
	add(cfg.EnvString("GITEA_ROOT_URL"))
	if len(out) > 0 {
		return out
	}
	add("k8s-proxy://gitea/gitea-http:3000")
	return out
}

func deriveGiteaAdminUserCandidates(ctx context.Context, cfg core.Config, client *kubernetes.Clientset) []string {
	var out []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		for _, e := range out {
			if strings.EqualFold(e, v) {
				return
			}
		}
		out = append(out, v)
	}
	add(cfg.EnvString("GITEA_ADMIN_USER"))
	if fromHelm := detectGiteaAdminUserFromHelm(ctx, client); fromHelm != "" {
		add(fromHelm)
	}
	add("gitea_admin")
	return out
}

func detectGiteaAdminUserFromHelm(ctx context.Context, client *kubernetes.Clientset) string {
	releaseMap, err := LoadLatestHelmReleaseInfo(ctx, client)
	if err != nil {
		return ""
	}
	info, ok := releaseMap["gitea|gitea"]
	if !ok || info.Config == nil {
		return ""
	}
	if v := nestedMapString(info.Config, "gitea", "admin", "username"); v != "" {
		return v
	}
	if v := nestedMapString(info.Config, "admin", "username"); v != "" {
		return v
	}
	return ""
}

func nestedMapString(m map[string]any, path ...string) string {
	var cur any = m
	for _, p := range path {
		asMap, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur, ok = asMap[p]
		if !ok {
			return ""
		}
	}
	s, ok := cur.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

// FirstNonEmptyEnv returns the first non-empty value for the given env keys.
func FirstNonEmptyEnv(cfg core.Config, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(cfg.EnvString(k)); v != "" {
			return v
		}
	}
	return ""
}

func dbgPrintf(enabled bool, format string, args ...any) {
	if !enabled {
		return
	}
	fmt.Printf("[gitops-debug] "+format+"\n", args...)
}

// ConfigureEnforcePreference interactively prompts the user to enable/disable
// GITOPS_ENFORCE and persists the choice to cfgPath.
func ConfigureEnforcePreference(cfg core.Config, cfgPath string, checkPrereqs func(cfg core.Config) error) error {
	current := cfg.EnvBool("GITOPS_ENFORCE", false)
	fmt.Printf("Strict GitOps mode (block addon install/remove/upgrade) is currently %t.\n", current)
	fmt.Print("Enable strict GitOps mode now? [y/N]: ")
	var in string
	_, _ = fmt.Fscanln(os.Stdin, &in)
	in = strings.TrimSpace(strings.ToLower(in))
	var enable bool
	switch in {
	case "y", "yes":
		enable = true
	case "n", "no", "":
		enable = false
	default:
		fmt.Println("Invalid input; keeping current setting.")
		enable = current
	}
	if enable && !current {
		fmt.Println("Checking prerequisites (Gitea + ArgoCD must be installed)…")
		if err := checkPrereqs(cfg); err != nil {
			fmt.Printf("\nCannot enable GitOps mode:\n%s\n", err)
			return nil
		}
		fmt.Println("Prerequisites met.")
	}

	if strings.TrimSpace(cfgPath) == "" {
		if enable {
			fmt.Println("GITOPS_ENFORCE=true selected (no config path available to persist automatically).")
		} else {
			fmt.Println("GITOPS_ENFORCE=false selected (no config path available to persist automatically).")
		}
		return nil
	}
	if err := UpsertEnvValue(cfgPath, "GITOPS_ENFORCE", boolToEnv(enable)); err != nil {
		return fmt.Errorf("persist GITOPS_ENFORCE in %s: %w", cfgPath, err)
	}
	fmt.Printf("Saved GITOPS_ENFORCE=%s in %s\n", boolToEnv(enable), cfgPath)
	return nil
}

func boolToEnv(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// UpsertEnvValue sets key=value in the env file at path, adding it if missing.
func UpsertEnvValue(path, key, value string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(b), "\n")
	prefix := key + "="
	replaced := false
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, key+"=") || strings.HasPrefix(trimmed, "export "+key+"=") {
			lines[i] = prefix + value
			replaced = true
		}
	}
	if !replaced {
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			lines = append(lines, "")
		}
		lines = append(lines, prefix+value)
	}
	// The config holds passwords and tokens: keep existing permissions, otherwise owner-only
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")), mode)
}
