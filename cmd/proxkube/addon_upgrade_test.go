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
		"authentik":    {"AUTHENTIK_WEB__BASE_URL", "https://auth.k8s.example.com", "AUTHENTIK_HOST_BROWSER"},
		"external-dns": {"EXTERNAL_DNS_ANNOTATION_PREFIX", "external-dns.alpha.kubernetes.io/", "CF_API_TOKEN", "cloudflare-api-token"},
		"monitoring":   {"default_home_dashboard_path: /tmp/dashboards/proxkube.json"},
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
