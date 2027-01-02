package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"

	addonpkg "github.com/MarcelSchindel/proxkube/internal/addon"
	lc "github.com/MarcelSchindel/proxkube/internal/addon/lifecycle"
	pi "github.com/MarcelSchindel/proxkube/internal/addon/postinstall"
	"github.com/MarcelSchindel/proxkube/internal/addon/values"
	"github.com/MarcelSchindel/proxkube/internal/grafana"
)

// neededByNewVersions are the values that newer charts cannot do without. An
// upgrade keeps the values of the installation, which did not have them yet.
var neededByNewVersions = map[string]string{
	"authentik":    "global", // its own address
	"external-dns": "env",    // the name of our annotations
}

func upgradeValues(cfg runtimeConfig, addon string) (string, error) {
	if addon == "monitoring" {
		return values.ToYAML(map[string]any{"grafana": map[string]any{"grafana.ini": map[string]any{
			"dashboards": map[string]any{"default_home_dashboard_path": grafana.HomePath},
		}}})
	}
	if addon == "homepage" {
		return homepageUpgradeValues(cfg)
	}
	if addon == "argocd" { // earlier versions let you delete an app of proxkube there
		return argocdValuesYAML(cfg), nil
	}
	if addon == "gitea" { // earlier versions left the registration open
		return values.ToYAML(pi.GiteaUpgradeValues(cfg))
	}
	key, d := neededByNewVersions[addon], addonpkg.ByName(addon)
	if key == "" || d == nil || d.ExtraArgs == nil {
		return "", nil
	}
	all, _, err := values.SetArgsToMap(d.ExtraArgs(cfg))
	if err != nil || all[key] == nil {
		return "", err
	}
	fresh := map[string]any{key: all[key]}
	if db, _ := all["postgresql"].(map[string]any); db != nil { // the rule of its chart lets everybody in
		if p, _ := db["primary"].(map[string]any); p["networkPolicy"] != nil {
			fresh["postgresql"] = map[string]any{"primary": map[string]any{"networkPolicy": p["networkPolicy"]}}
		}
	}
	return values.ToYAML(fresh)
}

// homepageUpgradeValues are all values of the start page: how it looks is ours.
// What they no longer have must be named, or the upgrade keeps the old ones.
func homepageUpgradeValues(cfg runtimeConfig) (string, error) {
	v, err := values.Parse(homepageValuesYAML(cfg))
	if err != nil || len(v) == 0 {
		return "", err
	}
	ingress, _ := v["ingress"].(map[string]any)
	if web, ok := ingress["main"].(map[string]any); ok && web["tls"] == nil {
		web["tls"] = []any{}
		if a, ok := web["annotations"].(map[string]any); ok {
			a["cert-manager.io/cluster-issuer"] = nil
		}
	}
	return values.ToYAML(v)
}

// upgradeValuesFile is upgradeValues as arguments for helm.
func upgradeValuesFile(cfg runtimeConfig, addon string) ([]string, func(), error) {
	nothing := func() {}
	fresh, err := upgradeValues(cfg, addon)
	if err != nil || fresh == "" {
		return nil, nothing, err
	}
	return valuesFile(fresh)
}

// valuesFile is the argument for helm with these values, and how to clean up.
func valuesFile(content string) ([]string, func(), error) {
	f, err := os.CreateTemp("", "proxkube-upgrade-*.yaml")
	if err != nil {
		return nil, func() {}, err
	}
	_, err = f.WriteString(content)
	return []string{"--values", f.Name()}, func() { os.Remove(f.Name()) }, errors.Join(err, f.Close())
}

func runAddonUpgrade(cfg runtimeConfig, addon string, hasAddon bool) error {
	if !hasAddon {
		return fmt.Errorf("usage: proxkube --config <env> addon upgrade <name>")
	}
	if !addonNameValid(addon) {
		return fmt.Errorf("unknown addon '%s'", addon)
	}
	approvePendingKubeletCSRs(cfg)
	return inGit(cfg, addon, func(fromGit gitopspkg.Values) error { return upgradeAddon(cfg, addon, fromGit) })
}

// upgradeAddon brings an add-on to the current version. fromGit are its values
// if it follows Git.
func upgradeAddon(cfg runtimeConfig, addon string, fromGit gitopspkg.Values) error {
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

	fmt.Printf("Upgrading addon: %s\n", addon)
	args := []string{
		"upgrade", release, chart,
		"-n", ns,
		"--reuse-values",
		"--wait", "--timeout", "10m",
	}
	fresh, cleanup, err := upgradeValuesFile(cfg, addon)
	if err != nil {
		return err
	}
	defer cleanup()
	if fromGit.In { // what runs no longer counts, and a change of the user comes last
		fmt.Println("  values from Git")
		args[slices.Index(args, "--reuse-values")] = "--reset-values"
		ours, drop, err := valuesFile(fromGit.Ours)
		if err != nil {
			return err
		}
		defer drop()
		changed, drop, err := valuesFile(fromGit.Changed)
		if err != nil {
			return err
		}
		defer drop()
		fresh = slices.Concat(ours, fresh, changed)
	}
	args = append(args, fresh...)
	// --reuse-values behält die installierten Werte; eigene Werte des Nutzers gelten zusätzlich obendrauf
	if f, err := values.OverrideFile(addon); err != nil {
		return err
	} else if f != "" {
		fmt.Printf("  own values: %s\n", f)
		args = append(args, "--values", f)
	}
	out, err := lc.RunHelmUpgrade(ctx, cfg, ns, args)
	if err == nil {
		return lc.AfterHelm(buildLifecycleDeps(), cfg, addon, ns)
	}
	// Helm history can contain failed/uninstalled revisions only; recover with --install.
	if strings.Contains(out, "has no deployed releases") {
		fmt.Println("[INFO] Helm reports no deployed release; falling back to install-recovery flow.")
		// Reuse native install path to include ownership-adoption retries.
		return runAddonInstall(cfg, addon, true)
	}
	return err
}
