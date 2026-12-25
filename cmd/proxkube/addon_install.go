package main

// addon_install.go — thin shim; all logic lives in internal/addon/lifecycle.

import (
	"context"
	"fmt"
	"strings"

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
	}
	approvePendingKubeletCSRs(cfg)
	if err := lc.RunAddonInstall(buildLifecycleDeps(), cfg, addonName, hasAddon); err != nil {
		return err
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

func runHelm(ctx context.Context, args ...string) error {
	return lc.RunHelm(ctx, args...)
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
	case "mobile":
		// not onboarded to GitOps: its Secrets and Proxmox user come from the installer
		return true, pi.MobileInstall(buildPostInstallDeps(), cfg, versionString())
	default:
		return false, nil
	}
	if err != nil {
		return true, err
	}
	maybeGitopsOnboard(cfg, name)
	return true, nil
}
