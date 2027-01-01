package main

// gitops_onboard.go — shim: onboarding logic lives in internal/gitops.
// Type aliases and wrapper funcs keep all callers in cmd/proxkube unchanged.

import (
	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"
)

// gitopsOnboardAddon delegates to the internal package.
func gitopsOnboardAddon(cfg runtimeConfig, addon string) error {
	return gitopspkg.OnboardAddon(cfg, addon, buildGitopsDeps(), newKubernetesClient)
}

// maybeGitopsOnboard delegates to the internal package.
func maybeGitopsOnboard(cfg runtimeConfig, addon string) {
	gitopspkg.MaybeGitopsOnboard(cfg, addon, buildGitopsDeps(), newKubernetesClient)
}
