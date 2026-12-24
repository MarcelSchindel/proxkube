package main

import (
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/addon/values"
)

// Every --set argument of the real addons must convert to YAML, and every
// generated values document must parse – otherwise the install would break.
func TestAddonGeneratedValuesConvert(t *testing.T) {
	cfg := runtimeConfig{}
	cfg.ClusterName = "lab"
	cfg.WorkerIPStart = "10.0.0.20"
	cfg.RawEnv = map[string]string{
		"DOMAIN":                        "example.org",
		"HARBOR_ADMIN_PASSWORD":         "pw",
		"AUTHENTIK_SECRET_KEY":          "k",
		"AUTHENTIK_ADMIN_PASSWORD":      "pw",
		"TAILSCALE_OAUTH_CLIENT_ID":     "id",
		"TAILSCALE_OAUTH_CLIENT_SECRET": "s",
		"CLOUDFLARE_PROXIED":            "true",
	}
	for _, d := range addonRegistry {
		if d.ValuesYAML != nil {
			if _, err := values.Parse(d.ValuesYAML(cfg)); err != nil {
				t.Errorf("%s: generated values do not parse: %v", d.Name, err)
			}
		}
		if d.ExtraArgs == nil {
			continue
		}
		t.Run(d.Name, func(t *testing.T) {
			m, rest, err := values.SetArgsToMap(d.ExtraArgs(cfg))
			if err != nil {
				t.Fatal(err)
			}
			if len(rest) != 0 {
				t.Errorf("non-value args left: %v", rest)
			}
			if _, err := values.ToYAML(m); err != nil {
				t.Fatal(err)
			}
		})
	}
}
