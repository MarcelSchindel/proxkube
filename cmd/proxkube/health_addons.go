package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	healthpkg "github.com/MarcelSchindel/proxkube/internal/observability/health"
	"k8s.io/client-go/kubernetes"
)

// svcProbe is an alias for the canonical type in the internal package.
type svcProbe = healthpkg.SvcProbe

// addonCheck is an alias for the canonical type in the internal package.
type addonCheck = healthpkg.AddonCheck

// addonRawResult is an alias for the canonical type in the internal package.
type addonRawResult = healthpkg.AddonRawResult

// hAddonItem and hAddonCat are defined in health_ui.go (they are UI types).
// The internal package uses AddonItem/AddonCat; bridging happens in
// addonGroupByCategory below.

// addonChecks derives all possible addon health checks from the registry.
// Enabled at runtime based on what is actually installed in the cluster.
func addonChecks(cfg runtimeConfig, domain string) []addonCheck {
	giteaDomain := strings.TrimSpace(envString(cfg, "GITEA_DOMAIN"))
	if giteaDomain == "" && domain != "" {
		giteaDomain = "git." + domain
	}
	woodDomain := strings.TrimSpace(envString(cfg, "WOODPECKER_DOMAIN"))
	if woodDomain == "" && domain != "" {
		woodDomain = "ci." + domain
	}

	pubURL := func(path string) string {
		if domain == "" {
			return ""
		}
		return "https://" + path
	}
	reachable := func(svc, port, path string) *svcProbe {
		return &svcProbe{Service: svc, Port: port, Path: path, Scheme: "http", Min: 200, Max: 599}
	}

	ordered := addonChecksOrdered()

	seen := map[string]bool{}
	var checks []addonCheck
	for _, name := range ordered {
		if seen[name] {
			continue
		}
		seen[name] = true
		d := addonByName(name)
		if d == nil || d.HealthCategory == "" {
			continue
		}

		label := d.HealthLabel
		if label == "" {
			label = d.Name
		}

		extURL := addonResolveExtURL(cfg, d, name, domain, giteaDomain, woodDomain, pubURL)

		ns := d.HelmNamespace
		if ns == "" {
			ns = d.Namespace
		}

		probe := addonResolveProbe(cfg, name, reachable)

		var exposure addonExposure
		if extURL != "" {
			exposure = resolveAddonExposure(cfg, name)
		}

		checks = append(checks, addonCheck{
			Label:       label,
			Addon:       name,
			NS:          ns,
			URL:         extURL,
			Probe:       probe,
			ForwardAuth: d.ForwardAuth,
			IsCronJob:   d.IsCronJob,
			Category:    d.HealthCategory,
			Exposure:    exposure,
		})
	}
	return checks
}

// addonChecksOrdered returns the ordered list of addon names: homelabStack first,
// then non-stack registry addons that have a HealthCategory.
func addonChecksOrdered() []string {
	ordered := append([]string(nil), homelabStack...)
	for _, d := range addonRegistry {
		if d.InstallOrder == 0 && d.HealthCategory != "" {
			ordered = append(ordered, d.Name)
		}
	}
	return ordered
}

// addonResolveExtURL computes the external-facing URL for an addon given the
// current domain configuration. Returns "" for backend-only addons.
func addonResolveExtURL(cfg runtimeConfig, d *addonDef, name, domain, giteaDomain, woodDomain string, pubURL func(string) string) string {
	if d.DomainPrefix == "" || domain == "" {
		return ""
	}
	switch name {
	case "gitea":
		return pubURL(giteaDomain + "/")
	case "woodpecker":
		return pubURL(woodDomain + "/")
	case "traefik":
		if envBool(cfg, "ADDON_TRAEFIK_DASHBOARD", false) {
			return pubURL("traefik." + domain + "/dashboard/")
		}
		return ""
	default:
		if d.DomainEnvOverride != "" {
			if ov := strings.TrimSpace(envString(cfg, d.DomainEnvOverride)); ov != "" {
				return pubURL(ov + "/")
			}
		}
		return pubURL(d.DomainPrefix + "." + domain + "/")
	}
}

// addonResolveProbe returns the svcProbe for a named addon, or nil if no
// service-proxy probe is needed. The traefik dashboard case is handled here
// because it depends on a cfg env flag.
func addonResolveProbe(cfg runtimeConfig, name string, reachable func(svc, port, path string) *svcProbe) *svcProbe {
	if name == "traefik" {
		if envBool(cfg, "ADDON_TRAEFIK_DASHBOARD", false) {
			return reachable("traefik", "web", "/")
		}
		return nil
	}
	return healthpkg.ResolveProbe(name, reachable)
}

// gatherAddonHealth collects structured addon health data for the TUI and CLI.
// HTTP probes go through the apiserver's service-proxy, so they work regardless
// of LB topology (MetalLB, NodePort, tailnet-only, Hetzner public IP, etc.).
// Probes run in parallel with bounded concurrency.
func gatherAddonHealth(ctx context.Context, cfg runtimeConfig, client *kubernetes.Clientset) (cats []hAddonCat, hasAddons, hasDomain, allOK bool) {
	allOK = true

	installed := addonInstalledSet(cfg)
	if len(installed) == 0 {
		return nil, false, false, true
	}

	domain := strings.TrimSpace(envString(cfg, "CLOUDFLARE_DOMAIN"))
	if domain == "" {
		domain = strings.TrimSpace(envString(cfg, "ADDON_TRAEFIK_ACME_DOMAIN"))
	}
	hasDomain = domain != ""

	httpClient, apiHost := addonBuildHTTPClient(cfg)

	checks := addonChecks(cfg, domain)
	var active []addonCheck
	for _, c := range checks {
		if installed[c.Addon] {
			active = append(active, c)
		}
	}
	if len(active) == 0 {
		return nil, false, hasDomain, true
	}

	traefikNS := addonResolveTraefikNS()
	rows := healthpkg.RunProbes(ctx, client, httpClient, apiHost, traefikNS, active)

	for _, r := range rows {
		if !r.OK {
			allOK = false
			break
		}
	}

	cats = addonGroupByCategory(rows)
	return cats, true, hasDomain, allOK
}

// addonInstalledSet returns a set of installed addon names.
func addonInstalledSet(cfg runtimeConfig) map[string]bool {
	installed := map[string]bool{}
	if rows, err := fetchAddonStatus(cfg); err == nil {
		for _, r := range rows {
			if r.Status == "installed" {
				installed[r.Name] = true
			}
		}
	}
	return installed
}

// addonBuildHTTPClient delegates to the internal health package.
func addonBuildHTTPClient(cfg runtimeConfig) (*http.Client, string) {
	return healthpkg.BuildHTTPClient(cfg.KubeconfigPath)
}

// addonResolveTraefikNS returns the namespace where Traefik is installed.
func addonResolveTraefikNS() string {
	traefikNS := "traefik"
	if d := addonByName("traefik"); d != nil {
		if d.HelmNamespace != "" {
			traefikNS = d.HelmNamespace
		} else if d.Namespace != "" {
			traefikNS = d.Namespace
		}
	}
	return traefikNS
}

// addonGroupByCategory bridges internal AddonCat/AddonItem to the
// cmd/proxkube UI types hAddonCat/hAddonItem.
func addonGroupByCategory(rows []addonRawResult) []hAddonCat {
	internalCats := healthpkg.GroupByCategory(rows)
	cats := make([]hAddonCat, len(internalCats))
	for i, c := range internalCats {
		items := make([]hAddonItem, len(c.Items))
		for j, it := range c.Items {
			items[j] = hAddonItem{
				label: it.Label,
				pods:  it.Pods,
				http:  it.HTTP,
				url:   it.URL,
				ok:    it.OK,
			}
		}
		cats[i] = hAddonCat{name: c.Name, items: items}
	}
	return cats
}

// printAddonCat prints one addon category and returns (ok, fail) counts.
func printAddonCat(cat hAddonCat, hasDomain bool, lineWidth int) (okCount, failCount int) {
	fmt.Println()
	fmt.Printf("  %s\n", cat.name)
	fmt.Printf("  %s\n", strings.Repeat("─", lineWidth))
	if hasDomain {
		fmt.Printf("     %-18s  %-6s  %-7s  %s\n", "ADDON", "PODS", "HTTP", "URL")
	} else {
		fmt.Printf("     %-18s  %s\n", "ADDON", "PODS")
	}
	for _, a := range cat.items {
		icon := "✓"
		if !a.ok {
			icon = "✗"
			failCount++
		} else {
			okCount++
		}
		if hasDomain {
			urlStr := healthpkg.Truncate(a.url, 46)
			if urlStr == "" {
				urlStr = "—"
			}
			httpStr := a.http
			if httpStr == "" {
				httpStr = "—"
			}
			fmt.Printf("  %s  %-18s  %-6s  %-7s  %s\n", icon, a.label, a.pods, httpStr, urlStr)
		} else {
			fmt.Printf("  %s  %-18s  %s\n", icon, a.label, a.pods)
		}
	}
	return okCount, failCount
}

// runAddonURLHealth renders addon health as plain text (used by CLI health command).
func runAddonURLHealth(cfg runtimeConfig, client *kubernetes.Clientset) (failCount, total int) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cats, hasAddons, hasDomain, _ := gatherAddonHealth(ctx, cfg, client)
	if !hasAddons {
		return 0, 0
	}

	const lineWidth = 72
	fmt.Println("\nAddon Health")

	okCount := 0
	for _, cat := range cats {
		ok, fail := printAddonCat(cat, hasDomain, lineWidth)
		okCount += ok
		failCount += fail
	}

	total = okCount + failCount
	fmt.Println()
	fmt.Printf("  %s\n", strings.Repeat("─", lineWidth))
	if failCount == 0 {
		fmt.Printf("  ✓  All %d addon(s) healthy.\n", total)
	} else {
		fmt.Printf("  ✗  %d / %d addon(s) reporting issues.\n", failCount, total)
	}
	return failCount, total
}

// truncate delegates to the internal health package.
func truncate(s string, n int) string {
	return healthpkg.Truncate(s, n)
}

// envString reads a string from cfg.RawEnv.
func envString(cfg runtimeConfig, key string) string {
	return healthpkg.EnvString(cfg.RawEnv, key)
}

// envBool reads a boolean from cfg.RawEnv with a default fallback.
func envBool(cfg runtimeConfig, key string, def bool) bool {
	return healthpkg.EnvBool(cfg.RawEnv, key, def)
}
