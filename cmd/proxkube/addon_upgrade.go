package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	lc "github.com/MarcelSchindel/proxkube/internal/addon/lifecycle"
	"github.com/MarcelSchindel/proxkube/internal/addon/values"
)

func runAddonUpgrade(cfg runtimeConfig, addon string, hasAddon bool) error {
	if !hasAddon {
		return fmt.Errorf("usage: proxkube --config <env> addon upgrade <name>")
	}
	if err := blockIfGitopsEnforced(cfg, "upgrade", addon); err != nil {
		return err
	}
	if !addonNameValid(addon) {
		return fmt.Errorf("unknown addon '%s'", addon)
	}
	approvePendingKubeletCSRs(cfg)

	release, ns, ok := addonHelmInfo(addon)
	if !ok {
		switch addon {
		case "alertmanager":
			return fmt.Errorf("alertmanager is part of monitoring; use 'addon upgrade monitoring'")
		default:
			// installed from manifests, not Helm: re-applying them is the upgrade
			fmt.Printf("%s is installed from manifests – re-applying them\n", addon)
			return runAddonInstall(cfg, addon, true)
		}
	}

	chart := chartRefForAddon(addon)
	if chart == "" {
		return fmt.Errorf("missing chart reference for addon '%s'", addon)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	if err := ensureHelmRepo(ctx, chart); err != nil {
		return err
	}
	if err := runHelm(ctx, "repo", "update"); err != nil {
		return err
	}

	fmt.Printf("Upgrading addon: %s\n", addon)
	args := []string{
		"upgrade", release, chart,
		"-n", ns,
		"--reuse-values",
		"--wait", "--timeout", "10m",
	}
	// --reuse-values behält die installierten Werte; eigene Werte des Nutzers gelten zusätzlich obendrauf
	if f, err := values.OverrideFile(addon); err != nil {
		return err
	} else if f != "" {
		fmt.Printf("  own values: %s\n", f)
		args = append(args, "--values", f)
	}
	out, err := runHelmCapture(ctx, args, false)
	if err == nil {
		if strings.TrimSpace(out) != "" {
			fmt.Print(out)
		}
		return lc.AfterHelm(buildLifecycleDeps(), cfg, addon, ns)
	}
	// Helm history can contain failed/uninstalled revisions only; recover with --install.
	if strings.Contains(out, "has no deployed releases") {
		fmt.Println("[INFO] Helm reports no deployed release; falling back to install-recovery flow.")
		// Reuse native install path to include ownership-adoption retries.
		return runAddonInstall(cfg, addon, true)
	}
	if strings.TrimSpace(out) != "" {
		fmt.Print(out)
	}
	return err
}
