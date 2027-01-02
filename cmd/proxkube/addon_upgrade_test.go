package main

import (
	"strings"
	"testing"
)

// Without these values the current versions of the two do not start or do nothing.
func TestUpgradeBringsNeededValues(t *testing.T) {
	cfg, _ := demoCluster(t)
	cfg.RawEnv["CLOUDFLARE_DOMAIN"] = "k8s.example.com"
	for addon, want := range map[string][]string{
		"authentik":    {"AUTHENTIK_WEB__BASE_URL", "https://auth.k8s.example.com", "AUTHENTIK_HOST_BROWSER", "networkPolicy:\n      enabled: false"},
		"external-dns": {"EXTERNAL_DNS_ANNOTATION_PREFIX", "external-dns.alpha.kubernetes.io/", "CF_API_TOKEN", "cloudflare-api-token"},
		"monitoring":   {"default_home_dashboard_path: /tmp/dashboards/proxkube.json"},
		"gitea":        {"_REGISTRATION: true", "postgresql:\n  primary:\n    networkPolicy:\n      enabled: false", "valkey:\n  networkPolicy:\n    enabled: false"},
		"argocd":       {"g, k8s-admins, role:admin", "delete, proxkube-base/*, deny", "delete, proxkube-apps/*, deny", "https://argocd.k8s.example.com"},
		"traefik":      nil,
	} {
		got, err := upgradeValues(cfg, addon)
		if err != nil {
			t.Fatal(err)
		}
		if want == nil && got != "" {
			t.Errorf("%s: %s", addon, got)
		}
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in\n%s", addon, w, got)
			}
		}
		if strings.Contains(got, "password") {
			t.Errorf("%s: more than needed:\n%s", addon, got)
		}
	}
}

// The start page gets its new look with an upgrade, not only when it is new.
func TestUpgradeRenewsTheStartPage(t *testing.T) {
	cfg, _ := demoCluster(t)
	cfg.RawEnv["CLOUDFLARE_DOMAIN"], cfg.RawEnv["CLOUDFLARE_API_TOKEN"] = "k8s.example.com", "x"
	got, err := upgradeValues(cfg, "homepage")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"settingsString:", "home.k8s.example.com", "cert-manager.io/cluster-issuer: null", "tls: []"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	if strings.Contains(got, "cardBlur") {
		t.Error("still blurred")
	}
}
