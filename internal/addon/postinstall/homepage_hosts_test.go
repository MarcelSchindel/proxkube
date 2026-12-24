package postinstall

import (
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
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
