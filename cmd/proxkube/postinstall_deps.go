package main

// postinstall_deps.go — wires main-package helpers into the postinstall.Deps
// struct consumed by internal/addon/postinstall entry points.

import (
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/addon/uptimekuma"
	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"
	"github.com/MarcelSchindel/proxkube/internal/nautik"

	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
)

// buildPostInstallDeps constructs a Deps value from the main-package helpers.
func buildPostInstallDeps() *pi.Deps {
	return &pi.Deps{
		FetchAddonStatus:             fetchAddonStatus,
		AnyAddonUsesTailnet:          anyAddonUsesTailnet,
		DeployTraefikInternal:        deployTraefikInternal,
		ResolveAddonExposure:         resolveAddonExposure,
		FetchTraefikInternalHostname: fetchTraefikInternalHostname,
		StoreTraefikInternalHostname: storeTraefikInternalHostname,
		WaitForTailnetHostname:       nautik.WaitForTailnetHostname,
		AddonIngressClass:            addonIngressClass,
		German:                       func() bool { return chosenLanguage() == "de" },
		UKPatchCoreDNS:               ukPatchCoreDNS,
		VMSSh:                        vmSSH,
		PVESSH:                       pveSSH,
		ExecInPod:                    execInPod,
		ExecInFirstPod:               execInFirstPod,
		AddonChecks:                  addonChecks,
		AppMonitors:                  appMonitors,
		SetupUptimeKuma: func(cfg runtimeConfig, username, password string, monitors []pi.UKMonitor) error {
			internal := make([]uptimekuma.Monitor, len(monitors))
			for i, m := range monitors {
				internal[i] = uptimekuma.Monitor{
					Name:   m.Name,
					Addon:  m.Addon,
					Extern: m.Extern,
					Intern: m.Intern,
				}
			}
			return uptimekuma.Setup(buildUptimeKumaDeps(), cfg, username, password, internal)
		},
		SyncUptimeKuma: func(cfg runtimeConfig, username, password string, monitors []pi.UKMonitor) error {
			internal := make([]uptimekuma.Monitor, len(monitors))
			for i, m := range monitors {
				internal[i] = uptimekuma.Monitor{Name: m.Name, Addon: m.Addon, Extern: m.Extern, Intern: m.Intern}
			}
			return uptimekuma.Sync(buildUptimeKumaDeps(), cfg, username, password, internal)
		}, RemoveUptimeKuma: func(cfg runtimeConfig, username, password string, monitors []pi.UKMonitor) error {
			internal := make([]uptimekuma.Monitor, len(monitors))
			for i, m := range monitors {
				internal[i] = uptimekuma.Monitor{Name: m.Name, Addon: m.Addon, Extern: m.Extern, Intern: m.Intern}
			}
			return uptimekuma.Remove(buildUptimeKumaDeps(), cfg, username, password, internal)
		},
		ConfigureArgocdOIDC: func(cfg runtimeConfig) {
			gitopspkg.ArgocdConfigureOIDC(buildGitopsPostInstallDeps(), cfg)
		},
		ConfigureGiteaOIDC: func(cfg runtimeConfig) {
			d := buildGitopsPostInstallDeps()
			fqdn := giteaFQDNFromCfg(cfg, d.ClusterDomain(cfg))
			gitopspkg.GiteaConfigureOIDC(d, cfg, fqdn)
		},
	}
}

// giteaFQDNFromCfg derives the Gitea ingress hostname using the same rules
// as GiteaPostInstall: GITEA_DOMAIN env override, else git.<domain>.
func giteaFQDNFromCfg(cfg runtimeConfig, clusterDomain string) string {
	if v := strings.TrimSpace(cfg.RawEnv["GITEA_DOMAIN"]); v != "" {
		return v
	}
	if clusterDomain == "" {
		return ""
	}
	return "git." + clusterDomain
}
