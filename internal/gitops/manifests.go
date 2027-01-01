package gitops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"

	"github.com/MarcelSchindel/proxkube/internal/core"
	"github.com/MarcelSchindel/proxkube/internal/manifest"
)

// RepoSyncStats counts the outcome of a sync run.
type RepoSyncStats struct {
	Created   int
	Updated   int
	Skipped   int
	Unchanged int
}

// SyncAddonRepoContent pushes the current addon configuration into its Gitea repo.
func SyncAddonRepoContent(ctx context.Context, cfg core.Config, client *kubernetes.Clientset, gc *GiteaClient, addon, repo string, opts SetupOptions, stats *RepoSyncStats, deps *Deps) error {
	if deps.GitOpsManifestOnlyAddons[addon] {
		return syncRenderedManifests(gc, cfg, addon, repo, opts, stats, deps)
	}
	if _, _, ok := deps.AddonHelmInfo(addon); ok {
		if err := SyncHelmAddonRepoContent(ctx, client, gc, addon, repo, opts, stats, deps); err != nil {
			return err
		}
		return syncLocalManifestDir(gc, cfg, addon, repo, "helm-manifests", opts, stats, deps)
	}
	return syncLocalManifestDir(gc, cfg, addon, repo, "manifests", opts, stats, deps)
}

// SyncHelmAddonRepoContent fetches current Helm values and pushes them to Gitea.
func SyncHelmAddonRepoContent(ctx context.Context, client *kubernetes.Clientset, gc *GiteaClient, addon, repo string, opts SetupOptions, stats *RepoSyncStats, deps *Deps) error {
	release, ns, ok := deps.AddonHelmInfo(addon)
	if !ok {
		return nil
	}
	m, err := LoadLatestHelmReleaseInfo(ctx, client)
	if err != nil {
		return err
	}
	info, ok := m[release+"|"+ns]
	if !ok {
		return nil
	}
	values := "# No custom values — chart defaults apply\n"
	if len(info.Config) > 0 {
		y, err := yaml.Marshal(info.Config)
		if err != nil {
			return fmt.Errorf("marshal helm values for %s: %w", addon, err)
		}
		values = string(y)
	}
	return gc.UpsertFile(gitopsOrg, repo, "values.yaml", values, "sync: current Helm values from cluster", opts, stats)
}

func syncLocalManifestDir(gc *GiteaClient, cfg core.Config, addon, repo, targetDir string, opts SetupOptions, stats *RepoSyncStats, deps *Deps) error {
	root := filepath.Join("manifests", addon)
	matchesYAML, _ := filepath.Glob(filepath.Join(root, "*.yaml"))
	matchesYML, _ := filepath.Glob(filepath.Join(root, "*.yml"))
	matches := make([]string, 0, len(matchesYAML)+len(matchesYML))
	matches = append(matches, matchesYAML...)
	matches = append(matches, matchesYML...)
	sort.Strings(matches)
	if len(matches) == 0 {
		return nil
	}
	renderEnv := prepareRenderEnv(cfg, addon, gc.Kube, deps)
	for _, p := range matches {
		if !deps.ShouldSyncManifestFile(cfg, addon, p) {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		content := renderWithEnv(string(b), renderEnv)
		name := filepath.Base(p)
		if err := gc.UpsertFile(gitopsOrg, repo, targetDir+"/"+name, content, "sync: add "+name, opts, stats); err != nil {
			return err
		}
	}
	return nil
}

// syncRenderedManifests renders addon manifests from embedded Go templates and
// pushes them to the manifests/ folder in the Gitea repo.
func syncRenderedManifests(gc *GiteaClient, cfg core.Config, addon, repo string, opts SetupOptions, stats *RepoSyncStats, deps *Deps) error {
	files, err := addonRenderedManifests(cfg, addon, deps)
	if err != nil {
		return fmt.Errorf("render manifests for %s: %w", addon, err)
	}
	for name, content := range files {
		if err := gc.UpsertFile(gitopsOrg, repo, "manifests/"+name, content, "sync: rendered manifest "+name, opts, stats); err != nil {
			return err
		}
	}
	return nil
}

// addonRenderedManifests returns filename→YAML for every non-secret manifest.
func addonRenderedManifests(cfg core.Config, addon string, deps *Deps) (map[string]string, error) {
	out := map[string]string{}
	add := func(name string, tmpl string, vars any) error {
		rendered, err := manifest.Render(tmpl, vars)
		if err != nil {
			return err
		}
		out[name] = rendered
		return nil
	}
	switch addon {
	case "uptime-kuma":
		if err := addUptimeKumaManifests(cfg, add, deps); err != nil {
			return nil, err
		}
	case "vaultwarden":
		if err := addVaultwardenManifests(cfg, add, deps); err != nil {
			return nil, err
		}
	case "hubble-ui":
		if err := addHubbleUIManifest(cfg, add, deps); err != nil {
			return nil, err
		}
	case "renovate":
		if err := addRenovateManifest(cfg, add); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func addUptimeKumaManifests(cfg core.Config, add func(string, string, any) error, deps *Deps) error {
	version := strings.TrimSpace(cfg.EnvString("UPTIME_KUMA_VERSION"))
	if version == "" {
		version = "2"
	}
	storage := strings.TrimSpace(cfg.EnvString("UPTIME_KUMA_STORAGE"))
	if storage == "" {
		storage = "1Gi"
	}
	sc := deps.StorageClassForAddon(cfg, "UPTIME_KUMA_STORAGE_CLASS")
	scLine := ""
	if sc != "" {
		scLine = "  storageClassName: " + sc + "\n"
	}
	if err := add("stack.yaml", manifest.UptimeKumaStack, manifest.UptimeKumaVars{
		Version: version, Storage: storage, StorageClassLine: scLine,
	}); err != nil {
		return err
	}
	if domain := deps.ClusterDomain(cfg); domain != "" {
		fqdn := "status." + domain
		return add("ingress.yaml", manifest.SimpleIngress, manifest.IngressVars{
			Name: "uptime-kuma", Namespace: "uptime-kuma", FQDN: fqdn,
			ServiceName: "uptime-kuma", ServicePort: 3001,
			IngressClassName: deps.AddonIngressClass(cfg, "uptime-kuma"),
			IssuerAnnotation: deps.IssuerAnnotation(cfg),
			EDNSAnnotation:   deps.ExternalDNSAnnotationFor(cfg, fqdn, "uptime-kuma"),
			TLSSection:       deps.TLSSection(cfg, fqdn),
		})
	}
	return nil
}

func addVaultwardenManifests(cfg core.Config, add func(string, string, any) error, deps *Deps) error {
	sc := deps.StorageClassForAddon(cfg, "")
	scLine := ""
	if sc != "" {
		scLine = "  storageClassName: " + sc + "\n"
	}
	storage := strings.TrimSpace(cfg.EnvString("VAULTWARDEN_STORAGE"))
	if storage == "" {
		storage = "5Gi"
	}
	if err := add("pvc.yaml", manifest.VaultwardenPVC, manifest.VaultwardenPVCVars{
		Storage: storage, StorageClassLine: scLine,
	}); err != nil {
		return err
	}
	version := strings.TrimSpace(cfg.EnvString("VAULTWARDEN_VERSION"))
	if version == "" {
		version = manifest.VaultwardenVersion
	}
	vwDomain := strings.TrimSpace(cfg.EnvString("VAULTWARDEN_DOMAIN"))
	if vwDomain == "" {
		if d := deps.ClusterDomain(cfg); d != "" {
			vwDomain = "vaultwarden." + d
		}
	}
	domainEnvBlock := ""
	if vwDomain != "" {
		domainEnvBlock = fmt.Sprintf("        - name: DOMAIN\n          value: \"https://%s\"\n", vwDomain)
	}
	if err := add("deployment-service.yaml", manifest.VaultwardenDeploy, manifest.VaultwardenDeployVars{
		Version: version, DomainEnvBlock: domainEnvBlock, SignupsAllowed: strings.EqualFold(strings.TrimSpace(cfg.EnvString("VAULTWARDEN_SIGNUPS_ALLOWED")), "true"),
	}); err != nil {
		return err
	}
	if vwDomain != "" && strings.EqualFold(strings.TrimSpace(cfg.EnvString("ADDON_TRAEFIK")), "true") {
		return add("ingress.yaml", manifest.VaultwardenIngress, manifest.VaultwardenIngressVars{
			Domain: vwDomain, IngressClassName: deps.AddonIngressClass(cfg, "vaultwarden"),
			IssuerAnnotation: deps.IssuerAnnotation(cfg),
			EDNSAnnotation:   deps.ExternalDNSAnnotationFor(cfg, vwDomain, "vaultwarden"),
			TLSSection:       deps.TLSSection(cfg, vwDomain),
		})
	}
	return nil
}

func addHubbleUIManifest(cfg core.Config, add func(string, string, any) error, deps *Deps) error {
	if domain := deps.ClusterDomain(cfg); domain != "" {
		fqdn := "hubble." + domain
		return add("ingress.yaml", manifest.HubbleUIIngress, manifest.IngressVars{
			Name: "hubble-ui", Namespace: "kube-system", FQDN: fqdn,
			ServiceName: "hubble-ui", ServicePort: 80,
			IngressClassName: deps.AddonIngressClass(cfg, "hubble-ui"),
			IssuerAnnotation: deps.IssuerAnnotation(cfg),
			EDNSAnnotation:   deps.ExternalDNSAnnotationFor(cfg, fqdn, "hubble-ui"),
			AuthAnnotation:   deps.AuthentikForwardAuthAnnotation(cfg),
			TLSSection:       deps.TLSSection(cfg, fqdn),
		})
	}
	return nil
}

func addRenovateManifest(cfg core.Config, add func(string, string, any) error) error {
	if !cfg.EnvBool("ADDON_GITEA", false) {
		return nil
	}
	schedule := strings.TrimSpace(cfg.EnvString("RENOVATE_CRON_SCHEDULE"))
	if schedule == "" {
		schedule = "0 2 * * *"
	}
	return add("cronjob.yaml", manifest.RenovateCronJob, manifest.RenovateVars{Schedule: schedule})
}

func renderWithEnv(in string, env map[string]string) string {
	return os.Expand(in, func(k string) string {
		if env == nil {
			return ""
		}
		v, ok := env[k]
		if !ok {
			return ""
		}
		return v
	})
}

func prepareRenderEnv(cfg core.Config, addon string, client *kubernetes.Clientset, deps *Deps) map[string]string {
	env := map[string]string{}
	for k, v := range cfg.RawEnv {
		env[k] = v
	}
	switch addon {
	case "external-secrets":
		if strings.TrimSpace(env["CSS_API_VERSION"]) == "" {
			env["CSS_API_VERSION"] = deps.DetectExternalSecretsAPIVersion(client)
		}
	case "uptime-kuma":
		prepareUptimeKumaEnv(env)
	case "vaultwarden":
		prepareVaultwardenEnv(env)
	case "traefik":
		prepareTraefikEnv(env)
	}
	return env
}

func prepareUptimeKumaEnv(env map[string]string) {
	if strings.TrimSpace(env["UPTIME_KUMA_STORAGE"]) == "" {
		env["UPTIME_KUMA_STORAGE"] = "2G"
	}
	if strings.TrimSpace(env["UPTIME_KUMA_VERSION"]) == "" {
		env["UPTIME_KUMA_VERSION"] = "2"
	}
	env["_UK_SC_LINE"] = ""
	if sc := strings.TrimSpace(env["UPTIME_KUMA_STORAGE_CLASS"]); sc != "" {
		env["_UK_SC_LINE"] = "  storageClassName: " + sc + "\n"
	}
}

func prepareVaultwardenEnv(env map[string]string) {
	if strings.TrimSpace(env["VAULTWARDEN_VERSION"]) == "" {
		env["VAULTWARDEN_VERSION"] = manifest.VaultwardenVersion
	}
	if strings.TrimSpace(env["VAULTWARDEN_STORAGE"]) == "" {
		env["VAULTWARDEN_STORAGE"] = "5G"
	}
	env["_VW_SC_LINE"] = ""
	if sc := strings.TrimSpace(env["VAULTWARDEN_STORAGE_CLASS"]); sc != "" {
		env["_VW_SC_LINE"] = "  storageClassName: " + sc + "\n"
	}
	domain := strings.TrimSpace(env["VAULTWARDEN_DOMAIN"])
	if domain == "" {
		if cf := strings.TrimSpace(env["CLOUDFLARE_DOMAIN"]); cf != "" {
			domain = "vaultwarden." + cf
		} else if acme := strings.TrimSpace(env["ADDON_TRAEFIK_ACME_DOMAIN"]); acme != "" {
			domain = "vaultwarden." + acme
		}
	}
	env["_VW_DOMAIN"] = domain
	env["_VW_DOMAIN_ENV"] = ""
	env["_VW_TLS_SECTION"] = ""
	env["_VW_ISSUER_ANNOTATION"] = ""
	env["_VW_EDNS_ANNOTATIONS"] = ""
	if domain != "" {
		env["_VW_DOMAIN_ENV"] = "        - name: DOMAIN\n          value: https://" + domain + "\n"
		env["_VW_TLS_SECTION"] = "  tls:\n  - hosts:\n    - " + domain
		if strings.TrimSpace(env["CLOUDFLARE_DOMAIN"]) == "" {
			env["_VW_ISSUER_ANNOTATION"] = "    cert-manager.io/cluster-issuer: letsencrypt-prod\n"
			env["_VW_TLS_SECTION"] += "\n    secretName: vaultwarden-tls"
		}
	}
}

func prepareTraefikEnv(env map[string]string) {
	domain := strings.TrimSpace(env["CLOUDFLARE_DOMAIN"])
	if domain == "" {
		domain = strings.TrimSpace(env["ADDON_TRAEFIK_ACME_DOMAIN"])
	}
	env["_TD_FQDN"] = ""
	env["_TD_EDNS_ANNOTATION"] = ""
	if domain != "" {
		env["_TD_FQDN"] = "traefik." + domain
		if strings.EqualFold(strings.TrimSpace(env["ADDON_EXTERNAL_DNS"]), "true") {
			env["_TD_EDNS_ANNOTATION"] = "    external-dns.alpha.kubernetes.io/hostname: " + env["_TD_FQDN"] + "\n"
		}
	}
}

// FilterGitopsInstalledAddons excludes unsupported addons and de-duplicates
// alertmanager when monitoring is present.
func FilterGitopsInstalledAddons(installed []string) []string {
	hasMonitoring := false
	for _, a := range installed {
		if a == "monitoring" {
			hasMonitoring = true
			break
		}
	}
	out := make([]string, 0, len(installed))
	for _, a := range installed {
		if gitopsUnsupportedAddons[a] {
			continue
		}
		if hasMonitoring && a == "alertmanager" {
			continue
		}
		out = append(out, a)
	}
	return out
}

// gitopsUnsupportedAddons are excluded from GitOps entirely.
var gitopsUnsupportedAddons = map[string]bool{}

// buildAddonArgoApp constructs an ArgoCD Application unstructured object.
func buildAddonArgoApp(addon, repoBase string, releaseMap map[string]HelmReleaseInfo, deps *Deps) (*unstructured.Unstructured, error) {
	if deps.GitOpsManifestOnlyAddons[addon] {
		return buildManifestAddonArgoApp(addon, repoBase, deps), nil
	}
	if rel, ns, isHelm := deps.AddonHelmInfo(addon); isHelm {
		info, ok := releaseMap[rel+"|"+ns]
		if !ok {
			if deps.ManifestFallback(addon) {
				return buildManifestAddonArgoApp(addon, repoBase, deps), nil
			}
			return nil, fmt.Errorf("missing helm release info for %s (%s/%s)", addon, rel, ns)
		}
		chartRef := deps.ChartRefForAddon(addon)
		chartName := strings.TrimSpace(info.Chart)
		if chartName == "" {
			parts := strings.Split(chartRef, "/")
			chartName = parts[len(parts)-1]
		}
		targetRevision := info.Version
		if targetRevision == "" {
			targetRevision = "*"
		}
		repoURL := repoURLForChartRef(chartRef, deps)
		if repoURL == "" {
			return nil, fmt.Errorf("cannot resolve chart repo URL for %s", addon)
		}
		sources := []any{
			map[string]any{
				"repoURL":        repoURL,
				"chart":          chartName,
				"targetRevision": targetRevision,
				"helm": map[string]any{
					"releaseName": rel,
					"valueFiles":  []any{"$values/values.yaml"},
				},
			},
			map[string]any{
				"repoURL":        repoBase + "/addon-" + addon,
				"targetRevision": "HEAD",
				"ref":            "values",
			},
		}
		if deps.AddonHasLocalManifests(addon) {
			sources = append(sources, map[string]any{
				"repoURL":        repoBase + "/addon-" + addon,
				"targetRevision": "HEAD",
				"path":           "helm-manifests",
			})
		}
		baseIgnoreDiffs := []any{
			map[string]any{
				"group":             "",
				"kind":              "Secret",
				"jqPathExpressions": []any{".data"},
			},
		}
		syncPolicy := map[string]any{
			"automated": map[string]any{
				"prune":    true,
				"selfHeal": true,
			},
			"syncOptions": []any{"CreateNamespace=true", "ServerSideApply=true", "RespectIgnoreDifferences=true"},
		}
		if md := managedNamespaceMetadataFor(addon, deps); md != nil {
			syncPolicy["managedNamespaceMetadata"] = md
		}
		spec := map[string]any{
			"project": "default",
			"sources": sources,
			"destination": map[string]any{
				"server":    "https://kubernetes.default.svc",
				"namespace": ns,
			},
			"syncPolicy":        syncPolicy,
			"ignoreDifferences": deps.ArgoAppIgnoreDiffs(addon, baseIgnoreDiffs),
		}
		if addon == "gitea" {
			syncPolicy["automated"] = map[string]any{
				"prune":    true,
				"selfHeal": false,
			}
			syncPolicy["syncOptions"] = []any{"CreateNamespace=true", "ServerSideApply=true", "RespectIgnoreDifferences=true"}
			spec["ignoreDifferences"] = baseIgnoreDiffs
		}
		obj := map[string]any{
			"apiVersion": "argoproj.io/v1alpha1",
			"kind":       "Application",
			"metadata": map[string]any{
				"name":      "proxkube-" + addon,
				"namespace": "argocd",
				"labels": map[string]any{
					"app.kubernetes.io/managed-by": "proxkube-gitops",
				},
			},
			"spec": spec,
		}
		return &unstructured.Unstructured{Object: obj}, nil
	}
	return buildManifestAddonArgoApp(addon, repoBase, deps), nil
}

func buildManifestAddonArgoApp(addon, repoBase string, deps *Deps) *unstructured.Unstructured {
	ns := deps.AddonNamespace(addon)
	if ns == "" {
		ns = addon
	}
	obj := map[string]any{
		"apiVersion": "argoproj.io/v1alpha1",
		"kind":       "Application",
		"metadata": map[string]any{
			"name":      "proxkube-" + addon,
			"namespace": "argocd",
			"labels": map[string]any{
				"app.kubernetes.io/managed-by": "proxkube-gitops",
			},
		},
		"spec": map[string]any{
			"project": "default",
			"source": map[string]any{
				"repoURL":        repoBase + "/addon-" + addon,
				"targetRevision": "HEAD",
				"path":           "manifests",
			},
			"destination": map[string]any{
				"server":    "https://kubernetes.default.svc",
				"namespace": ns,
			},
			"syncPolicy": buildManifestSyncPolicy(addon, deps),
			"ignoreDifferences": []any{
				map[string]any{
					"group":             "",
					"kind":              "Secret",
					"jqPathExpressions": []any{".data"},
				},
			},
		},
	}
	return &unstructured.Unstructured{Object: obj}
}

func buildManifestSyncPolicy(addon string, deps *Deps) map[string]any {
	sp := map[string]any{
		"automated": map[string]any{
			"prune":    true,
			"selfHeal": true,
		},
		"syncOptions": []any{"CreateNamespace=true", "RespectIgnoreDifferences=true"},
	}
	if md := managedNamespaceMetadataFor(addon, deps); md != nil {
		sp["managedNamespaceMetadata"] = md
	}
	return sp
}

func managedNamespaceMetadataFor(addon string, deps *Deps) map[string]any {
	labels := deps.PodSecurityLabels(addon)
	if len(labels) == 0 {
		return nil
	}
	out := make(map[string]any, len(labels))
	for k, v := range labels {
		out[k] = v
	}
	return map[string]any{"labels": out}
}

func repoURLForChartRef(chartRef string, deps *Deps) string {
	if strings.HasPrefix(chartRef, "oci://") {
		return chartRef
	}
	parts := strings.Split(chartRef, "/")
	if len(parts) < 2 {
		return ""
	}
	return strings.TrimSpace(deps.HelmRepoURLs[parts[0]])
}
