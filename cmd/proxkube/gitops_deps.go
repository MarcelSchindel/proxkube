package main

// gitops_deps.go — wires main-package helpers into the gitops.PostInstallDeps
// struct for the steps after the installation of Gitea and Argo CD.

import (
	"time"

	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"
)

// buildGitopsPostInstallDeps constructs a PostInstallDeps value from the
// main-package helpers, used by the gitops post-install hook shims.
func buildGitopsPostInstallDeps() *gitopspkg.PostInstallDeps {
	return &gitopspkg.PostInstallDeps{
		KubectlRun: kubectlRun,
		KubectlRunTimeout: func(cfg runtimeConfig, args ...string) (string, error) {
			return kubectlRunTimeout(cfg, 10*time.Second, args...)
		},
		ExecInFirstPod:           execInFirstPod,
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
