package postinstall

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/MarcelSchindel/proxkube/internal/addon"
	"github.com/MarcelSchindel/proxkube/internal/core"
)

func testDeps() *Deps {
	return &Deps{
		FetchAddonStatus:             func(core.Config) ([]addon.Row, error) { return nil, nil },
		AnyAddonUsesTailnet:          func(core.Config) bool { return false },
		ResolveAddonExposure:         func(core.Config, string) addon.ExposureMode { return addon.ExposurePublic },
		FetchTraefikInternalHostname: func(core.Config) string { return "" },
		AddonIngressClass:            func(core.Config, string) string { return "traefik" },
	}
}

// Configs the generators must handle: bare homelab, with domain, with the
// SSO/DNS add-ons switched on.
func valuesConfigs() map[string]core.Config {
	env := func(kv ...string) map[string]string {
		m := map[string]string{"HARBOR_ADMIN_PASSWORD": "x", "GRAFANA_ADMIN_PASSWORD": "x", "TRAEFIK_DASHBOARD_PASSWORD": "x"}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	return map[string]core.Config{
		"bare":   {ClusterName: "homelab", RawEnv: env()},
		"domain": {ClusterName: "homelab", RawEnv: env("CLUSTER_DOMAIN", "home.example.org")},
		"sso": {ClusterName: "homelab", RawEnv: env("CLUSTER_DOMAIN", "home.example.org",
			"ADDON_AUTHENTIK", "true", "ADDON_EXTERNAL_DNS", "true", "MONITORING_PROFILE", "small")},
	}
}

// Every generated values file must be valid YAML – a broken one only shows up
// as a failed helm install on a real cluster.
func TestValuesGeneratorsEmitValidYAML(t *testing.T) {
	deps := testDeps()
	gens := map[string]func(core.Config) string{
		"metrics-server": metricsServerValuesYAML,
		"falco":          falcoValuesYAML,
		"traefik":        func(c core.Config) string { return traefikValuesYAML(deps, c) },
		"monitoring":     monitoringValuesYAML,
		"loki":           func(c core.Config) string { return lokiValuesYAML(deps, c) },
		"harbor":         func(c core.Config) string { return harborValuesYAML(deps, c) },
		"headlamp":       headlampValuesYAML,
		"argocd":         argocdValuesYAML,
	}
	for cname, cfg := range valuesConfigs() {
		for gname, gen := range gens {
			t.Run(gname+"/"+cname, func(t *testing.T) {
				out := gen(cfg)
				if strings.TrimSpace(out) == "" {
					return
				}
				var v any
				if err := yaml.Unmarshal([]byte(out), &v); err != nil {
					t.Fatalf("invalid YAML: %v\n%s", err, out)
				}
				if _, ok := v.(map[string]any); !ok {
					t.Fatalf("values must be a mapping, got %T", v)
				}
			})
		}
	}
}

// Traefik chart 42 rejects "logs" (values.schema.json: additional property);
// the key is "log".
func TestTraefikValuesUseLogNotLogs(t *testing.T) {
	for cname, cfg := range valuesConfigs() {
		var v map[string]any
		if err := yaml.Unmarshal([]byte(traefikValuesYAML(testDeps(), cfg)), &v); err != nil {
			t.Fatal(err)
		}
		if _, bad := v["logs"]; bad {
			t.Errorf("%s: traefik values still use the removed key 'logs'", cname)
		}
		if _, ok := v["log"]; !ok {
			t.Errorf("%s: traefik values miss 'log'", cname)
		}
	}
}

// Passwords end up in Secrets, never in the generated values or the install log.
func TestValuesDoNotLeakTestPasswords(t *testing.T) {
	const secret = "S3cr3t-do-not-print"
	cfg := core.Config{ClusterName: "homelab", RawEnv: map[string]string{
		"CLUSTER_DOMAIN": "home.example.org", "TRAEFIK_DASHBOARD_PASSWORD": secret,
	}}
	if out := traefikValuesYAML(testDeps(), cfg); strings.Contains(out, secret) {
		t.Errorf("traefik values contain the dashboard password:\n%s", out)
	}
}
