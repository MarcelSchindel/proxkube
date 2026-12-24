package main

// audit.go — thin shim: delegates to internal/observability/audit.
// All exported-worthy types and logic live in that package; this file keeps
// historical call-sites in cmd/proxkube compiling unchanged.

import (
	"os"

	"github.com/MarcelSchindel/proxkube/internal/observability/audit"
)

// auditOptions is an alias for audit.Options so parseAuditArgs keeps its signature.
type auditOptions = audit.Options

// ─── func wrappers ────────────────────────────────────────────────────────────

func parseAuditArgs(args []string) auditOptions {
	opts := auditOptions{}
	rest := collectCommandArgs(args, "audit")
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--json":
			opts.JSON = true
		case "--out":
			if i+1 < len(rest) {
				opts.OutDir = rest[i+1]
				i++
			}
		}
	}
	if hasFlag(args, "--json") {
		opts.JSON = true
	}
	return opts
}

func runAudit(cfg runtimeConfig, opts auditOptions) error {
	deps := audit.Deps{
		NewK8sClient:                 newKubernetesClient,
		FetchAddonStatus:             fetchAddonStatus,
		FetchLatestHelmVersions:      fetchLatestHelmVersions,
		AddonInstallType:             addonInstallType,
		IsNewerChartVersion:          isNewerChartVersion,
		AnyAddonUsesTailnet:          anyAddonUsesTailnet,
		FetchTraefikInternalHostname: fetchTraefikInternalHostname,
		ExposableAddons:              exposableAddons,
		AddonNamespace:               addonNamespace,
		IngressClassForExposure: func(mode string) string {
			return ingressClassForExposure(addonExposure(mode))
		},
		ResolveAddonExposure: func(cfg runtimeConfig, addonName string) string {
			return string(resolveAddonExposure(cfg, addonName))
		},
		IsGitopsEnforced: isGitopsEnforced,
		Version:          version,
	}

	report, err := audit.Run(cfg, opts, deps)
	if err != nil {
		return err
	}

	switch {
	case report.Summary.Fail > 0:
		os.Exit(2)
	case report.Summary.Warn > 0:
		os.Exit(1)
	}
	return nil
}
