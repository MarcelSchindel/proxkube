package main

import (
	"strings"
	"testing"
)

func TestShortRevStr(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"abc", "abc"},
		{"abcdefgh", "abcdefgh"},
		{"abcdefghi", "abcdefgh"},
		{"0123456789abcdef0123456789abcdef01234567", "01234567"},
	}
	for _, c := range cases {
		if got := shortRevStr(c.in); got != c.want {
			t.Errorf("shortRevStr(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestAddonEnvKey(t *testing.T) {
	cases := map[string]string{
		"metallb":          "ADDON_METALLB",
		"cert-manager":     "ADDON_CERT_MANAGER",
		"external-dns":     "ADDON_EXTERNAL_DNS",
		"uptime-kuma":      "ADDON_UPTIME_KUMA",
		"external-secrets": "ADDON_EXTERNAL_SECRETS",
		"metrics-server":   "ADDON_METRICS_SERVER",
		"unknown-addon":    "",
		"":                 "",
	}
	for in, want := range cases {
		if got := addonEnvKey(in); got != want {
			t.Errorf("addonEnvKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAddonAcceptedCodes(t *testing.T) {
	cases := []struct {
		addon, urlType, want string
	}{
		{"traefik", "ext", "200-401"},
		{"traefik", "int", "200-404"},
		{"longhorn", "ext", "200-399"},
		{"hubble-ui", "int", "200-399"},
		{"vault", "int", "200-429"},
		{"vault", "ext", "200-299"}, // falls through
		{"unknown", "ext", "200-299"},
	}
	for _, c := range cases {
		if got := addonAcceptedCodes(c.addon, c.urlType); got != c.want {
			t.Errorf("addonAcceptedCodes(%q,%q) = %q, want %q", c.addon, c.urlType, got, c.want)
		}
	}
}

func TestTLSSection(t *testing.T) {
	// Empty cfg = HTTP-01 mode (no CLOUDFLARE_* set) → per-host TLS section emitted.
	cfg := runtimeConfig{RawEnv: map[string]string{}}
	if got := tlsSection(cfg, ""); got != "" {
		t.Errorf("empty domain should yield empty section, got %q", got)
	}
	got := tlsSection(cfg, "example.com")
	if !strings.Contains(got, "example.com") {
		t.Errorf("section should contain the domain, got %q", got)
	}
	if !strings.Contains(got, "secretName: wildcard-tls") {
		t.Errorf("section should reference wildcard-tls secret, got %q", got)
	}
	if !strings.HasPrefix(got, "  tls:") {
		t.Errorf("section should start with '  tls:', got %q", got)
	}

	// DNS-01/wildcard mode: Traefik TLSStore serves the wildcard, per-host
	// TLS sections must be suppressed so ingress-shim doesn't issue redundant
	// certs that burn the LE 5-duplicates/168h rate limit.
	wildcardCfg := runtimeConfig{RawEnv: map[string]string{
		"CLOUDFLARE_API_TOKEN": "token",
		"CLOUDFLARE_DOMAIN":    "example.com",
	}}
	if got := tlsSection(wildcardCfg, "example.com"); got != "" {
		t.Errorf("wildcard mode should suppress TLS section, got %q", got)
	}
}
