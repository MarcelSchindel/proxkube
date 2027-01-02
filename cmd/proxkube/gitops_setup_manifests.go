package main

// gitops_setup_manifests.go — shim: manifest logic lives in internal/gitops.

import (
	"path/filepath"
	"slices"
	"strings"

	"k8s.io/client-go/kubernetes"
)

// shouldSyncManifestFile returns false when a manifest file should be excluded.
func shouldSyncManifestFile(cfg runtimeConfig, addon, path string) bool {
	base := filepath.Base(path)
	switch addon {
	case "traefik":
		if base == "dashboard-ingressroute.yaml" {
			return strings.EqualFold(strings.TrimSpace(cfg.EnvString("ADDON_TRAEFIK_DASHBOARD")), "true")
		}
		if base == "gateway-class.yaml" {
			return strings.EqualFold(strings.TrimSpace(cfg.EnvString("GATEWAY_API")), "true")
		}
	case "headlamp":
		if base == "ingress.yaml" {
			return strings.EqualFold(strings.TrimSpace(cfg.EnvString("ADDON_TRAEFIK")), "true")
		}
	case "vaultwarden":
		if base == "ingress.yaml" {
			domain := strings.TrimSpace(cfg.EnvString("VAULTWARDEN_DOMAIN"))
			if domain == "" {
				if cf := strings.TrimSpace(cfg.EnvString("CLOUDFLARE_DOMAIN")); cf != "" {
					domain = "vaultwarden." + cf
				} else if acme := strings.TrimSpace(cfg.EnvString("ADDON_TRAEFIK_ACME_DOMAIN")); acme != "" {
					domain = "vaultwarden." + acme
				}
			}
			return strings.EqualFold(strings.TrimSpace(cfg.EnvString("ADDON_TRAEFIK")), "true") && domain != ""
		}
	}
	return true
}

// addonHasLocalManifests returns true when manifests/<addon>/*.yaml exist on disk.
func addonHasLocalManifests(addon string) bool {
	root := filepath.Join("manifests", addon)
	yamlFiles, _ := filepath.Glob(filepath.Join(root, "*.yaml"))
	ymlFiles, _ := filepath.Glob(filepath.Join(root, "*.yml"))
	return len(yamlFiles)+len(ymlFiles) > 0
}

// detectExternalSecretsAPIVersion probes the cluster for the ESO API group version.
func detectExternalSecretsAPIVersion(client *kubernetes.Clientset) string {
	const def = "external-secrets.io/v1"
	if client == nil {
		return def
	}
	lists, err := client.Discovery().ServerPreferredResources()
	if err != nil {
		return def
	}
	for _, l := range lists {
		gv := strings.TrimSpace(l.GroupVersion)
		if !strings.HasPrefix(gv, "external-secrets.io/") {
			continue
		}
		for _, r := range l.APIResources {
			if strings.EqualFold(strings.TrimSpace(r.Name), "clustersecretstores") {
				return gv
			}
		}
	}
	return def
}

// argoAppIgnoreDiffs appends addon-specific ignoreDifferences entries.
func argoAppIgnoreDiffs(addon string, base []any) []any {
	if slices.Contains(addonsWithData, addon) {
		// the backup stops an app for a moment; Argo CD would start it again and
		// the backup would fail
		base = append(append([]any{}, base...),
			map[string]any{"group": "apps", "kind": "Deployment", "jqPathExpressions": []any{".spec.replicas"}},
			map[string]any{"group": "apps", "kind": "StatefulSet", "jqPathExpressions": []any{".spec.replicas"}})
	}
	switch addon {
	case "homepage": // proxkube keeps the tiles up to date
		return append(append([]any{}, base...), map[string]any{
			"group": "", "kind": "ConfigMap", "name": "homepage", "namespace": "homepage",
			"jqPathExpressions": []any{`.data["services.yaml"]`},
		})
	case "woodpecker":
		return append(append([]any{}, base...), map[string]any{
			"group": "", "kind": "Secret",
			"name": "woodpecker-default-agent-secret", "namespace": "woodpecker",
			"jqPathExpressions": []any{".data"},
		})
	case "harbor":
		return append(append([]any{}, base...),
			map[string]any{"group": "apps", "kind": "Deployment", "name": "harbor-core", "namespace": "harbor", "jqPathExpressions": []any{".spec.template.metadata.annotations"}},
			map[string]any{"group": "apps", "kind": "Deployment", "name": "harbor-jobservice", "namespace": "harbor", "jqPathExpressions": []any{".spec.template.metadata.annotations"}},
			map[string]any{"group": "apps", "kind": "Deployment", "name": "harbor-registry", "namespace": "harbor", "jqPathExpressions": []any{".spec.template.metadata.annotations"}},
		)
	case "vaultwarden":
		return append(append([]any{}, base...), map[string]any{
			"group": "", "kind": "PersistentVolumeClaim",
			"name": "vaultwarden-data", "namespace": "vaultwarden",
			"jqPathExpressions": []any{".spec.storageClassName"},
		})
	}
	return base
}
