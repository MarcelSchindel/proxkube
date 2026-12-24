package main

// addon_post_install_gitops.go — thin shim; all logic lives in internal/gitops.

import (
	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"
)

func argocdPostInstall(cfg runtimeConfig) error {
	return gitopspkg.ArgocdPostInstall(buildGitopsPostInstallDeps(), cfg)
}

func giteaPostInstall(cfg runtimeConfig) error {
	return gitopspkg.GiteaPostInstall(buildGitopsPostInstallDeps(), cfg)
}

func woodpeckerPostInstall(cfg runtimeConfig) error {
	return gitopspkg.WoodpeckerPostInstall(buildGitopsPostInstallDeps(), cfg)
}

func woodpeckerPreInstall(cfg runtimeConfig) error {
	return gitopspkg.WoodpeckerEnsureOAuthPlaceholderSecret(buildGitopsPostInstallDeps(), cfg)
}

func renovatePostInstall(cfg runtimeConfig) error {
	return gitopspkg.RenovatePostInstall(buildGitopsPostInstallDeps(), cfg)
}
