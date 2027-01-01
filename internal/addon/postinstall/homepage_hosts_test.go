package postinstall

import (
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
	"sigs.k8s.io/yaml"
)

// Homepage must accept its ingress host and localhost:3000 (port-forward).
func TestHomepageAllowedHostsIncludesLocalhost(t *testing.T) {
	cfg := core.Config{ClusterName: "test", RawEnv: map[string]string{"CLOUDFLARE_DOMAIN": "k8s.example.com"}}
	deps := &Deps{
		ResolveAddonExposure: func(core.Config, string) addon.ExposureMode { return addon.ExposurePublic },
		AddonIngressClass:    func(core.Config, string) string { return "traefik" },
	}
	out := homepageValuesYAML(deps, cfg)
	want := `value: "home.k8s.example.com,localhost:3000,127.0.0.1:3000"`
	if !strings.Contains(out, want) {
		t.Fatalf("values missing %s:\n%s", want, out)
	}
}

// With one certificate for all apps, Homepage must not order its own.
func TestHomepageOrdersNoCertificateOfItsOwn(t *testing.T) {
	deps := &Deps{
		ResolveAddonExposure: func(core.Config, string) addon.ExposureMode { return addon.ExposurePublic },
		AddonIngressClass:    func(core.Config, string) string { return "traefik" },
	}
	for token, own := range map[string]bool{"": true, "x": false} {
		cfg := core.Config{ClusterName: "test", RawEnv: map[string]string{"CLOUDFLARE_DOMAIN": "k8s.example.com", "CLOUDFLARE_API_TOKEN": token}}
		out := homepageValuesYAML(deps, cfg)
		var v struct {
			Ingress struct {
				Main struct {
					Annotations map[string]string
					TLS         []any
				}
			}
		}
		if err := yaml.Unmarshal([]byte(out), &v); err != nil {
			t.Fatal(err, out)
		}
		m := v.Ingress.Main
		if (m.Annotations["cert-manager.io/cluster-issuer"] != "") != own || (len(m.TLS) > 0) != own {
			t.Errorf("token %q: %+v", token, m)
		}
	}
}
