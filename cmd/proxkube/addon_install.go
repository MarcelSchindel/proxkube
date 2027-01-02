package main

// addon_install.go — thin shim; all logic lives in internal/addon/lifecycle.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"

	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
	lc "github.com/MarcelSchindel/proxkube/internal/addon/lifecycle"
	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
	"github.com/MarcelSchindel/proxkube/internal/core"
)

func runAddonInstall(cfg runtimeConfig, addonName string, hasAddon bool) error {
	if hasAddon && addonNameValid(addonName) {
		if err := checkInstallDeps(cfg, addonName); err != nil {
			return err
		}
		if err := checkAddonStorage(cfg, addonName); err != nil {
			return err
		}
		if err := checkAddonMemory(cfg, addonName); err != nil {
			return err
		}
		checkAddonKeys(cfg, addonName)
	}
	approvePendingKubeletCSRs(cfg)
	if err := inGit(cfg, addonName, func(gitopspkg.Values) error {
		return lc.RunAddonInstall(buildLifecycleDeps(), cfg, addonName, hasAddon)
	}); err != nil {
		return err
	}
	if slices.Contains(addonsWithData, addonName) {
		syncBackupApps(cfg)
	}
	if hasAddon && addonName != "homepage" {
		pi.HomepageRefresh(buildPostInstallDeps(), cfg)
	}
	if hasAddon && addonName != "uptime-kuma" && uptimeKumaInstalled(cfg) {
		// new addon → give it a monitor in Uptime Kuma (existing ones are kept)
		if err := pi.UptimeKumaSyncMonitors(buildPostInstallDeps(), cfg); err != nil {
			fmt.Printf("  uptime-kuma: warn: monitor sync: %v\n", err)
		}
	}
	return nil
}

func uptimeKumaInstalled(cfg runtimeConfig) bool {
	out, err := kubectlRun(cfg, "get", "deploy", "uptime-kuma", "-n", "uptime-kuma", "-o", "name")
	return err == nil && strings.TrimSpace(out) != ""
}

// runUptimeKumaSync is `proxkube uptime-kuma-sync`: add monitors for all
// installed addons that do not have one yet.
func runUptimeKumaSync(cfg runtimeConfig) error {
	if !uptimeKumaInstalled(cfg) {
		return fmt.Errorf("uptime-kuma is not installed")
	}
	return pi.UptimeKumaSyncMonitors(buildPostInstallDeps(), cfg)
}

// approvePendingKubeletCSRs approves kubelet serving certificates that the
// installer missed (they can arrive late). Without them helm --wait, logs,
// port-forward and metrics-server fail with "tls: internal error".
func approvePendingKubeletCSRs(cfg runtimeConfig) {
	if n, names := pi.ApproveKubeletCSRs(cfg); n > 0 {
		fmt.Printf("  approved %d pending kubelet serving certificate(s): %s\n", n, strings.Join(names, ", "))
	}
}

func ensureHelmRepo(ctx context.Context, chart string) error {
	return lc.EnsureHelmRepo(ctx, chart)
}

func runHelmCapture(ctx context.Context, args []string, printOutput bool) (string, error) {
	return lc.RunHelmCapture(ctx, args, printOutput)
}

func ensureCloudflareSecret(cfg core.Config) error {
	return lc.EnsureCloudflareSecret(cfg)
}

func addonPreInstall(cfg runtimeConfig, name string) error {
	if d := addonByName(name); d != nil && d.PreInstall != nil {
		return d.PreInstall(cfg)
	}
	return nil
}

func installManifestOnlyAddon(cfg runtimeConfig, name string) (bool, error) {
	var err error
	switch name {
	case "uptime-kuma":
		err = runUptimeKumaInstall(cfg)
	case "local-path":
		err = runLocalPathInstall(cfg)
	case "hubble-ui":
		err = runHubbleUIInstall(cfg)
	case "renovate":
		err = renovatePostInstall(cfg)
	case "vaultwarden":
		err = vaultwardenPostInstall(cfg)
	case "alertmanager":
		// it comes with monitoring, here its receivers are set up again
		if out, err := kubectlRun(cfg, "get", "deployment", "kube-prometheus-stack-grafana", "-n", "monitoring", "--ignore-not-found", "-o", "name"); err != nil || strings.TrimSpace(out) == "" {
			return true, errors.New("alertmanager is part of monitoring, install that: proxkube addon install monitoring")
		}
		return true, pi.AlertmanagerPostInstall(cfg)
	case "flux":
		// not in Git: it is a GitOps tool itself
		return true, pi.FluxInstall(cfg)
	case "mobile":
		// not in Git: its Secrets and Proxmox user come from the installer
		if err := pi.MobileInstall(buildPostInstallDeps(), cfg, versionString()); err != nil {
			return true, err
		}
		isolateAddon(cfg, name)
		return true, nil
	default:
		return false, nil
	}
	if err != nil {
		return true, err
	}
	isolateAddon(cfg, name)
	return true, nil
}

// isolateAddon does for add-ons without a chart what comes after Helm otherwise.
func isolateAddon(cfg runtimeConfig, name string) {
	if d := addonpkg.ByName(name); d != nil {
		applyNetworkPolicies(cfg, d.Namespace, name)
	}
}
