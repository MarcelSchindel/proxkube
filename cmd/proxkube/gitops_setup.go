package main

// gitops_setup.go — shim: orchestration logic lives in internal/gitops.

import (
	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"
)

// runGitopsSetup is the main CLI entry point for `proxkube gitops setup`.
func runGitopsSetup(cfg runtimeConfig, cfgPath string, opts gitopsSetupOptions) error {
	return gitopspkg.RunSetup(cfg, cfgPath, gitopspkg.SetupOptions(opts), buildGitopsDeps(), checkGitopsEnforcePrereqs, newKubernetesClient)
}
