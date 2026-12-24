package main

// gitops_deps.go — wires main-package helpers into the gitops.Deps and
// gitops.PostInstallDeps structs consumed by every internal/gitops entry point.

import (
	"context"
	"time"

	"k8s.io/client-go/kubernetes"

	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"
)

// buildGitopsDeps constructs a Deps value from the main-package helpers.
// Called by the shim functions in gitops_setup*.go and gitops_setup.go.
func buildGitopsDeps() *gitopspkg.Deps {
	return &gitopspkg.Deps{
		AddonNames: addonNames,

		IsBootstrapAddon: func(addon string) bool { return gitopsBootstrapAddons[addon] },

		AddonHelmInfo:            addonHelmInfo,
		AddonNamespace:           addonNamespace,
		ManifestFallback:         manifestFallbackForHelmMissing,
		ChartRefForAddon:         chartRefForAddon,
		PodSecurityLabels:        podSecurityLabelsForAddon,
		AddonHasLocalManifests:   addonHasLocalManifests,
		GitOpsManifestOnlyAddons: gitopsManifestOnlyAddons,

		CollectHelmRows: func(ctx context.Context, client *kubernetes.Clientset) []gitopspkg.HelmRow {
			rows := collectHelmRowsFromSecrets(ctx, client)
			out := make([]gitopspkg.HelmRow, len(rows))
			for i, r := range rows {
				out[i] = gitopspkg.HelmRow{
					Release:   r.Release,
					Namespace: r.NS,
					Chart:     r.Chart,
					Status:    r.Version,
				}
			}
			return out
		},
		CollectNamespaces: collectNamespaces,
		FindHelmRelease: func(rows []gitopspkg.HelmRow, release, ns string) (gitopspkg.HelmRow, bool) {
			for _, r := range rows {
				if r.Release == release && r.Namespace == ns {
					return r, true
				}
			}
			return gitopspkg.HelmRow{}, false
		},
		ParseHelmReleaseName: parseHelmReleaseNameFromSecret,

		KubectlRunTimeout: func(cfg runtimeConfig, args ...string) (string, error) {
			return kubectlRunTimeout(cfg, 10*time.Second, args...)
		},

		ClusterDomain:                  clusterDomain,
		StorageClassForAddon:           storageClassForAddon,
		AddonIngressClass:              addonIngressClass,
		IssuerAnnotation:               issuerAnnotation,
		ExternalDNSAnnotationFor:       externalDNSAnnotationFor,
		AuthentikForwardAuthAnnotation: authentikForwardAuthAnnotation,
		TLSSection:                     tlsSection,

		ShouldSyncManifestFile:          shouldSyncManifestFile,
		DetectExternalSecretsAPIVersion: detectExternalSecretsAPIVersion,
		ArgoAppIgnoreDiffs:              argoAppIgnoreDiffs,

		AnyAddonUsesTailnet:   anyAddonUsesTailnet,
		DeployTraefikInternal: deployTraefikInternal,

		HelmRepoURLs: helmRepoURLs,
	}
}

// buildGitopsPostInstallDeps constructs a PostInstallDeps value from the
// main-package helpers, used by the gitops post-install hook shims.
func buildGitopsPostInstallDeps() *gitopspkg.PostInstallDeps {
	return &gitopspkg.PostInstallDeps{
		KubectlRun: kubectlRun,
		KubectlRunTimeout: func(cfg runtimeConfig, args ...string) (string, error) {
			return kubectlRunTimeout(cfg, 10*time.Second, args...)
		},
		ManifestApply:            manifestApply,
		IsAddonInstalled:         isAddonInstalled,
		EnsureNamespace:          ensureNamespace,
		ApplyPodSecurityLabels:   applyPodSecurityLabels,
		CreateOrUpdateSecret:     createOrUpdateSecret,
		ClusterDomain:            clusterDomain,
		AddonIngressClass:        addonIngressClass,
		IssuerAnnotation:         issuerAnnotation,
		ExternalDNSAnnotationFor: externalDNSAnnotationFor,
		TLSSection:               tlsSection,
	}
}
