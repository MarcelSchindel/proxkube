package main

// addon_expose_cmd.go — `proxkube addon expose <addon> <mode>` CLI:
// switches an installed addon between public and tailnet exposure by
// persisting the ADDON_<X>_EXPOSURE env var and re-applying its Ingress
// with the corresponding IngressClass.

import (
	"fmt"
	"strings"
)

// parseAddonExposeArgs extracts "<addon> <mode>" from the CLI args.
// Usage: proxkube addon expose <addon> <public|tailnet>
func parseAddonExposeArgs(args []string) (addon, mode string, ok bool) {
	rest := collectCommandArgs(args, "addon")
	// rest[0] == "expose" when the caller reached us via detectAddonSubcommand.
	if len(rest) < 3 {
		return "", "", false
	}
	addon = strings.TrimSpace(rest[1])
	mode = strings.TrimSpace(rest[2])
	return addon, mode, addon != "" && mode != ""
}

func isExposableAddon(addon string) bool {
	for _, a := range exposableAddons {
		if a == addon {
			return true
		}
	}
	return false
}

func runAddonExpose(cfg runtimeConfig, cfgPath, addon, mode string, hasArgs bool) error {
	if !hasArgs {
		return fmt.Errorf("usage: proxkube --config <env> addon expose <addon> <public|tailnet>")
	}
	if !addonNameValid(addon) {
		return fmt.Errorf("unknown addon '%s'", addon)
	}
	if !isExposableAddon(addon) {
		return fmt.Errorf("addon '%s' has no web-UI Ingress managed by proxkube (exposable addons: %s)",
			addon, strings.Join(exposableAddons, ", "))
	}
	if err := blockIfGitopsEnforced(cfg, "expose", addon); err != nil {
		return fmt.Errorf("%w\n  → edit ADDON_%s_EXPOSURE in %s, commit to Git, then run 'proxkube gitops setup'",
			err, strings.ToUpper(strings.ReplaceAll(addon, "-", "_")), cfgPath)
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	switch mode {
	case "public", "tailnet":
	case "tailscale", "private":
		mode = "tailnet"
	default:
		return fmt.Errorf("invalid exposure mode '%s' — expected 'public' or 'tailnet'", mode)
	}

	envKey := addonEnvKey(addon)
	if envKey == "" {
		return fmt.Errorf("no env key for addon '%s'", addon)
	}
	envKey += "_EXPOSURE"

	fmt.Printf("  %s: setting exposure to %s (persisting %s=%s in %s)\n", addon, mode, envKey, mode, cfgPath)
	if err := upsertEnvValue(cfgPath, envKey, mode); err != nil {
		return fmt.Errorf("write env: %w", err)
	}
	if cfg.RawEnv == nil {
		cfg.RawEnv = map[string]string{}
	}
	cfg.RawEnv[envKey] = mode

	if mode == "tailnet" {
		fmt.Println("  ensuring traefik-internal IngressClass + tailnet LoadBalancer…")
		if err := deployTraefikInternal(cfg); err != nil {
			return fmt.Errorf("traefik-internal: %w", err)
		}
	}

	fmt.Printf("  re-applying %s Ingress with class=%s\n", addon, ingressClassForExposure(addonExposure(mode)))
	if err := addonPostInstall(cfg, addon); err != nil {
		return fmt.Errorf("re-apply ingress: %w", err)
	}

	// For manifest-only addons (uptime-kuma, vaultwarden, hubble-ui) the rendered
	// Ingress lives in the Gitea repo managed by ArgoCD. A local Ingress re-apply
	// would be overwritten on the next Argo sync, so push the updated manifest
	// back to Gitea when GitOps is reachable.  Non-fatal: if Gitea is absent we
	// still succeeded locally.
	if gitopsManifestOnlyAddons[addon] {
		if err := gitopsOnboardAddon(cfg, addon); err != nil {
			fmt.Printf("  gitops: warn: could not refresh Gitea repo for %s: %v\n", addon, err)
			fmt.Println("         (local Ingress is updated; run 'proxkube gitops setup' to sync Git)")
		} else {
			fmt.Printf("  gitops: %s manifest pushed to Gitea → ArgoCD will reconcile\n", addon)
		}
	}

	fmt.Printf("\n  ✓ %s exposure updated to %s\n", addon, mode)
	if mode == "tailnet" {
		if hn := fetchTraefikInternalHostname(cfg); hn != "" {
			fmt.Printf("    tailnet gateway: %s\n", hn)
		}
		fmt.Println("    DNS: external-dns will re-create the CNAME within ~60s")
	}
	return nil
}
